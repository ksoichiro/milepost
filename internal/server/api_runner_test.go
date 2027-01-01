package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
)

func wantStatus(t *testing.T, what string, err error, status int) {
	t.Helper()
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != status {
		t.Errorf("%s: err = %v, want %d", what, err, status)
	}
}

func withServerToken(o *server.Options) { o.Token = "secret" }

// connectRunner adds and registers a runner and sends its first heartbeat.
func connectRunner(t *testing.T, url string, c *client.Client, name string) *client.Runner {
	t.Helper()
	e, err := c.AddRunner(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := client.NewRunner(url, "").WithHTTPClient(testHTTPClient(t)).Register(t.Context(), e.Code)
	if err != nil {
		t.Fatal(err)
	}
	if reg.Name != name || reg.Token == "" {
		t.Fatalf("registration = %+v", reg)
	}
	r := client.NewRunner(url, reg.Token).WithHTTPClient(testHTTPClient(t))
	if _, err := r.Heartbeat(t.Context(), beat(true)); err != nil {
		t.Fatal(err)
	}
	return r
}

func beat(starting bool) model.RunnerHeartbeat {
	return model.RunnerHeartbeat{InstanceID: "i1", Starting: starting, Protocol: model.RunnerProtocol, Version: "test", OS: "darwin", Arch: "arm64",
		Capabilities: model.RunnerCapabilities{Tools: map[string]model.RunnerTool{"codex": {Found: true, Version: "1"}}}}
}

var claimOps = model.RunnerClaimRequest{InstanceID: "i1", Class: model.RunnerClassOps, Slots: 4}

func TestRunnerJobOverHTTP(t *testing.T) {
	t.Parallel()
	logs := t.TempDir()
	ts, c := newTestServer(t, withServerToken, func(o *server.Options) { o.RunnerLogDir = logs })
	r := connectRunner(t, ts.URL, c, "studio")

	// A waiting claim is answered as soon as there is a job.
	type claim struct {
		out *model.RunnerClaimReply
		err error
	}
	got := make(chan claim, 1)
	go func() {
		out, err := r.Claim(context.Background(), claimOps, 30*time.Second)
		got <- claim{out, err}
	}()
	job, err := c.ProbeRunner(t.Context(), "studio", model.RunnerProbeInput{Kind: model.RunnerJobProbeVersions})
	if err != nil {
		t.Fatal(err)
	}
	cl := <-got
	if cl.err != nil || len(cl.out.Jobs) != 1 || cl.out.Jobs[0].ID != job.ID {
		t.Fatalf("claim = %+v, %v", cl.out, cl.err)
	}
	token := cl.out.Jobs[0].ClaimToken

	// The log is written at offsets. A repeated piece changes nothing and a gap
	// is refused.
	for _, p := range []struct {
		offset int64
		data   string
		size   int64
	}{{0, "one\n", 4}, {4, "two\n", 8}, {4, "two\n", 8}} {
		out, err := r.AppendLog(t.Context(), job.ID, model.RunnerJobLog{ClaimToken: token, Offset: p.offset, Data: []byte(p.data)})
		if err != nil || out.Size != p.size {
			t.Fatalf("append %+v = %+v, %v", p, out, err)
		}
	}
	_, err = r.AppendLog(t.Context(), job.ID, model.RunnerJobLog{ClaimToken: token, Offset: 100, Data: []byte("x")})
	wantStatus(t, "gap in the log", err, http.StatusConflict)
	_, err = r.AppendLog(t.Context(), job.ID, model.RunnerJobLog{ClaimToken: "other", Data: []byte("x")})
	wantStatus(t, "log with another token", err, http.StatusConflict)
	files, _ := filepath.Glob(filepath.Join(logs, "*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("log files = %v", files)
	}
	if b, _ := os.ReadFile(files[0]); string(b) != "one\ntwo\n" {
		t.Errorf("log = %q", b)
	}

	report := model.RunnerJobReport{ClaimToken: token, Outcome: model.RunnerOutcomeSuccess, Result: []byte(`{"tools":{"git":{"found":true}}}`)}
	if err := r.Report(t.Context(), job.ID, report); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, "the same report again", r.Report(t.Context(), job.ID, report), http.StatusConflict)
	done, err := c.GetRunnerJob(t.Context(), job.ID)
	if err != nil || done.State != model.RunnerJobSucceeded || len(done.Result) == 0 {
		t.Errorf("job = %+v, %v", done, err)
	}
}

func TestRunnerRequestErrors(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t, withServerToken)
	r := connectRunner(t, ts.URL, c, "studio")

	bad := claimOps
	bad.InstanceID = "other"
	_, err := r.Claim(t.Context(), bad, 0)
	wantStatus(t, "claim of another process", err, http.StatusConflict)
	hb := beat(false)
	hb.InstanceID = "other"
	_, err = r.Heartbeat(t.Context(), hb)
	wantStatus(t, "heartbeat of another process", err, http.StatusConflict)
	wantStatus(t, "unknown job", r.Report(t.Context(), "nope", model.RunnerJobReport{ClaimToken: "x", Outcome: "success"}), http.StatusNotFound)
	_, err = r.AppendLog(t.Context(), "nope", model.RunnerJobLog{ClaimToken: "x", Data: []byte("x")})
	wantStatus(t, "log without a directory", err, http.StatusServiceUnavailable)
	_, err = client.NewRunner(ts.URL, "").WithHTTPClient(testHTTPClient(t)).Register(t.Context(), "mprc_wrong")
	wantStatus(t, "unknown code", err, http.StatusUnprocessableEntity)

	if _, err := c.RevokeRunner(t.Context(), "studio"); err != nil {
		t.Fatal(err)
	}
	_, err = r.Heartbeat(t.Context(), beat(false))
	wantStatus(t, "revoked runner", err, http.StatusUnauthorized)
}

// A server without a token would hand the code to anyone who asks.
func TestRunnersNeedAServerToken(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	_, err := c.AddRunner(t.Context(), "studio")
	wantStatus(t, "add", err, http.StatusForbidden)
	_, err = c.NewRunnerCode(t.Context(), "local")
	wantStatus(t, "code", err, http.StatusForbidden)
	_, err = client.NewRunner(ts.URL, "").WithHTTPClient(testHTTPClient(t)).Register(t.Context(), "x")
	wantStatus(t, "register", err, http.StatusForbidden)
	if l, err := c.ListRunners(t.Context()); err != nil || len(l) != 1 || l[0].ID != model.LocalRunnerID {
		t.Errorf("runners = %+v, %v", l, err)
	}
}

func TestRunnerOwnerEndpoints(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t, withServerToken)
	connectRunner(t, ts.URL, c, "studio")
	ctx := t.Context()

	name, off := "attic", false
	got, err := c.UpdateRunner(ctx, "studio", model.UpdateRunnerInput{Name: &name, Enabled: &off})
	if err != nil || got.Name != "attic" || got.Status != model.RunnerDisabled {
		t.Fatalf("update = %+v, %v", got, err)
	}
	if e, err := c.NewRunnerCode(ctx, "attic"); err != nil || e.Code == "" {
		t.Errorf("code = %+v, %v", e, err)
	}
	job, err := c.ProbeRunner(ctx, "attic", model.RunnerProbeInput{Kind: model.RunnerJobProbeUsage, Backend: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if l, err := c.ListRunnerJobs(ctx, model.RunnerJobWaiting, "attic"); err != nil || len(l) != 1 || l[0].ID != job.ID {
		t.Errorf("jobs = %+v, %v", l, err)
	}
	if j, err := c.CancelRunnerJob(ctx, job.ID); err != nil || j.State != model.RunnerJobCanceled {
		t.Errorf("cancel = %+v, %v", j, err)
	}
	_, err = c.ListRunnerJobs(ctx, "sleeping", "")
	wantStatus(t, "unknown state", err, http.StatusUnprocessableEntity)

	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Name: "P", Prefix: "PRJ"}); err != nil {
		t.Fatal(err)
	}
	set, err := c.SetProjectRunners(ctx, "prj", []model.ProjectRunnerInput{{Runner: "attic", RepoPath: "/srv/p"}})
	if err != nil || len(set) != 1 || set[0].RepoPath != "/srv/p" {
		t.Fatalf("set = %+v, %v", set, err)
	}
	if l, err := c.ProjectRunners(ctx, "PRJ"); err != nil || len(l) != 1 || l[0].Name != "attic" {
		t.Errorf("project runners = %+v, %v", l, err)
	}
	if set, err := c.SetProjectRunners(ctx, "PRJ", nil); err != nil || len(set) != 0 {
		t.Errorf("clear = %+v, %v", set, err)
	}
	if l, err := c.SetDefaultRunners(ctx, []string{"attic", "local"}); err != nil || len(l) != 2 {
		t.Errorf("set defaults = %+v, %v", l, err)
	}
	if l, err := c.DefaultRunners(ctx); err != nil || len(l) != 2 || l[0].Name != "attic" {
		t.Errorf("defaults = %+v, %v", l, err)
	}
}

func TestHeartbeatSaysHowLongSessionFilesStay(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t, withServerToken, func(o *server.Options) { o.SessionFiles = time.Hour })
	r := connectRunner(t, ts.URL, c, "studio")
	out, err := r.Heartbeat(t.Context(), beat(false))
	if err != nil || out.SessionFilesMS != time.Hour.Milliseconds() {
		t.Fatalf("reply = %+v, %v", out, err)
	}
}

func TestRunnerLimitAndLoadOverHTTP(t *testing.T) {
	t.Parallel()
	as := &fakeAutoStart{}
	ts, c := newTestServer(t, withServerToken, func(o *server.Options) { o.AutoStart = as })
	r := connectRunner(t, ts.URL, c, "studio")
	ctx := t.Context()

	limit := 2
	got, err := c.UpdateRunner(ctx, "studio", model.UpdateRunnerInput{MaxSessions: &limit})
	if err != nil || got.MaxSessions != 2 || got.WorkingSessions != 0 || got.Load != nil {
		t.Fatalf("update = %+v, %v", got, err)
	}
	if as.wakes.Load() != 1 {
		t.Errorf("auto start was woken %d times, want 1", as.wakes.Load())
	}
	if _, err := c.UpdateRunner(ctx, "local", model.UpdateRunnerInput{MaxSessions: &limit}); err != nil {
		t.Errorf("limit of this server: %v", err)
	}
	for _, bad := range []int{-1, model.MaxRunnerSessions + 1} {
		_, err := c.UpdateRunner(ctx, "studio", model.UpdateRunnerInput{MaxSessions: &bad})
		wantStatus(t, "limit out of range", err, http.StatusUnprocessableEntity)
	}

	cpu, in := 0, beat(false)
	in.Load = &model.RunnerLoad{CPUPercent: &cpu, MemoryUsed: 3, MemoryTotal: 8}
	if out, err := r.Heartbeat(ctx, in); err != nil || !out.AcceptsLoad {
		t.Fatalf("heartbeat = %+v, %v", out, err)
	}
	l, err := c.ListRunners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, rn := range l {
		if rn.Name == "studio" && (rn.Load == nil || rn.Load.CPUPercent == nil || *rn.Load.CPUPercent != 0 || rn.Load.MemoryTotal != 8) {
			t.Errorf("load = %+v", rn.Load)
		}
	}
}

// usageAnswer is what a runner reads from a CLI.
const usageAnswer = `{"status":"allowed","unifiedWindows":{"five_hour":{"utilization":0.42,"resetsAt":1793422800,"status":"allowed"}}}`

func TestAgentRateLimitOfARunner(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t, withServerToken, func(o *server.Options) {
		o.UsageProbe = func(context.Context, string) (json.RawMessage, error) {
			t.Error("the server ran its own CLI for a runner")
			return nil, errors.New("not here")
		}
	})
	r := connectRunner(t, ts.URL, c, "studio")
	runners, err := c.ListRunners(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	studio := runners[slices.IndexFunc(runners, func(r model.Runner) bool { return r.Name == "studio" })].ID
	type usage struct {
		FiveHour *model.RateLimitWindow `json:"five_hour"`
		Detail   string                 `json:"detail"`
	}
	call := func(ctx context.Context, method, path, query string) (int, usage) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, ts.URL+"/api/v1/agent-sessions/rate-limit"+path+"?"+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		res, err := testHTTPClient(t).Do(req)
		if err != nil {
			t.Error(err)
			return 0, usage{}
		}
		defer func() { _ = res.Body.Close() }()
		var out usage
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Error(err)
		}
		return res.StatusCode, out
	}
	// answer reports on the next job of the runner.
	answer := func(report model.RunnerJobReport) {
		t.Helper()
		got, err := r.Claim(t.Context(), claimOps, 30*time.Second)
		if err != nil || len(got.Jobs) != 1 || got.Jobs[0].Kind != model.RunnerJobProbeUsage {
			t.Errorf("claim = %+v, %v", got, err)
			return
		}
		report.ClaimToken = got.Jobs[0].ClaimToken
		if err := r.Report(t.Context(), got.Jobs[0].ID, report); err != nil {
			t.Error(err)
		}
	}
	refresh := func(report model.RunnerJobReport) (status int, out usage) {
		t.Helper()
		done := make(chan struct{})
		go func() {
			defer close(done)
			status, out = call(t.Context(), http.MethodPost, "/refresh", "backend=codex&runner_id="+studio)
		}()
		answer(report)
		<-done
		return status, out
	}

	status, out := refresh(model.RunnerJobReport{Outcome: model.RunnerOutcomeSuccess, Result: []byte(usageAnswer)})
	if status != http.StatusOK || out.FiveHour == nil || out.FiveHour.Utilization != 0.42 {
		t.Fatalf("refresh = %d %+v", status, out)
	}
	if status, out := call(t.Context(), http.MethodGet, "", "backend=codex&runner_id="+studio); status != http.StatusOK || out.FiveHour == nil || out.FiveHour.Utilization != 0.42 {
		t.Errorf("stored usage = %d %+v", status, out)
	}
	for _, q := range []string{"backend=codex", "backend=codex&runner_id=local", "backend=claude&runner_id=" + studio} {
		if status, out := call(t.Context(), http.MethodGet, "", q); status != http.StatusOK || out.FiveHour != nil {
			t.Errorf("%s = %d %+v, want no value", q, status, out)
		}
	}

	status, out = refresh(model.RunnerJobReport{Outcome: model.RunnerOutcomeFailure, Error: "not signed in"})
	if status != http.StatusBadGateway || !strings.Contains(out.Detail, "studio") || !strings.Contains(out.Detail, "not signed in") {
		t.Errorf("failed refresh = %d %+v, want 502 with the runner and the reason", status, out)
	}

	refused := func(query string, want int, parts ...string) {
		t.Helper()
		status, out := call(t.Context(), http.MethodPost, "/refresh", query)
		if status != want {
			t.Errorf("refresh %s = %d %+v, want %d", query, status, out, want)
		}
		for _, p := range parts {
			if !strings.Contains(out.Detail, p) {
				t.Errorf("refresh %s says %q, want %q in it", query, out.Detail, p)
			}
		}
	}
	refused("backend=claude&runner_id="+studio, http.StatusServiceUnavailable, "studio", "claude")
	refused("backend=codex&runner_id=nope", http.StatusNotFound)
	if status, _ := call(t.Context(), http.MethodGet, "", "runner_id=nope"); status != http.StatusNotFound {
		t.Errorf("usage of an unknown runner = %d, want 404", status)
	}
	off := false
	if _, err := c.UpdateRunner(t.Context(), "studio", model.UpdateRunnerInput{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	refused("backend=codex&runner_id="+studio, http.StatusServiceUnavailable, "studio is disabled")
	// Nothing is left that would run later.
	if l, err := c.ListRunnerJobs(t.Context(), model.RunnerJobWaiting, "studio"); err != nil || len(l) != 0 {
		t.Errorf("waiting jobs = %+v, %v", l, err)
	}
	// What was read before stays readable.
	if _, out := call(t.Context(), http.MethodGet, "", "backend=codex&runner_id="+studio); out.FiveHour == nil {
		t.Error("the stored usage of a disabled runner is gone")
	}
}

// The names are part of the update contract, so the answer is read as text.
func TestHeartbeatTellsTheCommitOfTheServer(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("ab", 20)
	for name, tt := range map[string]struct {
		commit string
		want   any
	}{"clean build": {commit, commit}, "local build": {"", nil}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ts, c := newTestServer(t, withServerToken, func(o *server.Options) { o.Commit = tt.commit })
			r := connectRunner(t, ts.URL, c, "mac")
			out, err := r.Heartbeat(t.Context(), beat(false))
			if err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(out)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			if got["server_commit"] != tt.want || got["accepts_update"] != true {
				t.Fatalf("reply = %s", b)
			}
		})
	}
}

func TestRetryRunnerUpdateIsForPersons(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t, withServerToken)
	r := connectRunner(t, ts.URL, c, "mac")
	in := beat(false)
	// A state this server does not know yet must not make the runner look broken.
	in.Update = &model.RunnerUpdate{State: "from_the_future"}
	if _, err := r.Heartbeat(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	in.Update = &model.RunnerUpdate{State: model.RunnerUpdateFailed, Message: "did not start"}
	if _, err := r.Heartbeat(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, actor, agent string
		status             int
	}{
		{"agent actor", "claude-code", "", http.StatusForbidden},
		{"no actor", "", "", http.StatusForbidden},
		{"agent session", "owner", "s1", http.StatusForbidden},
		{"person", "owner", "", http.StatusOK},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/runners/mac/retry-update", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		if tt.actor != "" {
			req.Header.Set("X-Milepost-Actor", tt.actor)
		}
		if tt.agent != "" {
			req.Header.Set("X-Milepost-Agent", tt.agent)
		}
		resp, err := testHTTPClient(t).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tt.status {
			t.Errorf("%s: %d, want %d", tt.name, resp.StatusCode, tt.status)
		}
	}
	if out, err := r.Heartbeat(t.Context(), in); err != nil || out.Retry != 1 {
		t.Fatalf("reply = %+v, %v", out, err)
	}
}
