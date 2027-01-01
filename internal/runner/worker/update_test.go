package worker_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner/worker"
)

// following is an Updater whose Run is a script.
type following struct {
	run func(ctx context.Context, h worker.Host, say func(string)) bool

	mu          sync.Mutex
	state       string
	answers     []model.RunnerHeartbeatReply
	unreachable int
	refused     error
}

func (f *following) Report() model.RunnerUpdate {
	f.mu.Lock()
	defer f.mu.Unlock()
	return model.RunnerUpdate{State: f.state, Commit: "abc"}
}

func (f *following) say(state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = state
}

func (f *following) Answered(r model.RunnerHeartbeatReply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, r)
}

func (f *following) Unreachable() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unreachable++
}

func (f *following) Refused(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refused = err
}

func (f *following) Run(ctx context.Context, h worker.Host) bool {
	if f.run == nil {
		<-ctx.Done()
		return false
	}
	return f.run(ctx, h, f.say)
}

// reported returns the state the server has of the runner.
func (e *env) reported() string {
	runners, err := e.st.ListRunners(context.Background())
	e.must(err)
	for _, r := range runners {
		if r.ID == e.id && r.Update != nil {
			return r.Update.State
		}
	}
	return ""
}

func TestDrainLetsJobsEndAndTakesNoNewOnes(t *testing.T) {
	t.Parallel()
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprint("canceled ", canceled), func(t *testing.T) {
			t.Parallel()
			e := newEnvWithLease(t, shortLease)
			started, finish, drain := make(chan string, 4), make(chan struct{}), make(chan struct{})
			drained := make(chan error, 1)
			u := &following{run: func(ctx context.Context, h worker.Host, say func(string)) bool {
				<-drain
				say(model.RunnerUpdateDraining)
				drained <- h.Drain(ctx)
				say(model.RunnerUpdateRestarting)
				h.Tell(ctx)
				return true
			}}
			p := e.run(worker.Options{Updater: u, Exec: stub(func(ctx context.Context, j model.RunnerClaimedJob, _ io.Writer) (json.RawMessage, error) {
				started <- j.ID
				select {
				case <-finish:
					return json.RawMessage(`{"tools":{}}`), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			})})
			// A job that only reads, which an ordinary stop would cut off.
			first := e.enqueue(readKind)
			receive(t, started, "start")
			close(drain)
			eventually(t, e.reported, func() bool { return e.reported() == model.RunnerUpdateDraining })
			second := e.enqueue(readKind)
			// Longer than a lease, so the heartbeat must go on too.
			time.Sleep(shortLease + shortLease/2)
			select {
			case err := <-drained:
				t.Fatalf("the drain did not wait for the job: %v", err)
			case id := <-started:
				t.Fatalf("job %s started while draining (second is %s)", id, second)
			default:
			}
			want := model.RunnerJobSucceeded
			if canceled {
				want = model.RunnerJobCanceled
				_, err := e.st.CancelRunnerJob(t.Context(), first)
				e.must(err)
			} else {
				close(finish)
			}
			if err := receive(t, drained, "end of the drain"); err != nil {
				t.Fatal(err)
			}
			if err := p.wait(); err != nil {
				t.Fatalf("the worker ended with %v", err)
			}
			if j, err := e.st.GetRunnerJob(t.Context(), first); err != nil || j.State != want {
				t.Errorf("first job = %+v, %v", j, err)
			}
			if j, err := e.st.GetRunnerJob(t.Context(), second); err != nil || j.State != model.RunnerJobWaiting {
				t.Errorf("second job = %+v, %v", j, err)
			}
			if got := e.reported(); got != model.RunnerUpdateRestarting {
				t.Errorf("the server was told %q", got)
			}
		})
	}
}

// The claim that is open when the drain begins can still be answered with a job.
func TestDrainWaitsForAnOpenClaim(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	started, finish, drain := make(chan bool, 1), make(chan struct{}), make(chan struct{})
	drained := make(chan error, 1)
	u := &following{state: model.RunnerUpdateDownloading, run: func(ctx context.Context, h worker.Host, _ func(string)) bool {
		<-drain
		drained <- h.Drain(ctx) // the server does not know yet
		return true
	}}
	claiming := make(chan struct{}, 8)
	p := e.run(worker.Options{API: claims{e.api(), claiming}, Updater: u, Exec: stub(func(context.Context, model.RunnerClaimedJob, io.Writer) (json.RawMessage, error) {
		started <- true
		<-finish
		return json.RawMessage(`{"tools":{}}`), nil
	})})
	receive(t, claiming, "claim")
	receive(t, claiming, "claim of the other class")
	close(drain)
	id := e.enqueue(readKind)
	receive(t, started, "start")
	select {
	case err := <-drained:
		t.Fatalf("the drain forgot the job: %v", err)
	case <-time.After(3 * drainLook):
	}
	close(finish)
	// The next heartbeat tells the server, which then answers the other claim.
	u.say(model.RunnerUpdateDraining)
	e.must(receive(t, drained, "end of the drain"))
	e.must(p.wait())
	if j := e.final(id); j.State != model.RunnerJobSucceeded {
		t.Errorf("job = %+v", j)
	}
}

// drainLook is how often a drain looks.
const drainLook = 100 * time.Millisecond

type claims struct {
	worker.API
	seen chan struct{}
}

func (c claims) Claim(ctx context.Context, in model.RunnerClaimRequest, wait time.Duration) (*model.RunnerClaimReply, error) {
	select {
	case c.seen <- struct{}{}:
	default:
	}
	return c.API.Claim(ctx, in, wait)
}

func TestResumeTakesJobsAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u := &following{run: func(ctx context.Context, h worker.Host, say func(string)) bool {
		say(model.RunnerUpdateDraining)
		_ = h.Drain(ctx)
		say(model.RunnerUpdateFailed)
		h.Tell(ctx)
		h.Resume()
		<-ctx.Done()
		return false
	}}
	e.run(worker.Options{Updater: u, Exec: stub(done)})
	if j := e.final(e.enqueue(readKind)); j.State != model.RunnerJobSucceeded {
		t.Errorf("job = %+v", j)
	}
}

// An older server refuses a heartbeat with a field it does not know.
type older struct {
	worker.API
	sent chan *model.RunnerUpdate
}

func (o older) Heartbeat(ctx context.Context, in model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error) {
	out, err := o.API.Heartbeat(ctx, in)
	if out != nil {
		out.AcceptsUpdate = false
	}
	select {
	case o.sent <- in.Update:
	default:
	}
	return out, err
}

func TestHeartbeatHidesTheUpdateFromAnOlderServer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	sent := make(chan *model.RunnerUpdate, 3)
	e.run(worker.Options{API: older{e.api(), sent}, Updater: &following{state: model.RunnerUpdateOff}, Exec: stub(done)})
	for range 3 {
		if got := receive(t, sent, "heartbeat"); got != nil {
			t.Fatalf("sent %+v", got)
		}
	}
}

// starting answers the first heartbeats with an error.
type starting struct {
	worker.API
	err error
}

func (s starting) Heartbeat(context.Context, model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error) {
	return nil, s.err
}

func TestUpdaterLearnsHowTheStartWent(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		err     error
		refused bool
	}{
		"refused":         {worker.ErrRefused, true},
		"token not taken": {worker.ErrRevoked, true},
		"server is down":  {errors.New("connection refused"), false},
		// Somebody else runs here. That says nothing about this version.
		"replaced": {worker.ErrReplaced, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			u := &following{}
			p := e.run(worker.Options{API: starting{e.api(), tt.err}, Updater: u, Exec: stub(done)})
			down := name == "server is down"
			if down {
				eventually(t, func() string { return "not told" }, func() bool { u.mu.Lock(); defer u.mu.Unlock(); return u.unreachable > 0 })
				p.stop()
				e.must(p.wait())
			} else if err := p.wait(); !errors.Is(err, tt.err) {
				t.Fatalf("ended with %v", err)
			}
			u.mu.Lock()
			defer u.mu.Unlock()
			if (u.refused != nil) != tt.refused || (u.unreachable > 0) != down || len(u.answers) != 0 {
				t.Errorf("refused %v, unreachable %d, answers %d", u.refused, u.unreachable, len(u.answers))
			}
		})
	}
}
