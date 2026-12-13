package store

import (
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// due is a cutoff later than every edit a test makes, so only the rules decide.
func due() time.Time { return time.Now().Add(time.Hour) }

func autoSortIDs(t *testing.T, s *Store, before time.Time, limit int) []string {
	t.Helper()
	ids, err := s.SortAutoStartCandidates(t.Context(), before, limit)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, id := range ids {
		out = append(out, id.String())
	}
	return out
}

func wantIDs(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("candidates = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidates = %v, want %v", got, want)
		}
	}
}

func editTitle(t *testing.T, s *Store, actor, id, title string) {
	t.Helper()
	if _, err := s.UpdateTask(t.Context(), actor, mustDisplayID(t, id), model.UpdateTaskInput{Title: &title}); err != nil {
		t.Fatal(err)
	}
}

func TestSortAutoStartCandidatesNeverSorted(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	wantIDs(t, autoSortIDs(t, s, due(), 5), "IN-1")
	// A task edited after the cutoff is still being typed.
	wantIDs(t, autoSortIDs(t, s, time.Now().Add(-time.Hour), 5))
	// Only the inbox is sorted.
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "elsewhere"})
	wantIDs(t, autoSortIDs(t, s, due(), 5), "IN-1")
}

func TestSortAutoStartCandidatesLimitAndOrder(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	mustTask(t, s, "IN", model.CreateTaskInput{Title: "second"})
	wantIDs(t, autoSortIDs(t, s, due(), 1), "IN-1")
	wantIDs(t, autoSortIDs(t, s, due(), 5), "IN-1", "IN-2")
}

func TestSortAutoStartCandidatesSkipsOtherStatusesAndSetting(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	todo := "Todo"
	if _, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "IN-1"), model.UpdateTaskInput{Status: &todo}); err != nil {
		t.Fatal(err)
	}
	wantIDs(t, autoSortIDs(t, s, due(), 5))
	backlog := "Backlog"
	if _, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "IN-1"), model.UpdateTaskInput{Status: &backlog}); err != nil {
		t.Fatal(err)
	}
	wantIDs(t, autoSortIDs(t, s, due(), 5), "IN-1")
	off := false
	if _, err := s.UpdateProject(t.Context(), "tester", "IN", model.UpdateProjectInput{InboxAutoSort: &off}); err != nil {
		t.Fatal(err)
	}
	wantIDs(t, autoSortIDs(t, s, due(), 5))
}

func TestSortAutoStartCandidatesAfterSort(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	x := mustStartSort(t, s, "IN-1")
	// A running sort is not started twice.
	wantIDs(t, autoSortIDs(t, s, due(), 5))
	// The sort's own rewrite is not an edit by the owner.
	mustFinishSort(t, s, x.ID, model.SortResult{Decision: model.SortStay, Reason: "unclear", Title: "Reply to the thread", Body: "Reply."})
	wantIDs(t, autoSortIDs(t, s, due(), 5))
	// The owner edits afterwards: the task is due again.
	time.Sleep(2 * time.Millisecond)
	editTitle(t, s, "owner", "IN-1", "Reply to the thread by Friday")
	wantIDs(t, autoSortIDs(t, s, due(), 5), "IN-1")
}

func TestSortAutoStartCandidatesSkipsFailedSort(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	x := mustStartSort(t, s, "IN-1")
	if err := s.FailInboxSort(t.Context(), x.ID, model.RefineErrorOther, "boom"); err != nil {
		t.Fatal(err)
	}
	wantIDs(t, autoSortIDs(t, s, due(), 5))
}

func TestSortAutoStartCandidatesSkipsMovedBack(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	time.Sleep(2 * time.Millisecond)
	// A task the owner pulled into the inbox is not sorted until it is edited.
	if _, err := s.MoveTaskToProject(t.Context(), "owner", mustDisplayID(t, "AAA-1"), model.MoveTaskToProjectInput{Project: "IN"}); err != nil {
		t.Fatal(err)
	}
	wantIDs(t, autoSortIDs(t, s, due(), 5), "IN-1")
	time.Sleep(2 * time.Millisecond)
	editTitle(t, s, "owner", "IN-2", "pulled back and reworded")
	wantIDs(t, autoSortIDs(t, s, due(), 5), "IN-1", "IN-2")
}

func TestSwitchInboxSortBackend(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	x := mustStartSort(t, s, "IN-1")
	if err := s.SwitchInboxSortBackend(t.Context(), x.ID, model.RefineBackendCodex); err != nil {
		t.Fatal(err)
	}
	got, err := s.LatestInboxSort(t.Context(), mustDisplayID(t, "IN-1"))
	if err != nil || got.Backend != model.RefineBackendCodex {
		t.Fatalf("sort = %+v, %v, want codex", got, err)
	}
	if err := s.SwitchInboxSortBackend(t.Context(), x.ID, "nope"); err == nil {
		t.Fatal("an unknown backend was accepted")
	}
}

func failAuth(t *testing.T, s *Store, id string) *model.InboxSort {
	t.Helper()
	x := mustStartSort(t, s, id)
	if err := s.FailInboxSort(t.Context(), x.ID, model.RefineErrorAuth, "signed out"); err != nil {
		t.Fatal(err)
	}
	return x
}

func TestSortSignInRetryCycle(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	x := failAuth(t, s, "IN-1")
	now := time.Now()
	if err := s.ScheduleSortSignInRetry(t.Context(), x.ID, now); err != nil {
		t.Fatal(err)
	}
	// Not due yet.
	got, err := s.TakeSortSignInRetries(t.Context(), now.Add(time.Minute), 5)
	if err != nil || len(got) != 0 {
		t.Fatalf("early take = %v, %v", got, err)
	}
	at := now.Add(SignInRetryInterval + time.Second)
	got, err = s.TakeSortSignInRetries(t.Context(), at, 5)
	if err != nil || len(got) != 1 || got[0].SortID != x.ID || got[0].Task.String() != "IN-1" || got[0].Backend != "claude" {
		t.Fatalf("take = %+v, %v", got, err)
	}
	if got, _ = s.TakeSortSignInRetries(t.Context(), at, 0); len(got) != 0 {
		t.Fatalf("a limit of 0 returned %v", got)
	}
	// The retry reopens the same row, on the base the task has now.
	editTitle(t, s, "owner", "IN-1", "reworded while waiting")
	re, err := s.StartSortSignInRetry(t.Context(), got0(t, s, at))
	if err != nil || re.ID != x.ID || re.State != model.ScanRunning || re.BaseTitle != "reworded while waiting" || re.ErrorKind != "" {
		t.Fatalf("reopened = %+v, %v", re, err)
	}
	// Failing again keeps the first failure time, so the wait stays bounded.
	if err := s.FailInboxSort(t.Context(), x.ID, model.RefineErrorAuth, "still signed out"); err != nil {
		t.Fatal(err)
	}
	if err := s.ScheduleSortSignInRetry(t.Context(), x.ID, at); err != nil {
		t.Fatal(err)
	}
	late := now.Add(store24h())
	if got, err = s.TakeSortSignInRetries(t.Context(), late, 5); err != nil || len(got) != 0 {
		t.Fatalf("take after the give-up time = %v, %v", got, err)
	}
	// The schedule is dropped for good.
	if got, _ = s.TakeSortSignInRetries(t.Context(), late.Add(time.Hour), 5); len(got) != 0 {
		t.Fatalf("a dropped schedule returned %v", got)
	}
}

func store24h() time.Duration { return SignInGiveUp + time.Minute }

func got0(t *testing.T, s *Store, at time.Time) SortRetry {
	t.Helper()
	got, err := s.TakeSortSignInRetries(t.Context(), at, 5)
	if err != nil || len(got) != 1 {
		t.Fatalf("take = %v, %v", got, err)
	}
	return got[0]
}

func TestSortSignInRetryEnds(t *testing.T) {
	t.Parallel()
	// Only the newest sort of a task waits: a manual sort ends the wait.
	s := sortSetup(t)
	x := failAuth(t, s, "IN-1")
	now := time.Now()
	if err := s.ScheduleSortSignInRetry(t.Context(), x.ID, now); err != nil {
		t.Fatal(err)
	}
	mustStartSort(t, s, "IN-1")
	if got, _ := s.TakeSortSignInRetries(t.Context(), now.Add(time.Hour), 5); len(got) != 0 {
		t.Fatalf("a superseded sort was retried: %v", got)
	}
	// A sort that failed otherwise is never scheduled.
	s2 := sortSetup(t)
	y := mustStartSort(t, s2, "IN-1")
	if err := s2.FailInboxSort(t.Context(), y.ID, model.RefineErrorOther, "boom"); err != nil {
		t.Fatal(err)
	}
	if err := s2.ScheduleSortSignInRetry(t.Context(), y.ID, now); err != nil {
		t.Fatal(err)
	}
	if got, _ := s2.TakeSortSignInRetries(t.Context(), now.Add(time.Hour), 5); len(got) != 0 {
		t.Fatalf("a non-auth failure was retried: %v", got)
	}
	// Turning automatic sorting off stops the retries.
	s3 := sortSetup(t)
	z := failAuth(t, s3, "IN-1")
	if err := s3.ScheduleSortSignInRetry(t.Context(), z.ID, now); err != nil {
		t.Fatal(err)
	}
	off := false
	if _, err := s3.UpdateProject(t.Context(), "tester", "IN", model.UpdateProjectInput{InboxAutoSort: &off}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s3.TakeSortSignInRetries(t.Context(), now.Add(time.Hour), 5); len(got) != 0 {
		t.Fatalf("a retry ran with automatic sorting off: %v", got)
	}
}

// openChat starts a chat about task id of the inbox, in state state.
func openChat(t *testing.T, s *Store, id string, state model.AgentState) *model.AgentSession {
	t.Helper()
	a, err := s.CreateAgentChat(t.Context(), "owner", mustDisplayID(t, id).Prefix, model.NewAgentChat{ConversationID: "c-" + id, Prompt: "work it out", Task: id})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &state}); err != nil {
		t.Fatal(err)
	}
	return a
}

// A conversation that edits the task must not have it sorted away under it
// (repoless chat design 3.5).
func TestSortAutoStartCandidatesSkipOpenChat(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	a := openChat(t, s, "IN-1", model.AgentIdle)
	wantIDs(t, autoSortIDs(t, s, due(), 5))
	for _, state := range []model.AgentState{model.AgentStarting, model.AgentRunning, model.AgentRequiresAction} {
		if err := s.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &state}); err != nil {
			t.Fatal(err)
		}
		wantIDs(t, autoSortIDs(t, s, due(), 5))
	}
	for _, state := range []model.AgentState{model.AgentStopped, model.AgentFailed} {
		if err := s.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &state}); err != nil {
			t.Fatal(err)
		}
		wantIDs(t, autoSortIDs(t, s, due(), 5), "IN-1")
	}
	idle := model.AgentIdle
	if err := s.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &idle}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAgentChatDone(t.Context(), a.ID, true); err != nil {
		t.Fatal(err)
	}
	wantIDs(t, autoSortIDs(t, s, due(), 5), "IN-1")
}

func TestSortSignInRetrySkipsOpenChat(t *testing.T) {
	t.Parallel()
	s := sortSetup(t)
	x := failAuth(t, s, "IN-1")
	now := time.Now()
	if err := s.ScheduleSortSignInRetry(t.Context(), x.ID, now); err != nil {
		t.Fatal(err)
	}
	a := openChat(t, s, "IN-1", model.AgentRunning)
	at := now.Add(SignInRetryInterval + time.Second)
	if got, err := s.TakeSortSignInRetries(t.Context(), at, 5); err != nil || len(got) != 0 {
		t.Fatalf("take with an open chat = %+v, %v", got, err)
	}
	stopped := model.AgentStopped
	if err := s.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &stopped}); err != nil {
		t.Fatal(err)
	}
	if got := got0(t, s, at); got.SortID != x.ID {
		t.Fatalf("take after the chat stopped = %+v", got)
	}
}
