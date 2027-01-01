package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func (e *runnerEnv) update(name string) *model.RunnerUpdate {
	runners, err := e.s.ListRunners(e.ctx)
	e.must(err)
	for _, r := range runners {
		if r.Name == name {
			return r.Update
		}
	}
	return nil
}

func (e *runnerEnv) says(id, state, message string) *model.RunnerHeartbeatReply {
	return e.beatWith(id, model.RunnerHeartbeat{InstanceID: "i-" + id, Update: &model.RunnerUpdate{State: state, Commit: "abc", Message: message}})
}

func TestHeartbeatKeepsTheUpdateReport(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.add("mac")
	if out := e.beat(id); !out.AcceptsUpdate || out.Retry != 0 {
		t.Fatalf("reply = %+v", out)
	}
	if got := e.update("mac"); got != nil {
		t.Fatalf("a runner that said nothing has %+v", got)
	}
	e.says(id, model.RunnerUpdateFailed, strings.Repeat("x", 5000))
	got := e.update("mac")
	if got == nil || got.State != model.RunnerUpdateFailed || got.Commit != "abc" || len(got.Message) != maxUpdateMessage {
		t.Fatalf("update = %+v", got)
	}
	// It has to hear again that the server takes the field, and sends nothing
	// until then.
	e.beatWith(id, model.RunnerHeartbeat{InstanceID: "i-" + id})
	if got := e.update("mac"); got == nil || got.State != model.RunnerUpdateFailed {
		t.Fatalf("after a heartbeat without a report: %+v", got)
	}
	// A new process that says nothing has ended what the earlier one did. It can
	// be one that does not know updates.
	e.beatWith(id, model.RunnerHeartbeat{InstanceID: "next", Starting: true})
	if got := e.update("mac"); got != nil {
		t.Fatalf("after a restart: %+v", got)
	}
}

func TestUpdatingRunnerGetsNoJobs(t *testing.T) {
	for _, state := range []string{model.RunnerUpdateDraining, model.RunnerUpdateRestarting} {
		t.Run(state, func(t *testing.T) {
			e := newRunnerEnv(t)
			mac, studio := e.online("mac"), e.online("studio")
			e.list("mac=/a", "studio=/b")
			e.dropJobs()
			e.says(mac, model.RunnerUpdateDownloading, "")
			e.enqueue(model.RunnerJobSpec{Key: "one", ProjectID: e.projectID()})
			if got := e.claim(studio); got != nil {
				t.Fatalf("the download already gave a job away: %+v", got)
			}
			held := e.mustClaim(mac)

			wake := e.s.runnerWake()
			e.says(mac, state, "")
			select {
			case <-wake:
			default:
				t.Fatal("nobody who waits for a runner looks again")
			}
			e.enqueue(model.RunnerJobSpec{Key: "two", ProjectID: e.projectID()})
			if got := e.claim(mac); got != nil {
				t.Fatalf("the updating runner got %+v", got)
			}
			e.mustClaim(studio)
			// What it runs goes on, and can be canceled to end the wait.
			if _, err := e.s.CancelRunnerJob(e.ctx, held.ID); err != nil {
				t.Fatal(err)
			}
			if got := e.claimN(mac, model.RunnerClassOps, 0); len(got.Canceled) != 1 || got.Canceled[0] != held.ID {
				t.Fatalf("canceled = %v", got.Canceled)
			}
		})
	}
}

func TestWaitReasonOfAnUpdatingRunner(t *testing.T) {
	e := newRunnerEnv(t)
	mac := e.online("mac")
	e.list("mac=/a")
	e.dropJobs()
	e.says(mac, model.RunnerUpdateDraining, "")
	j := e.enqueue(model.RunnerJobSpec{Key: "one", Kind: model.RunnerJobGitFetch, ProjectID: e.projectID()})
	got, err := e.s.GetRunnerJob(e.ctx, j.ID)
	e.must(err)
	if got.Wait == nil || got.Wait.Reason != "Runner mac is updating" {
		t.Fatalf("wait = %+v", got.Wait)
	}
	e.says(mac, model.RunnerUpdateCurrent, "")
	e.mustClaim(mac)
}

func TestRetryRunnerUpdate(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.online("mac")
	_, err := e.s.RetryRunnerUpdate(e.ctx, "mac")
	e.wantErr(err, ErrConflict, "did not fail")
	_, err = e.s.RetryRunnerUpdate(e.ctx, "local")
	e.wantErr(err, ErrConflict, "did not fail")
	_, err = e.s.RetryRunnerUpdate(e.ctx, "nobody")
	e.wantErr(err, ErrNotFound, "")
	if out := e.says(id, model.RunnerUpdateFailed, "did not start"); out.Retry != 0 {
		t.Fatalf("retry = %d", out.Retry)
	}
	for want := 1; want <= 2; want++ {
		if _, err := e.s.RetryRunnerUpdate(e.ctx, "mac"); err != nil {
			t.Fatal(err)
		}
		if out := e.says(id, model.RunnerUpdateFailed, "did not start"); out.Retry != want {
			t.Fatalf("retry = %d, want %d", out.Retry, want)
		}
	}
}

func TestUpdatingRunnerEndsItsOpenClaim(t *testing.T) {
	e := newRunnerEnv(t)
	mac := e.online("mac")
	in := model.RunnerClaimRequest{InstanceID: "i-" + mac, Class: model.RunnerClassOps, Slots: 1}
	ended := make(chan error, 1)
	go func() {
		out, err := e.s.WaitRunnerJobs(e.ctx, mac, in, time.Minute)
		if err == nil && len(out.Jobs) != 0 {
			err = errors.New("got a job")
		}
		ended <- err
	}()
	// Each report wakes the claim, so it ends whenever it began to wait.
	for i := range 200 {
		state := model.RunnerUpdateDraining
		if i%2 == 1 {
			state = model.RunnerUpdateDownloading
		}
		e.says(mac, state, "")
		select {
		case err := <-ended:
			e.must(err)
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatal("the claim is still open")
}

// A claim sent just before the update can arrive just after it began.
func TestClaimOfAnUpdatingRunnerDoesNotStayOpen(t *testing.T) {
	e := newRunnerEnv(t)
	mac := e.online("mac")
	e.says(mac, model.RunnerUpdateDraining, "")
	in := model.RunnerClaimRequest{InstanceID: "i-" + mac, Class: model.RunnerClassOps, Slots: 1}
	began := time.Now()
	out, err := e.s.WaitRunnerJobs(e.ctx, mac, in, time.Minute)
	e.must(err)
	if took := time.Since(began); len(out.Jobs) != 0 || took < updatingClaimWait || took > 30*time.Second {
		t.Errorf("answered after %v with %d jobs", took, len(out.Jobs))
	}
}
