package agent_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func (e *finishEnv) job(t *testing.T, id string) *model.AgentJob {
	t.Helper()
	j, err := e.st.GetAgentJob(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestStartFinishReturnsBeforeMerge(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.block = make(chan struct{})

	job, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if job.State != model.AgentJobRunning || job.Kind != model.AgentJobFinish {
		t.Fatalf("job = %+v", job)
	}
	close(e.gh.block)
	waitFor(t, "job succeeded", func() bool { return e.job(t, job.ID).State == model.AgentJobSucceeded })
	if got := e.job(t, job.ID); !slices.Equal(got.Merged, []string{prURLOf(1)}) || got.Error != "" {
		t.Errorf("job = %+v", got)
	}
}

func TestStartFinishLocksTask(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.block = make(chan struct{})

	job, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.StartFinish(t.Context(), "tester", e.id, nil, "", ""); !errors.Is(err, store.ErrConflict) {
		t.Errorf("second StartFinish err = %v", err)
	}
	if _, err := startTask(t, e.startEnv, agent.StartInput{Prompt: "x"}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("Start err = %v", err)
	}
	close(e.gh.block)
	waitFor(t, "job done", func() bool { return e.job(t, job.ID).State != model.AgentJobRunning })
	// The lock is released after the row is completed, so allow a moment.
	waitFor(t, "unlocked", func() bool {
		// Every session is finished by now, so a free lock shows as "nothing to
		// finish" (ErrInvalid) instead of a job.
		_, err := e.m.StartFinish(t.Context(), "tester", e.id, nil, "", "")
		return errors.Is(err, store.ErrInvalid)
	})
}

func TestStartFinishRejectsBeforeJob(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))

	if _, err := e.m.StartFinish(t.Context(), "tester", e.id, nil, "Nope", ""); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("unknown status err = %v", err)
	}
	if _, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(9)}, "", ""); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("non-candidate err = %v", err)
	}
	jobs, err := e.st.ListAgentJobs(t.Context(), model.AgentJobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 0 {
		t.Errorf("jobs = %+v", jobs)
	}
	// The failed checks must not leave the task locked. The pull request is
	// closed now, as finishing without merging needs.
	e.gh.set(1, agent.PRStatus{Number: 1, State: "CLOSED", Reason: agent.ReasonClosed})
	job, err := e.m.StartFinish(t.Context(), "tester", e.id, nil, "", "")
	if err != nil {
		t.Fatalf("after rejection: %v", err)
	}
	waitFor(t, "job done", func() bool { return e.job(t, job.ID).State != model.AgentJobRunning })
}

func TestFinishJobMergeFailure(t *testing.T) {
	e := partialEnv(t)
	job, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1), prURLOf(2)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "job failed", func() bool { return e.job(t, job.ID).State == model.AgentJobFailed })
	got := e.job(t, job.ID)
	if !slices.Equal(got.Merged, []string{prURLOf(1)}) || !strings.Contains(got.Error, prURLOf(2)) {
		t.Errorf("job = %+v", got)
	}
	d, _ := e.st.GetTask(t.Context(), e.id)
	var partial bool
	for _, c := range d.Comments {
		if strings.Contains(c.Body, "then merging "+prURLOf(2)+" failed") {
			partial = true
		}
	}
	if !partial {
		t.Errorf("no partial-merge comment in %+v", d.Comments)
	}
}

// TestFinishJobRecordFailureKeepsMerged covers a failure after the merge, which
// cannot be undone: the job fails, yet still reports what was merged.
func TestFinishJobRecordFailureKeepsMerged(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.block = make(chan struct{})

	// The status passes the check before the job starts, then disappears while
	// the merge waits, so RecordAgentFinish fails after the merge.
	shipped, err := e.st.CreateStatus(t.Context(), "tester", e.id.Prefix, model.CreateStatusInput{Name: "Shipped", Category: model.CategoryDone})
	if err != nil {
		t.Fatal(err)
	}
	job, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1)}, "Shipped", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.DeleteStatus(t.Context(), "tester", shipped.ID, nil); err != nil {
		t.Fatal(err)
	}
	close(e.gh.block)

	waitFor(t, "job failed", func() bool { return e.job(t, job.ID).State == model.AgentJobFailed })
	got := e.job(t, job.ID)
	if !slices.Equal(got.Merged, []string{prURLOf(1)}) || !strings.Contains(got.Error, "unknown status") {
		t.Errorf("job = %+v", got)
	}
	d, _ := e.st.GetTask(t.Context(), e.id)
	last := d.Comments[len(d.Comments)-1].Body
	if !strings.HasPrefix(last, "Finish failed:") || !strings.Contains(last, prURLOf(1)) {
		t.Errorf("last comment = %q", last)
	}
}

func TestFinishJobFailureComment(t *testing.T) {
	e := partialEnv(t)
	job, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(2), prURLOf(1)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "job failed", func() bool { return e.job(t, job.ID).State == model.AgentJobFailed })
	d, _ := e.st.GetTask(t.Context(), e.id)
	last := d.Comments[len(d.Comments)-1].Body
	if !strings.HasPrefix(last, "Finish failed:") {
		t.Errorf("last comment = %q", last)
	}
}

func TestFinishJobSurvivesCanceledRequest(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.block = make(chan struct{})

	ctx, cancel := context.WithCancel(t.Context())
	job, err := e.m.StartFinish(ctx, "tester", e.id, []string{prURLOf(1)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	close(e.gh.block)
	waitFor(t, "job succeeded", func() bool { return e.job(t, job.ID).State == model.AgentJobSucceeded })
}

func TestFinishHookRunsAfterJobCompletes(t *testing.T) {
	e := newFinishEnv(t)
	got := make(chan model.AgentJob, 1)
	e.m.SetFinishHook(func(j model.AgentJob) { got <- j })
	job, err := e.m.StartFinish(t.Context(), "tester", e.id, nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if j := <-got; j.ID != job.ID || j.State != model.AgentJobSucceeded {
		t.Errorf("hook job = %+v", j)
	}
}

func TestFinishJobNotifies(t *testing.T) {
	var mu sync.Mutex
	var got []model.AgentAttention
	e := newFinishEnv(t)
	e.st.SetAgentNotifier(func(a model.AgentAttention) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, a)
	})
	for_job := func(id string) []model.AgentAttention {
		mu.Lock()
		defer mu.Unlock()
		var out []model.AgentAttention
		for _, a := range got {
			if a.SessionID == id {
				out = append(out, a)
			}
		}
		return out
	}

	// The finish hook runs after the notification point, so once it fires a
	// success has had its chance to notify. The owner started the finish
	// themselves, so a success sends no Web Push.
	done := make(chan model.AgentJob, 2)
	e.m.SetFinishHook(func(j model.AgentJob) { done <- j })
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	ok, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if j := <-done; j.ID != ok.ID || j.State != model.AgentJobSucceeded {
		t.Fatalf("hook job = %+v", j)
	}
	if n := len(for_job(ok.ID)); n != 0 {
		t.Errorf("a successful finish notified %d times, want 0", n)
	}

	// An unknown PR URL is rejected before a job exists, so make a merge fail.
	e.link(t, 2, "", e.a.ID)
	e.gh.set(2, open(2, true))
	e.gh.mergeErr[prURLOf(2)] = errors.New("merge refused")
	bad, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(2)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "failure notified", func() bool { return len(for_job(bad.ID)) == 1 })
	if a := for_job(bad.ID)[0]; a.Badge != "finish_failed" || !strings.Contains(a.Reason, "merge refused") {
		t.Errorf("failure event = %+v", a)
	}
	if n := len(for_job(ok.ID)); n != 0 {
		t.Errorf("first job notified %d times", n)
	}
}

func TestFinishJobFailsWhenTheMergePanics(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.mergePanic = prURLOf(1)

	job, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "job failed", func() bool { return e.job(t, job.ID).State == model.AgentJobFailed })
	if got := e.job(t, job.ID); !strings.Contains(got.Error, "merge exploded") {
		t.Errorf("job = %+v", got)
	}
	// The lock is released, so the task can be finished again.
	e.gh.mu.Lock()
	e.gh.mergePanic = ""
	e.gh.mu.Unlock()
	if _, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1)}, "", ""); err != nil {
		t.Errorf("StartFinish after a panic: %v", err)
	}
}

func TestFinishJobFailsWhenTheResultCannotBeRecorded(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	// The first completion (a success) fails; the fallback records a failure.
	_, err := e.st.DB().ExecContext(t.Context(), `CREATE TRIGGER refuse_success BEFORE UPDATE ON agent_jobs
		WHEN NEW.state = 'succeeded' BEGIN SELECT RAISE(ABORT, 'disk is full'); END`)
	if err != nil {
		t.Fatal(err)
	}

	job, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "job failed", func() bool { return e.job(t, job.ID).State == model.AgentJobFailed })
	got := e.job(t, job.ID)
	if !strings.Contains(got.Error, "could not record the result") || !slices.Equal(got.Merged, []string{prURLOf(1)}) {
		t.Errorf("job = %+v", got)
	}
}
