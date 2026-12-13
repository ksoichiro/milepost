package refine

import (
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func notSignedIn() result {
	return result{err: &Error{Kind: model.RefineErrorAuth, Reason: "Claude Code is not signed in."}}
}

// signInSetup is an automatic refine project with one backlog task and a
// manager whose clock is fixed at the returned time.
func signInSetup(t *testing.T) (*Manager, *fakeRunner, *fakeRunner, *store.Store, model.DisplayID, time.Time) {
	t.Helper()
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{RefineAutoStart: new(true), RepoPath: new(t.TempDir())})
	id := newTask(t, s, "MGR")
	m, claude, codex := newBothManager(t, s, Config{})
	now := time.Now()
	m.now = func() time.Time { return now }
	return m, claude, codex, s, id, now
}

// retryOnce takes the one run due at now and starts its retry.
func retryOnce(t *testing.T, m *Manager, now time.Time) {
	t.Helper()
	due, err := m.st.TakeSignInRetries(t.Context(), now, 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %+v, %v; want one run", due, err)
	}
	if _, err := m.RetryAuto(t.Context(), due[0]); err != nil {
		t.Fatal(err)
	}
}

func refinementRows(t *testing.T, s *store.Store, id model.DisplayID) []model.Refinement {
	t.Helper()
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d.Refinements
}

func TestAutoRefineWaitsForTheSignInAndRetries(t *testing.T) {
	m, claude, _, s, id, now := signInSetup(t)
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- notSignedIn()
	waitState(t, s, id, model.RefinementFailed)

	rows := refinementRows(t, s, id)
	if len(rows) != 1 || rows[0].SignInRetryAt == nil || rows[0].SignInRetryAt.Sub(now.Add(store.SignInRetryInterval)).Abs() > time.Second {
		t.Fatalf("refinements = %+v; want one failed run retried after %v", rows, store.SignInRetryInterval)
	}
	if cm := lastComment(t, s, id); cm == nil || !strings.Contains(cm.Body, "not signed in") {
		t.Errorf("last comment = %+v, want the failure comment with its Retry button", cm)
	}

	retryOnce(t, m, now.Add(store.SignInRetryInterval+time.Minute))
	claude.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitFor(t, "the retry to succeed", func() bool {
		for _, r := range refinementRows(t, s, id) {
			if r.State == model.RefinementSucceeded {
				return true
			}
		}
		return false
	})
	for _, r := range refinementRows(t, s, id) {
		if r.SignInRetryAt != nil {
			t.Errorf("run %s still scheduled after the retry started", r.ID)
		}
	}
}

func TestAutoRefineRetryThatFailsAgainAddsNoComment(t *testing.T) {
	m, claude, _, s, id, now := signInSetup(t)
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- notSignedIn()
	waitState(t, s, id, model.RefinementFailed)
	comments := len(commentBodies(t, m, id))

	later := now.Add(store.SignInRetryInterval + time.Minute)
	m.now = func() time.Time { return later }
	retryOnce(t, m, later)
	claude.next(t).reply <- notSignedIn()
	waitFor(t, "the retry to be dropped", func() bool {
		rows := refinementRows(t, s, id)
		return len(rows) == 1 && rows[0].State == model.RefinementFailed && rows[0].SignInRetryAt != nil
	})

	if got := len(commentBodies(t, m, id)); got != comments {
		t.Errorf("comments %d -> %d, want none added by a retry that failed the same way", comments, got)
	}
	if at := refinementRows(t, s, id)[0].SignInRetryAt; at.Sub(later.Add(store.SignInRetryInterval)).Abs() > time.Second {
		t.Errorf("next retry at %v, want %v", at, later.Add(store.SignInRetryInterval))
	}
}

func TestAutoRefineStopsRetryingAfterTheGiveUpTime(t *testing.T) {
	m, claude, _, s, id, now := signInSetup(t)
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- notSignedIn()
	waitState(t, s, id, model.RefinementFailed)

	late := now.Add(store.SignInGiveUp - time.Minute)
	m.now = func() time.Time { return late }
	retryOnce(t, m, late)
	m.now = func() time.Time { return now.Add(store.SignInGiveUp + time.Minute) }
	claude.next(t).reply <- notSignedIn()
	waitFor(t, "the stop comment", func() bool {
		cm := lastComment(t, s, id)
		return cm != nil && cm.Body == store.RefineSignInStopComment
	})
	if rows := refinementRows(t, s, id); len(rows) != 1 || rows[0].SignInRetryAt != nil {
		t.Errorf("refinements = %+v, want one run with no schedule", rows)
	}
}

func TestAutoRefineSwitchesToTheFallbackWhenNotSignedIn(t *testing.T) {
	m, claude, codex, s, id, _ := signInSetup(t)
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- notSignedIn()
	codex.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitState(t, s, id, model.RefinementSucceeded)

	found := false
	for _, b := range commentBodies(t, m, id) {
		found = found || b == "Auto refine used Codex because Claude Code is not signed in."
		if strings.Contains(b, "Refine failed") {
			t.Errorf("comment %q: a switched run must not leave a failure comment", b)
		}
	}
	if !found {
		t.Errorf("comments = %q, want the switch noted", commentBodies(t, m, id))
	}
	if rows := refinementRows(t, s, id); len(rows) != 1 || rows[0].SignInRetryAt != nil {
		t.Errorf("refinements = %+v, want one run and no retry", rows)
	}
}

func TestAutoRefineWaitsWhenTheFallbackIsNotSignedInEither(t *testing.T) {
	m, claude, codex, s, id, _ := signInSetup(t)
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- notSignedIn()
	codex.next(t).reply <- notSignedIn()
	waitState(t, s, id, model.RefinementFailed)

	rows := refinementRows(t, s, id)
	if len(rows) != 1 || rows[0].Backend != model.RefineBackendCodex || rows[0].SignInRetryAt == nil {
		t.Fatalf("refinements = %+v; want the run waiting on the last backend tried", rows)
	}
}

func TestAutoRefineFallbackAtUsageLimitDoesNotWait(t *testing.T) {
	m, claude, codex, s, id, _ := signInSetup(t)
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- notSignedIn()
	codex.next(t).reply <- usageLimit("Codex")
	waitState(t, s, id, model.RefinementFailed)

	rows := refinementRows(t, s, id)
	if len(rows) != 1 || rows[0].SignInRetryAt != nil || rows[0].ErrorKind == nil || *rows[0].ErrorKind != model.RefineErrorUsageLimit {
		t.Fatalf("refinements = %+v; want a usage_limit failure with no retry", rows)
	}
}

func TestManualRefineDoesNotWaitForTheSignIn(t *testing.T) {
	m, claude, _, s, id, _ := signInSetup(t)
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- notSignedIn()
	waitState(t, s, id, model.RefinementFailed)
	if rows := refinementRows(t, s, id); len(rows) != 1 || rows[0].SignInRetryAt != nil {
		t.Fatalf("refinements = %+v; want a plain failure for a manual run", rows)
	}
}

func TestManualRetryCancelsTheWait(t *testing.T) {
	m, claude, _, s, id, now := signInSetup(t)
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- notSignedIn()
	waitState(t, s, id, model.RefinementFailed)

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	claude.next(t).reply <- notSignedIn()
	waitFor(t, "the owner's run to fail", func() bool {
		return len(refinementRows(t, s, id)) == 2 && refinementState(t, s, id) == model.RefinementFailed
	})
	due, err := s.TakeSignInRetries(t.Context(), now.Add(time.Hour), 10)
	if err != nil || len(due) != 0 {
		t.Fatalf("due = %+v, %v; want none once the owner took over", due, err)
	}
}
