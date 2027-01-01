package worker_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner/worker"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

const (
	readKind   = "test.read"
	changeKind = "test.change"

	// testLease does not end during a test, however slow the machine is. Only a
	// test that is about the end of a lease uses shortLease, which leaves room
	// for many late heartbeats.
	testLease     = time.Minute
	shortLease    = 3 * time.Second
	testHeartbeat = 150 * time.Millisecond
	waitLimit     = 20 * time.Second

	childURL = "MILEPOST_TEST_RUNNER_URL"
)

func TestMain(m *testing.M) {
	model.RunnerJobKinds[readKind] = model.RunnerJobKind{Class: model.RunnerClassOps, Repeatable: true}
	model.RunnerJobKinds[changeKind] = model.RunnerJobKind{Class: model.RunnerClassOps}
	if url := os.Getenv(childURL); url != "" {
		// This process is a runner that a test kills. Its jobs never end.
		w := worker.New(worker.Options{API: worker.Remote{Client: client.NewRunner(url, os.Getenv("MILEPOST_TEST_RUNNER_TOKEN"))},
			Exec: stub(func(ctx context.Context, _ model.RunnerClaimedJob, _ io.Writer) (json.RawMessage, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}), StateDir: os.Getenv("MILEPOST_TEST_RUNNER_STATE"), MaxAI: 1, MaxOps: 2})
		fmt.Println(w.Run(context.Background()))
		os.Exit(1)
	}
	os.Exit(storetest.Main(m.Run))
}

// stub is an executor that runs a function.
type stub func(ctx context.Context, job model.RunnerClaimedJob, log io.Writer) (json.RawMessage, error)

func (s stub) Run(ctx context.Context, job model.RunnerClaimedJob, log io.Writer, _ func(context.Context, string) (model.RefineImage, error)) (json.RawMessage, error) {
	return s(ctx, job, log)
}
func (stub) Refresh(context.Context) {}
func (stub) Capabilities() model.RunnerCapabilities {
	return model.RunnerCapabilities{Tools: map[string]model.RunnerTool{"git": {Found: true, Version: "stub"}}}
}

func done(context.Context, model.RunnerClaimedJob, io.Writer) (json.RawMessage, error) {
	return json.RawMessage(`"done"`), nil
}

// env is a real server on a port that stays the same over a restart, with one
// registered runner.
type env struct {
	t      *testing.T
	dir    string
	addr   string
	st     *store.Store
	srv    *http.Server
	token  string
	id     string
	state  string
	n      int
	lease  time.Duration
	client *client.Client
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWithLease(t, testLease)
}

func newEnvWithLease(t *testing.T, lease time.Duration) *env {
	t.Helper()
	e := &env{t: t, lease: lease, dir: t.TempDir(), addr: "127.0.0.1:0", state: filepath.Join(t.TempDir(), "state")}
	e.startServer()
	t.Cleanup(func() { e.stopServer() })
	e.client = client.New(e.url(), "test", "secret")
	enr, err := e.client.AddRunner(t.Context(), "laptop")
	e.must(err)
	reg, err := client.NewRunner(e.url(), "").Register(t.Context(), enr.Code)
	e.must(err)
	e.token, e.id = reg.Token, reg.RunnerID
	return e
}

func (e *env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) url() string { return "http://" + e.addr }

func (e *env) startServer() {
	e.t.Helper()
	open := storetest.Open
	if e.st != nil {
		// A restart keeps the data, and storetest.Open would overwrite the file.
		open = store.Open
	}
	st, err := open(context.Background(), filepath.Join(e.dir, "test.db"))
	e.must(err)
	st.SetRunnerTiming(e.lease, testHeartbeat)
	e.must(st.RecoverRunnerJobs(context.Background()))
	l, err := net.Listen("tcp", e.addr)
	e.must(err)
	e.addr = l.Addr().String()
	srv := &http.Server{Handler: server.New(st, server.Options{Token: "secret", RunnerLogDir: filepath.Join(e.dir, "logs")}), ReadHeaderTimeout: time.Second}
	e.st, e.srv = st, srv
	go func() { _ = srv.Serve(l) }()
}

func (e *env) stopServer() { _ = e.srv.Close(); _ = e.st.Close() }

func (e *env) api() worker.API { return worker.Remote{Client: client.NewRunner(e.url(), e.token)} }

func (e *env) enqueue(kind string) string {
	e.t.Helper()
	e.n++
	j, _, err := e.st.EnqueueRunnerJob(context.Background(), model.RunnerJobSpec{Key: fmt.Sprint("job", e.n), Kind: kind, PinnedRunnerID: e.id})
	e.must(err)
	return j.ID
}

// until waits for a state of a job, sweeping like the server does.
func (e *env) until(id string, ok func(*model.RunnerJob) bool) *model.RunnerJob {
	e.t.Helper()
	var j *model.RunnerJob
	eventually(e.t, func() string { return fmt.Sprintf("job is %+v", j) }, func() bool {
		var err error
		e.must(e.st.SweepRunnerJobs(context.Background()))
		j, err = e.st.GetRunnerJob(context.Background(), id)
		e.must(err)
		return ok(j)
	})
	return j
}

func (e *env) final(id string) *model.RunnerJob {
	e.t.Helper()
	return e.until(id, func(j *model.RunnerJob) bool {
		return j.State != model.RunnerJobWaiting && j.State != model.RunnerJobRunning
	})
}

func eventually(t *testing.T, state func() string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(waitLimit); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("did not happen in time: %s", state())
		}
	}
}

// proc is a running worker.
type proc struct {
	t    *testing.T
	stop context.CancelFunc
	err  chan error
}

func (e *env) run(o worker.Options) *proc {
	e.t.Helper()
	if o.API == nil {
		o.API = e.api()
	}
	if o.StateDir == "" {
		o.StateDir = e.state
	}
	o.MaxAI, o.MaxOps, o.RetryMax = 1, 2, 100*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	p := &proc{t: e.t, stop: cancel, err: make(chan error, 1)}
	go func() { p.err <- worker.New(o).Run(ctx) }()
	e.t.Cleanup(func() { cancel(); _ = p.wait() })
	return p
}

// wait returns how the worker ended.
func (p *proc) wait() error {
	p.t.Helper()
	select {
	case err := <-p.err:
		p.err <- err
		return err
	case <-time.After(waitLimit):
		p.t.Fatal("the worker did not stop")
		return nil
	}
}

func receive[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(waitLimit):
		t.Fatalf("no %s", what)
		panic("unreachable")
	}
}

func (e *env) spooled() []string {
	files, _ := filepath.Glob(filepath.Join(e.state, "result-*"))
	return files
}

func TestJobsRunAndReport(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	good, bad, broken, huge := e.enqueue(readKind), e.enqueue(readKind), e.enqueue(changeKind), e.enqueue(readKind)
	p := e.run(worker.Options{Version: "v1", Exec: stub(func(_ context.Context, job model.RunnerClaimedJob, log io.Writer) (json.RawMessage, error) {
		_, _ = fmt.Fprintln(log, "hello from "+job.ID)
		switch job.ID {
		case good:
			return json.RawMessage(`{"n":1}`), nil
		case broken:
			panic("boom")
		case huge:
			return json.Marshal(strings.Repeat("x", 9<<20))
		}
		return nil, errors.New("it did not work")
	})})
	if j := e.final(good); j.State != model.RunnerJobSucceeded || string(j.Result) != `{"n":1}` || j.Claims != 1 {
		t.Errorf("good = %+v", j)
	}
	if j := e.final(bad); j.State != model.RunnerJobFailed || j.Error != "it did not work" {
		t.Errorf("bad = %+v", j)
	}
	if j := e.final(broken); j.State != model.RunnerJobFailed || !strings.Contains(j.Error, "boom") {
		t.Errorf("broken = %+v", j)
	}
	if j := e.final(huge); j.State != model.RunnerJobFailed || j.Error == "" {
		t.Errorf("huge = %.300v", j)
	}
	logs, _ := filepath.Glob(filepath.Join(e.dir, "logs", "*"))
	found := false
	for _, l := range logs {
		b, _ := os.ReadFile(l) //nolint:gosec // the test's own directory
		found = found || string(b) == "hello from "+good+"\n"
	}
	if !found {
		t.Errorf("no log of the job in %v", logs)
	}
	rs, err := e.client.ListRunners(t.Context())
	e.must(err)
	for _, r := range rs {
		if r.Name == "laptop" && (r.Version != "v1" || !r.Capabilities.Tools["git"].Found) {
			t.Errorf("runner = %+v", r)
		}
	}
	p.stop()
	if err := p.wait(); err != nil {
		t.Errorf("a normal stop returned %v", err)
	}
	if left := e.spooled(); len(left) != 0 {
		t.Errorf("results are left: %v", left)
	}
}

// The server restarts while a job runs and the job ends before it is back.
func TestServerRestartsInTheMiddleOfAJob(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	started, finish := make(chan bool, 2), make(chan bool)
	e.run(worker.Options{Exec: stub(func(ctx context.Context, _ model.RunnerClaimedJob, _ io.Writer) (json.RawMessage, error) {
		started <- true
		select {
		case <-finish:
			return json.RawMessage(`"kept"`), nil
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	})})
	id := e.enqueue(changeKind)
	receive(t, started, "start")
	e.stopServer()
	finish <- true
	eventually(t, func() string { return "no result on disk" }, func() bool { return len(e.spooled()) == 1 })
	e.startServer()
	if j := e.final(id); j.State != model.RunnerJobSucceeded || string(j.Result) != `"kept"` || j.Claims != 1 {
		t.Errorf("job = %+v", j)
	}
	eventually(t, func() string { return "the result stays on disk" }, func() bool { return len(e.spooled()) == 0 })
}

// faulty is a connection that can be cut, and that can lose an answer.
type faulty struct {
	worker.API
	down       atomic.Bool
	loseAnswer atomic.Bool
	reports    atomic.Int32
}

var errCut = errors.New("connection cut")

func (f *faulty) Heartbeat(ctx context.Context, in model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error) {
	if f.down.Load() {
		return nil, errCut
	}
	return f.API.Heartbeat(ctx, in)
}

func (f *faulty) Report(ctx context.Context, id string, in model.RunnerJobReport) error {
	if f.down.Load() {
		return errCut
	}
	err := f.API.Report(ctx, id, in)
	f.reports.Add(1)
	if err == nil && f.loseAnswer.CompareAndSwap(true, false) {
		return errCut
	}
	return err
}

func TestNetworkIsAwayLongerThanTheLease(t *testing.T) {
	t.Parallel()
	e := newEnvWithLease(t, shortLease)
	api := &faulty{API: e.api()}
	started, stopped := make(chan string, 4), make(chan string, 4)
	var runs sync.Map
	e.run(worker.Options{API: api, Exec: stub(func(ctx context.Context, job model.RunnerClaimedJob, _ io.Writer) (json.RawMessage, error) {
		if _, again := runs.LoadOrStore(job.ID, true); again {
			return json.RawMessage(`"second"`), nil
		}
		started <- job.ID
		<-ctx.Done()
		stopped <- job.ID
		return nil, ctx.Err()
	})})
	read, change := e.enqueue(readKind), e.enqueue(changeKind)
	receive(t, started, "start")
	receive(t, started, "start")
	api.down.Store(true)
	cut := time.Now()
	receive(t, stopped, "stop")
	receive(t, stopped, "stop")
	// The runner has to stop before the server gives the job to another one.
	if d := time.Since(cut); d > e.lease+500*time.Millisecond {
		t.Errorf("stopped after %s", d)
	}
	if j := e.final(change); j.State != model.RunnerJobFailed || j.Claims != 1 {
		t.Errorf("change = %+v", j)
	}
	api.down.Store(false)
	if j := e.final(read); j.State != model.RunnerJobSucceeded || string(j.Result) != `"second"` || j.Claims != 2 {
		t.Errorf("read = %+v", j)
	}
}

func TestAnswerToTheReportIsLost(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	api := &faulty{API: e.api()}
	api.loseAnswer.Store(true)
	e.run(worker.Options{API: api, Exec: stub(done)})
	id := e.enqueue(changeKind)
	eventually(t, func() string { return "the report was not repeated" }, func() bool { return api.reports.Load() == 2 && len(e.spooled()) == 0 })
	if j := e.final(id); j.State != model.RunnerJobSucceeded || string(j.Result) != `"done"` {
		t.Errorf("job = %+v", j)
	}
}

func TestRunnerIsKilled(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cmd := exec.Command(os.Args[0]) //nolint:gosec // this test binary
	cmd.Env = append(os.Environ(), childURL+"="+e.url(), "MILEPOST_TEST_RUNNER_TOKEN="+e.token, "MILEPOST_TEST_RUNNER_STATE="+e.state)
	e.must(cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	read, change := e.enqueue(readKind), e.enqueue(changeKind)
	for _, id := range []string{read, change} {
		e.until(id, func(j *model.RunnerJob) bool { return j.State == model.RunnerJobRunning })
	}
	e.must(cmd.Process.Kill())
	_ = cmd.Wait()

	// The next process takes the state over and ends the claims at once.
	e.run(worker.Options{Exec: stub(done)})
	if j := e.final(read); j.State != model.RunnerJobSucceeded || j.Claims != 2 {
		t.Errorf("read = %+v", j)
	}
	if j := e.final(change); j.State != model.RunnerJobFailed || j.Claims != 1 || j.Error == "" {
		t.Errorf("change = %+v", j)
	}
}

func TestCancel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	started := make(chan bool, 1)
	e.run(worker.Options{Exec: stub(func(ctx context.Context, _ model.RunnerClaimedJob, _ io.Writer) (json.RawMessage, error) {
		started <- true
		<-ctx.Done()
		return nil, ctx.Err()
	})})
	id := e.enqueue(readKind)
	receive(t, started, "start")
	_, err := e.st.CancelRunnerJob(t.Context(), id)
	e.must(err)
	if j := e.final(id); j.State != model.RunnerJobCanceled {
		t.Errorf("job = %+v", j)
	}
}

// A result an earlier process could not deliver goes out before the heartbeat
// that would end its claim.
func TestResultOfAnEarlierProcess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c := client.NewRunner(e.url(), e.token)
	_, err := c.Heartbeat(t.Context(), model.RunnerHeartbeat{InstanceID: "old", Starting: true, Protocol: model.RunnerProtocol})
	e.must(err)
	id := e.enqueue(changeKind)
	claimed, err := c.Claim(t.Context(), model.RunnerClaimRequest{InstanceID: "old", Class: model.RunnerClassOps, Slots: 1}, 0)
	e.must(err)
	b, err := json.Marshal(map[string]any{"job_id": id, "report": model.RunnerJobReport{ClaimToken: claimed.Jobs[0].ClaimToken, Outcome: model.RunnerOutcomeSuccess, Result: json.RawMessage(`"old"`)}})
	e.must(err)
	e.must(os.MkdirAll(e.state, 0o700))
	// Neither a broken file nor a result nobody waits for keeps it from starting.
	for name, data := range map[string][]byte{id: b, "x": []byte("{"),
		"gone": []byte(`{"job_id":"gone","report":{"claim_token":"t","outcome":"success"}}`)} {
		e.must(os.WriteFile(filepath.Join(e.state, "result-"+name+".json"), data, 0o600))
	}
	e.run(worker.Options{Exec: stub(done)})
	if j := e.final(id); j.State != model.RunnerJobSucceeded || string(j.Result) != `"old"` {
		t.Errorf("job = %+v", j)
	}
	eventually(t, func() string { return fmt.Sprint(e.spooled()) }, func() bool {
		left := e.spooled()
		return len(left) == 1 && strings.HasSuffix(left[0], "result-x.json.bad")
	})
}

func TestStop(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		kind  string
		grace time.Duration
		// ends is whether the job comes to its end during the grace.
		ends  bool
		state string
	}{
		"a job that only reads is handed back":  {readKind, time.Minute, false, model.RunnerJobWaiting},
		"a job that changes something may end":  {changeKind, time.Minute, true, model.RunnerJobSucceeded},
		"a job that takes too long is reported": {changeKind, 100 * time.Millisecond, false, model.RunnerJobFailed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			lease := testLease
			if tc.ends {
				lease = shortLease
			}
			e := newEnvWithLease(t, lease)
			started, finish := make(chan bool, 1), make(chan bool, 1)
			p := e.run(worker.Options{StopGrace: tc.grace, Exec: stub(func(ctx context.Context, _ model.RunnerClaimedJob, _ io.Writer) (json.RawMessage, error) {
				started <- true
				select {
				case <-finish:
					return json.RawMessage(`1`), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			})})
			id := e.enqueue(tc.kind)
			receive(t, started, "start")
			p.stop()
			if tc.ends {
				// Longer than the lease: a stop keeps extending it.
				time.Sleep(e.lease + testHeartbeat)
				finish <- true
			}
			if err := p.wait(); err != nil {
				t.Errorf("stop returned %v", err)
			}
			j, err := e.st.GetRunnerJob(context.Background(), id)
			e.must(err)
			if j.State != tc.state || (tc.state == model.RunnerJobFailed && j.Error == "") {
				t.Errorf("job = %+v", j)
			}
		})
	}
}

func TestRevokedAndReplaced(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	started, stopped := make(chan bool, 4), make(chan bool, 4)
	block := stub(func(ctx context.Context, _ model.RunnerClaimedJob, _ io.Writer) (json.RawMessage, error) {
		started <- true
		<-ctx.Done()
		stopped <- true
		return nil, ctx.Err()
	})
	first := e.run(worker.Options{Exec: block})
	e.enqueue(readKind)
	receive(t, started, "start")
	if err := e.run(worker.Options{Exec: block}).wait(); !errors.Is(err, worker.ErrRunning) {
		t.Errorf("a second process with the same state: %v", err)
	}
	second := e.run(worker.Options{Exec: block, StateDir: t.TempDir()})
	if err := first.wait(); !errors.Is(err, worker.ErrReplaced) {
		t.Errorf("the replaced process: %v", err)
	}
	receive(t, stopped, "stop")
	receive(t, started, "start in the second process")
	_, err := e.client.RevokeRunner(t.Context(), "laptop")
	e.must(err)
	if err := second.wait(); !errors.Is(err, worker.ErrRevoked) {
		t.Errorf("the revoked process: %v", err)
	}
	receive(t, stopped, "stop")
	if err := e.run(worker.Options{Exec: block}).wait(); !errors.Is(err, worker.ErrRevoked) {
		t.Errorf("a start after the revocation: %v", err)
	}
}

func TestLocalWorker(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.id = model.LocalRunnerID
	dir := filepath.Join(e.dir, "local-logs")
	id := e.enqueue(readKind)
	p := e.run(worker.Options{API: worker.Local{Store: e.st, Log: server.RunnerLogAppender(dir)}, Exec: stub(func(_ context.Context, _ model.RunnerClaimedJob, log io.Writer) (json.RawMessage, error) {
		_, _ = io.WriteString(log, "hi")
		return json.RawMessage(`1`), nil
	})})
	if j := e.final(id); j.State != model.RunnerJobSucceeded {
		t.Errorf("job = %+v", j)
	}
	logs, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(logs) != 1 {
		t.Errorf("logs = %v", logs)
	}
	p.stop() // before the store closes
	e.must(p.wait())
}

// A claim waits longer than the time the server allows for reading a request.
func TestClaimOutlivesTheBodyReadTimeout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c := client.NewRunner(e.url(), e.token)
	e.st.SetRunnerTiming(time.Minute, time.Minute)
	_, err := c.Heartbeat(t.Context(), model.RunnerHeartbeat{InstanceID: "i", Starting: true, Protocol: model.RunnerProtocol})
	e.must(err)
	const late = 6 * time.Second
	time.AfterFunc(late, func() {
		_, _, _ = e.st.EnqueueRunnerJob(context.Background(), model.RunnerJobSpec{Key: "late", Kind: readKind, PinnedRunnerID: e.id})
	})
	start := time.Now()
	out, err := c.Claim(t.Context(), model.RunnerClaimRequest{InstanceID: "i", Class: model.RunnerClassOps, Slots: 1}, 15*time.Second)
	e.must(err)
	if d := time.Since(start); len(out.Jobs) != 1 || d < late-time.Second || d > late+4*time.Second {
		t.Errorf("%d jobs after %s", len(out.Jobs), d)
	}
}

// hosting is an executor that knows which sessions have a host.
type hosting struct {
	stub
	live  []string
	known bool
}

func (h hosting) Sessions() ([]string, bool) { return h.live, h.known }

// beats records what a worker says in its heartbeats.
type beats struct {
	worker.API
	in chan model.RunnerHeartbeat
}

func (b beats) Heartbeat(ctx context.Context, in model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error) {
	select {
	case b.in <- in:
	default:
	}
	return b.API.Heartbeat(ctx, in)
}

func TestHeartbeatNamesTheSessions(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		exec worker.Executor
		want string
	}{
		"hosts":            {hosting{done, []string{"a", "b"}, true}, `["a","b"]`},
		"no hosts":         {hosting{done, []string{}, true}, `[]`},
		"cannot say":       {hosting{done, nil, false}, `null`},
		"never has a host": {stub(done), `null`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			b := beats{e.api(), make(chan model.RunnerHeartbeat, 1)}
			e.run(worker.Options{API: b, Exec: tc.exec})
			if got, err := json.Marshal(receive(t, b.in, "heartbeat").Sessions); err != nil || string(got) != tc.want {
				t.Fatalf("sessions = %s, %v, want %s", got, err, tc.want)
			}
		})
	}
}

type previewing struct{ stub }

func (previewing) Previews() []model.RunnerPreview {
	return []model.RunnerPreview{{Worktree: "/w/a", URL: "https://studio.example.ts.net/a/"}}
}

func TestHeartbeatNamesThePreviews(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	b := beats{e.api(), make(chan model.RunnerHeartbeat, 1)}
	e.run(worker.Options{API: b, Exec: previewing{done}})
	if got := receive(t, b.in, "heartbeat").Previews; len(got) != 1 || got[0].Worktree != "/w/a" {
		t.Fatalf("previews = %+v", got)
	}
}

type loaded struct{ stub }

func (loaded) Load() *model.RunnerLoad { return &model.RunnerLoad{MemoryUsed: 1, MemoryTotal: 2} }

// strict answers like a server of some version: it refuses a load unless it
// accepts one, as the schema of an older server does.
type strict struct {
	worker.API
	accepts *atomic.Bool
	in      chan model.RunnerHeartbeat
}

func (s strict) Heartbeat(ctx context.Context, in model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error) {
	select {
	case s.in <- in:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	accepts := s.accepts.Load()
	if in.Load != nil && !accepts {
		return nil, errors.New("422: unexpected property load")
	}
	out, err := s.API.Heartbeat(ctx, in)
	if out != nil {
		out.AcceptsLoad = accepts
	}
	return out, err
}

func TestHeartbeatSendsTheLoadOnlyToAServerThatTakesIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := strict{e.api(), new(atomic.Bool), make(chan model.RunnerHeartbeat)}
	e.run(worker.Options{API: s, Exec: loaded{done}})
	next := func() *model.RunnerLoad { return receive(t, s.in, "heartbeat").Load }
	for range 3 {
		if l := next(); l != nil {
			t.Fatalf("an older server was sent %+v", l)
		}
	}
	s.accepts.Store(true)
	// until waits for the heartbeat that has a load or has none.
	until := func(want bool) {
		t.Helper()
		for range 4 {
			if (next() != nil) == want {
				return
			}
		}
		t.Fatalf("no heartbeat with load = %v", want)
	}
	until(true)
	// The server was replaced by the older one again.
	s.accepts.Store(false)
	until(false)
	if l := next(); l != nil {
		t.Fatalf("the older server was sent %+v again", l)
	}
}

type keeper struct {
	stub
	in chan time.Duration
}

func (k keeper) KeepFiles(d time.Duration) {
	select {
	case k.in <- d:
	default:
	}
}

// retaining answers heartbeats with how long session files stay.
type retaining struct {
	worker.API
	ms int64
}

func (r retaining) Heartbeat(ctx context.Context, in model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error) {
	out, err := r.API.Heartbeat(ctx, in)
	if out != nil {
		out.SessionFilesMS = r.ms
	}
	return out, err
}

func TestHeartbeatTellsHowLongFilesStay(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	k := keeper{done, make(chan time.Duration, 1)}
	e.run(worker.Options{API: retaining{e.api(), 2000}, Exec: k})
	if got := receive(t, k.in, "retention"); got != 2*time.Second {
		t.Fatalf("retention = %v", got)
	}
}
