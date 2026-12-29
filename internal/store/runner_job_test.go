package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestRunnerJobEligibility(t *testing.T) {
	withTestKinds(t)
	const lease = 60 * time.Second
	tests := []struct {
		name string
		// prepare gets the IDs of first and second, both online and listed in
		// this order, and returns the job to enqueue.
		prepare func(e *runnerEnv, first, second string) model.RunnerJobSpec
		want    string
	}{
		{"the first runner of the list", nil, "first"},
		{"no fallback while the first is busy", func(e *runnerEnv, first, _ string) model.RunnerJobSpec {
			for _, k := range []string{"b1", "b2", "b3", "b4"} {
				e.enqueue(model.RunnerJobSpec{Key: k, PinnedRunnerID: first})
			}
			e.claimN(first, model.RunnerClassOps, 4)
			return model.RunnerJobSpec{}
		}, "first"},
		{"offline first runner", func(e *runnerEnv, _, second string) model.RunnerJobSpec {
			e.t = e.t.Add(lease)
			e.beat(second)
			return model.RunnerJobSpec{}
		}, "second"},
		{"disabled first runner", func(e *runnerEnv, _, _ string) model.RunnerJobSpec {
			off := false
			_, err := e.s.UpdateRunner(e.ctx, "first", model.UpdateRunnerInput{Enabled: &off})
			e.must(err)
			return model.RunnerJobSpec{}
		}, "second"},
		{"revoked first runner", func(e *runnerEnv, _, _ string) model.RunnerJobSpec {
			_, err := e.s.RevokeRunner(e.ctx, "first")
			e.must(err)
			return model.RunnerJobSpec{}
		}, "second"},
		{"first runner without the tool", func(e *runnerEnv, first, _ string) model.RunnerJobSpec {
			e.beatWith(first, model.RunnerHeartbeat{Capabilities: model.RunnerCapabilities{Tools: map[string]model.RunnerTool{"git": {Found: true}}}})
			return model.RunnerJobSpec{Kind: model.RunnerJobProbeCodexModels}
		}, "second"},
		{"first runner with another protocol", func(e *runnerEnv, first, _ string) model.RunnerJobSpec {
			e.beatWith(first, model.RunnerHeartbeat{Protocol: model.RunnerProtocol + 1})
			return model.RunnerJobSpec{}
		}, "second"},
		{"a job that needs a path", func(*runnerEnv, string, string) model.RunnerJobSpec {
			return model.RunnerJobSpec{Kind: testKindPath}
		}, "first"},
		{"pinned to the second", func(_ *runnerEnv, _, second string) model.RunnerJobSpec {
			return model.RunnerJobSpec{PinnedRunnerID: second}
		}, "second"},
		{"pinned to a runner that is offline", func(e *runnerEnv, _, second string) model.RunnerJobSpec {
			e.t = e.t.Add(lease)
			e.beat(e.online("third"))
			return model.RunnerJobSpec{PinnedRunnerID: model.LocalRunnerID}
		}, ""},
		{"pinned to a runner without the tool", func(e *runnerEnv, _, second string) model.RunnerJobSpec {
			e.beatWith(second, model.RunnerHeartbeat{Capabilities: model.RunnerCapabilities{Tools: map[string]model.RunnerTool{"git": {Found: true}}}})
			return model.RunnerJobSpec{Kind: model.RunnerJobProbeCodexModels, PinnedRunnerID: second}
		}, ""},
		{"project without a list belongs to local", func(e *runnerEnv, _, _ string) model.RunnerJobSpec {
			e.list()
			return model.RunnerJobSpec{}
		}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newRunnerEnv(t)
			ids := map[string]string{"first": e.online("first"), "second": e.online("second")}
			e.list("first=/a", "second=/b")
			e.dropJobs()
			spec := model.RunnerJobSpec{}
			if tc.prepare != nil {
				spec = tc.prepare(e, ids["first"], ids["second"])
			}
			spec.Key, spec.ProjectID = "job", e.projectID()
			e.enqueue(spec)
			got := ""
			// The later runner asks first, so only the rules keep it from the job.
			for _, name := range []string{"second", "first"} {
				if r, err := e.s.activeRunnerForTest(ids[name]); err != nil || r.RevokedAt != nil {
					continue
				}
				if j := e.claim(ids[name]); j != nil {
					if got != "" {
						t.Fatalf("both runners got the job")
					}
					got = name
					if want := map[string]string{"first": "/a", "second": "/b"}[name]; j.RepoPath != want {
						t.Fatalf("path = %q, want %q", j.RepoPath, want)
					}
				}
			}
			if got != tc.want {
				t.Fatalf("job went to %q, want %q", got, tc.want)
			}
		})
	}
}

func (s *Store) activeRunnerForTest(id string) (*runnerRow, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	return s.activeRunnerTx(tx, id)
}

func TestRunnerWithoutPathDoesNotBlock(t *testing.T) {
	withTestKinds(t)
	e := newRunnerEnv(t)
	if _, err := e.s.UpdateProject(e.ctx, "test", "RUN", model.UpdateProjectInput{RepoPath: strPtr("")}); err != nil {
		t.Fatal(err)
	}
	e.beat(model.LocalRunnerID)
	id := e.online("studio")
	e.list("local", "studio=/r")
	e.dropJobs()
	e.enqueue(model.RunnerJobSpec{Key: "k", Kind: testKindPath, ProjectID: e.projectID()})
	if e.claim(model.LocalRunnerID) != nil {
		t.Fatal("local has no path and got the job")
	}
	e.mustClaim(id)
}

func TestClaimOrderAndCap(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.online("studio")
	var want []string
	for _, k := range []string{"a", "b", "c"} {
		want = append(want, e.enqueue(model.RunnerJobSpec{Key: k, PinnedRunnerID: id}).ID)
		e.t = e.t.Add(time.Second)
	}
	if got := e.claimN(id, model.RunnerClassAI, 5).Jobs; len(got) != 0 {
		t.Fatalf("a claim for ai got ops jobs: %+v", got)
	}
	if got := e.claimN(id, model.RunnerClassOps, 0).Jobs; len(got) != 0 {
		t.Fatalf("a claim without slots got %d jobs", len(got))
	}
	first := e.claimN(id, model.RunnerClassOps, 2).Jobs
	if len(first) != 2 || first[0].ID != want[0] || first[1].ID != want[1] {
		t.Fatalf("claimed %+v, want the two oldest of %v", first, want)
	}
	// A job that comes back keeps its place in the queue.
	e.must(e.report(id, &first[0], model.RunnerOutcomeHandedBack))
	if j := e.mustClaim(id); j.ID != want[0] || j.ClaimToken == first[0].ClaimToken {
		t.Fatalf("claimed %+v, want %s with a new token", j, want[0])
	}
}

func TestEnqueueExistingKey(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.online("studio")
	spec := model.RunnerJobSpec{Key: "k", Kind: model.RunnerJobProbeVersions, PinnedRunnerID: id}
	a, created, err := e.s.EnqueueRunnerJob(e.ctx, spec)
	e.must(err)
	if !created || a.PinnedRunner != "studio" {
		t.Fatalf("job = %+v, created %v", a, created)
	}
	e.must(e.report(id, e.mustClaim(id), model.RunnerOutcomeSuccess))
	b, created, err := e.s.EnqueueRunnerJob(e.ctx, spec)
	e.must(err)
	if created || b.ID != a.ID || b.State != model.RunnerJobSucceeded {
		t.Fatalf("second enqueue = %+v, created %v", b, created)
	}
	_, _, err = e.s.EnqueueRunnerJob(e.ctx, model.RunnerJobSpec{Key: "x", Kind: "shell"})
	e.wantErr(err, ErrInvalid, "known kind")
}

func TestLeaseExpiryRepeatable(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.online("studio")
	job := e.enqueue(model.RunnerJobSpec{Key: "k", PinnedRunnerID: id})
	for i := 1; i <= 3; i++ {
		c := e.mustClaim(id)
		held := model.RunnerHeldJob{ID: c.ID, ClaimToken: c.ClaimToken}
		e.t = e.t.Add(50 * time.Second)
		if r := e.beat(id, held); len(r.Lost) != 0 {
			t.Fatalf("lost = %v", r.Lost)
		}
		e.t = e.t.Add(59 * time.Second)
		e.sweep()
		e.wantState(job.ID, model.RunnerJobRunning, "")
		e.t = e.t.Add(time.Second)
		e.sweep()
		if i < 3 {
			e.wantState(job.ID, model.RunnerJobWaiting, "")
		}
		if err := e.report(id, c, model.RunnerOutcomeSuccess); !errors.Is(err, ErrConflict) {
			t.Fatalf("a stale token was accepted: %v", err)
		}
		if r := e.beat(id, held); len(r.Lost) != 1 {
			t.Fatalf("heartbeat for a lost job: %+v", r)
		}
	}
	e.wantState(job.ID, model.RunnerJobFailed, "The runner was lost three times")
}

func TestLeaseExpiryOneShot(t *testing.T) {
	withTestKinds(t)
	const lost = "The runner was lost while this ran. It may have finished"
	for _, tc := range []struct{ outcome, state, err string }{
		{model.RunnerOutcomeSuccess, model.RunnerJobSucceeded, ""},
		{model.RunnerOutcomeFailure, model.RunnerJobFailed, "it broke"},
		{model.RunnerOutcomeHandedBack, model.RunnerJobFailed, "The runner stopped before this ran"},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			e := newRunnerEnv(t)
			id := e.online("studio")
			job := e.enqueue(model.RunnerJobSpec{Key: "k", Kind: testKindOneShot, PinnedRunnerID: id})
			c := e.mustClaim(id)
			e.t = e.t.Add(time.Minute)
			e.sweep()
			if !e.wantState(job.ID, model.RunnerJobFailed, lost).Lost {
				t.Fatal("the job is not marked as lost")
			}
			if e.claim(id) != nil {
				t.Fatal("a one-shot job was started again")
			}
			if err := e.s.ReportRunnerJob(e.ctx, id, c.ID, model.RunnerJobReport{ClaimToken: "other", Outcome: model.RunnerOutcomeSuccess}); !errors.Is(err, ErrConflict) {
				t.Fatalf("a wrong token was accepted: %v", err)
			}
			e.must(e.report(id, c, tc.outcome))
			if e.wantState(job.ID, tc.state, tc.err).Lost {
				t.Fatal("the job is still marked as lost")
			}
			if err := e.report(id, c, model.RunnerOutcomeSuccess); !errors.Is(err, ErrConflict) {
				t.Fatalf("a second late result was accepted: %v", err)
			}
		})
	}
}

func TestResultAfterLeaseBeforeSweep(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.online("studio")
	job := e.enqueue(model.RunnerJobSpec{Key: "k", PinnedRunnerID: id})
	c := e.mustClaim(id)
	e.t = e.t.Add(2 * time.Minute)
	e.must(e.report(id, c, model.RunnerOutcomeSuccess))
	if err := e.report(id, c, model.RunnerOutcomeSuccess); !errors.Is(err, ErrConflict) {
		t.Fatalf("the same result was accepted twice: %v", err)
	}
	if j := e.wantState(job.ID, model.RunnerJobSucceeded, ""); string(j.Result) != `{"ok":true}` {
		t.Fatalf("result = %s", j.Result)
	}
	other := e.online("other")
	if err := e.report(other, c, model.RunnerOutcomeSuccess); !errors.Is(err, ErrConflict) {
		t.Fatalf("another runner reported: %v", err)
	}
}

func TestCancelRunnerJob(t *testing.T) {
	withTestKinds(t)
	e := newRunnerEnv(t)
	id := e.online("studio")
	cancel := func(j *model.RunnerJob) (*model.RunnerJob, error) { return e.s.CancelRunnerJob(e.ctx, j.ID) }

	waiting := e.enqueue(model.RunnerJobSpec{Key: "waiting", Kind: testKindOneShot, PinnedRunnerID: id})
	got, err := cancel(waiting)
	e.must(err)
	if got.State != model.RunnerJobCanceled {
		t.Fatalf("a waiting job is %s after cancel", got.State)
	}
	_, err = cancel(waiting)
	e.must(err)

	running := e.enqueue(model.RunnerJobSpec{Key: "running", PinnedRunnerID: id})
	c := e.mustClaim(id)
	e.wantErr(e.s.ReportRunnerJob(e.ctx, id, c.ID, model.RunnerJobReport{ClaimToken: c.ClaimToken, Outcome: model.RunnerOutcomeCanceled}), ErrInvalid, "not canceled")
	got, err = cancel(running)
	e.must(err)
	if got.State != model.RunnerJobRunning || !got.CancelRequested {
		t.Fatalf("job = %+v", got)
	}
	if r := e.claimN(id, model.RunnerClassAI, 0); len(r.Canceled) != 1 || r.Canceled[0] != running.ID {
		t.Fatalf("claim reply = %+v", r)
	}
	if r := e.claimN(id, model.RunnerClassOps, 1, running.ID); len(r.Canceled) != 0 {
		t.Fatalf("a known cancellation is told again: %+v", r)
	}
	if r := e.beat(id, model.RunnerHeldJob{ID: c.ID, ClaimToken: c.ClaimToken}); len(r.Canceled) != 1 || len(r.Lost) != 0 {
		t.Fatalf("heartbeat reply = %+v", r)
	}
	// The job finished before the runner heard of it: the result is dropped.
	e.must(e.report(id, c, model.RunnerOutcomeSuccess))
	if j := e.wantState(running.ID, model.RunnerJobCanceled, ""); j.Result != nil {
		t.Fatalf("result = %s", j.Result)
	}

	gone := e.enqueue(model.RunnerJobSpec{Key: "gone", PinnedRunnerID: id})
	e.mustClaim(id)
	_, err = cancel(gone)
	e.must(err)
	e.t = e.t.Add(time.Minute)
	e.sweep()
	e.wantState(gone.ID, model.RunnerJobCanceled, "")
	e.beat(id)

	oneShot := e.enqueue(model.RunnerJobSpec{Key: "one-shot", Kind: testKindOneShot, PinnedRunnerID: id})
	c = e.mustClaim(id)
	_, err = cancel(oneShot)
	e.wantErr(err, ErrConflict, "not interrupted")
	e.must(e.report(id, c, model.RunnerOutcomeSuccess))
	_, err = cancel(oneShot)
	e.wantErr(err, ErrConflict, "already ended")
}

func TestNewInstanceLosesJobs(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.online("studio")
	job := e.enqueue(model.RunnerJobSpec{Key: "k", PinnedRunnerID: id})
	c := e.mustClaim(id)
	e.beatWith(id, model.RunnerHeartbeat{InstanceID: "next", Starting: true})
	e.wantState(job.ID, model.RunnerJobWaiting, "")
	if err := e.report(id, c, model.RunnerOutcomeSuccess); !errors.Is(err, ErrConflict) {
		t.Fatalf("report of the earlier process: %v", err)
	}
	if _, err := e.s.HeartbeatRunner(e.ctx, id, model.RunnerHeartbeat{InstanceID: "i-" + id}); !errors.Is(err, ErrRunnerReplaced) {
		t.Fatalf("heartbeat of the earlier process: %v", err)
	}
	if _, err := e.s.ClaimRunnerJobs(e.ctx, id, model.RunnerClaimRequest{InstanceID: "i-" + id, Class: model.RunnerClassOps, Slots: 1}); !errors.Is(err, ErrRunnerReplaced) {
		t.Fatalf("claim of the earlier process: %v", err)
	}
}

func TestStartupGrace(t *testing.T) {
	e := newRunnerEnv(t)
	good, dead := e.online("good"), e.online("dead")
	e.must(e.s.RecoverRunnerJobs(e.ctx)) // a first start knows no stop time
	kept := e.enqueue(model.RunnerJobSpec{Key: "kept", PinnedRunnerID: good})
	gone := e.enqueue(model.RunnerJobSpec{Key: "gone", PinnedRunnerID: dead})
	e.mustClaim(dead)
	e.t = e.t.Add(50 * time.Second)
	e.beat(good)
	e.mustClaim(good)
	e.t = e.t.Add(20 * time.Second)
	e.beat(model.LocalRunnerID) // the server was last seen here

	e.t = e.t.Add(time.Hour)
	e.must(e.s.RecoverRunnerJobs(e.ctx))
	e.sweep()
	e.wantState(kept.ID, model.RunnerJobRunning, "")
	e.wantState(gone.ID, model.RunnerJobWaiting, "")
	all, err := e.s.ListRunners(e.ctx)
	e.must(err)
	if all[1].Name != "dead" || all[1].Online || !all[2].Online {
		t.Fatalf("runners = %+v", all)
	}
	e.t = e.t.Add(time.Minute)
	e.sweep()
	e.wantState(kept.ID, model.RunnerJobWaiting, "")
}

func TestWaitRunnerJobsWakes(t *testing.T) {
	e := newRunnerEnv(t)
	first, second := e.online("first"), e.online("second")
	e.list("first=/a", "second=/b")
	e.dropJobs()
	e.sweep()
	wait := func(id string, do func()) *model.RunnerClaimReply {
		t.Helper()
		got := make(chan *model.RunnerClaimReply, 1)
		ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
		defer cancel()
		wake := e.s.runnerWake()
		go func() {
			out, _ := e.s.WaitRunnerJobs(ctx, id, model.RunnerClaimRequest{InstanceID: "i-" + id, Class: model.RunnerClassOps, Slots: 1}, 5*time.Second)
			got <- out
		}()
		do()
		<-wake
		return <-got
	}
	if r := wait(first, func() { e.enqueue(model.RunnerJobSpec{Key: "a", ProjectID: e.projectID()}) }); r == nil || len(r.Jobs) != 1 {
		t.Fatalf("enqueue did not answer the claim: %+v", r)
	}
	e.t = e.t.Add(30 * time.Second)
	e.beat(second)
	e.enqueue(model.RunnerJobSpec{Key: "b", ProjectID: e.projectID()})
	e.t = e.t.Add(30 * time.Second)
	if r := wait(second, e.sweep); r == nil || len(r.Jobs) != 1 {
		t.Fatalf("a runner that went offline did not answer the claim: %+v", r)
	}
	ctx, cancel := context.WithCancel(e.ctx)
	cancel()
	if _, err := e.s.WaitRunnerJobs(ctx, second, model.RunnerClaimRequest{InstanceID: "i-" + second, Class: model.RunnerClassOps, Slots: 1}, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("claim of a closed request: %v", err)
	}
}

func TestRunnerProbes(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.online("studio")
	start := func(in model.RunnerProbeInput) *model.RunnerJob {
		t.Helper()
		j, err := e.s.StartRunnerProbe(e.ctx, "studio", in)
		e.must(err)
		return j
	}
	a := start(model.RunnerProbeInput{Kind: model.RunnerJobProbeVersions})
	if b := start(model.RunnerProbeInput{Kind: model.RunnerJobProbeVersions}); b.ID != a.ID {
		t.Fatal("a second probe was queued beside the first")
	}
	c := start(model.RunnerProbeInput{Kind: model.RunnerJobProbeUsage})
	if d := start(model.RunnerProbeInput{Kind: model.RunnerJobProbeUsage, Backend: "codex"}); d.ID == c.ID {
		t.Fatal("usage of the two backends is one job")
	}
	_, err := e.s.StartRunnerProbe(e.ctx, "studio", model.RunnerProbeInput{Kind: model.RunnerJobRepoCheck})
	e.wantErr(err, ErrInvalid, "unknown probe")
	_, err = e.s.StartRunnerProbe(e.ctx, "studio", model.RunnerProbeInput{Kind: model.RunnerJobProbeUsage, Backend: "gemini"})
	e.wantErr(err, ErrInvalid, "unknown backend")

	j := e.mustClaim(id)
	e.must(e.s.ReportRunnerJob(e.ctx, id, j.ID, model.RunnerJobReport{ClaimToken: j.ClaimToken, Outcome: model.RunnerOutcomeSuccess,
		Result: json.RawMessage(`{"tools":{"git":{"found":true,"version":"2.50"}}}`)}))
	all, err := e.s.ListRunners(e.ctx)
	e.must(err)
	if got := all[1].Capabilities; len(got.Tools) != 1 || got.Tools["git"].Version != "2.50" {
		t.Fatalf("capabilities = %+v", got)
	}
	if e.claim(id) != nil {
		t.Fatal("a runner without claude got a usage probe")
	}
	jobs, err := e.s.ListRunnerJobs(e.ctx, model.RunnerJobSucceeded, "studio")
	e.must(err)
	if len(jobs) != 1 || jobs[0].ID != a.ID || jobs[0].Runner != "studio" {
		t.Fatalf("jobs = %+v", jobs)
	}
	_, err = e.s.ListRunnerJobs(e.ctx, "odd", "")
	e.wantErr(err, ErrInvalid, "unknown job state")
}

func TestCancelWaitingRunnerJobs(t *testing.T) {
	withTestKinds(t)
	e := newRunnerEnv(t)
	id := e.online("studio")
	taken := e.enqueue(model.RunnerJobSpec{Key: "start/1/a", Kind: testKindPath, PinnedRunnerID: id})
	c := e.mustClaim(id)
	waiting := e.enqueue(model.RunnerJobSpec{Key: "start/1/b", Kind: testKindPath, PinnedRunnerID: id})
	other := e.enqueue(model.RunnerJobSpec{Key: "start/10/a", PinnedRunnerID: id})
	e.must(e.s.CancelWaitingRunnerJobs(e.ctx, "start/1/"))
	e.wantErr(e.s.CancelWaitingRunnerJobs(e.ctx, ""), ErrInvalid, "prefix")
	e.wantState(waiting.ID, model.RunnerJobCanceled, "")
	e.wantState(other.ID, model.RunnerJobWaiting, "")
	// What a runner has taken ends as it would have.
	e.must(e.report(id, c, model.RunnerOutcomeSuccess))
	e.wantState(taken.ID, model.RunnerJobSucceeded, "")
}

func TestReleaseAndPurge(t *testing.T) {
	withTestKinds(t)
	e := newRunnerEnv(t)
	id := e.online("studio")
	done := e.enqueue(model.RunnerJobSpec{Key: "refine/1/a", Kind: testKindPath, PinnedRunnerID: id, Payload: "secret"})
	c := e.mustClaim(id)
	e.must(e.report(id, c, model.RunnerOutcomeSuccess))
	running := e.enqueue(model.RunnerJobSpec{Key: "refine/1/b", Kind: testKindPath, PinnedRunnerID: id})
	c = e.mustClaim(id)
	other := e.enqueue(model.RunnerJobSpec{Key: "refine/10/a", PinnedRunnerID: id})
	e.must(e.s.ReleaseRunnerJobs(e.ctx, "refine/1/"))
	e.wantErr(e.s.ReleaseRunnerJobs(e.ctx, ""), ErrInvalid, "prefix")
	if j := e.wantState(done.ID, model.RunnerJobSucceeded, ""); j.Result != nil {
		t.Fatalf("result = %s", j.Result)
	}
	e.wantState(other.ID, model.RunnerJobWaiting, "")
	e.must(e.report(id, c, model.RunnerOutcomeSuccess))
	e.wantState(running.ID, model.RunnerJobCanceled, "")
	var payload string
	e.must(e.s.db.QueryRow(`SELECT payload FROM runner_jobs WHERE id = ?`, done.ID).Scan(&payload))
	if payload != "" {
		t.Fatalf("payload = %q", payload)
	}
	e.t = e.t.Add(7*24*time.Hour - time.Second)
	e.sweep()
	e.wantState(done.ID, model.RunnerJobSucceeded, "")
	e.t = e.t.Add(time.Second)
	e.sweep()
	if _, err := e.s.GetRunnerJob(e.ctx, done.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the row is still there: %v", err)
	}
	e.wantState(other.ID, model.RunnerJobWaiting, "")
}

func TestRunnerJobLogName(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.online("studio")
	job := e.enqueue(model.RunnerJobSpec{Key: "k", PinnedRunnerID: id})
	c := e.mustClaim(id)
	name, err := e.s.RunnerJobLogName(e.ctx, id, job.ID, c.ClaimToken)
	e.must(err)
	if name != "job-"+job.ID+"-1" {
		t.Fatalf("name = %s", name)
	}
	e.must(e.report(id, c, model.RunnerOutcomeHandedBack))
	c = e.mustClaim(id)
	if name, err = e.s.RunnerJobLogName(e.ctx, id, job.ID, c.ClaimToken); err != nil || name != "job-"+job.ID+"-2" {
		t.Fatalf("name = %s, %v", name, err)
	}
	if _, err := e.s.RunnerJobLogName(e.ctx, id, job.ID, "old"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale token: %v", err)
	}
}

// TestOldRunnerGetsNoNewWork: a runner that has not been updated yet goes
// on with what it knows.
func TestOldRunnerGetsNoNewWork(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.add("studio")
	e.beatWith(id, model.RunnerHeartbeat{Protocol: model.RunnerProtocol - 1})
	e.enqueue(model.RunnerJobSpec{Key: "new", Kind: model.RunnerJobGitReadMergeFiles, PinnedRunnerID: id})
	old := e.enqueue(model.RunnerJobSpec{Key: "old", PinnedRunnerID: id})
	if c := e.mustClaim(id); c.ID != old.ID {
		t.Fatalf("it got %s", c.Kind)
	}
	if c := e.claim(id); c != nil {
		t.Fatalf("it got %s", c.Kind)
	}
}
