package store

import (
	"fmt"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

// newReleaseStore has project AAA with both auto start settings on, project
// BBB with neither, and auto start enabled on the server.
func newReleaseStore(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	mustRepoProject(t, s, "BBB")
	setUnblocked(t, s, true)
	setAutoStartEnabled(t, s, true)
	return s
}

func setUnblocked(t *testing.T, s *Store, on bool) {
	t.Helper()
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{
		AgentAutoStart: ptr(true), AgentAutoStartUnblocked: ptr(on)}); err != nil {
		t.Fatal(err)
	}
}

func setAutoStartEnabled(t *testing.T, s *Store, on bool) {
	t.Helper()
	cfg, err := s.AutoStartSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Enabled = on
	if err := s.SetAutoStartSettings(t.Context(), "tester", cfg); err != nil {
		t.Fatal(err)
	}
}

func todo(t *testing.T, s *Store, prefix string) {
	t.Helper()
	mustTask(t, s, prefix, model.CreateTaskInput{Title: "x", Status: ptr("Todo")})
}

func blocks(t *testing.T, s *Store, pre, dep string) {
	t.Helper()
	if err := s.LinkTasks(t.Context(), "me", mustDisplayID(t, pre), mustDisplayID(t, dep), "blocks"); err != nil {
		t.Fatal(err)
	}
}

func moveStatus(t *testing.T, s *Store, id, status string) {
	t.Helper()
	if _, err := s.UpdateTask(t.Context(), "me", mustDisplayID(t, id), model.UpdateTaskInput{Status: ptr(status)}); err != nil {
		t.Fatal(err)
	}
}

// wantReleased compares the released candidates, written as task<prerequisite.
func wantReleased(t *testing.T, s *Store, want ...string) {
	t.Helper()
	cands, err := s.ReleasedAutoStartCandidates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, c := range cands {
		got = append(got, c.DisplayID.String()+"<"+c.ReleasedBy)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("released = %v, want %v", got, want)
	}
}

func TestReleaseOnFinishedPrerequisite(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"Done", "Canceled"} {
		for _, pre := range []string{"AAA", "BBB"} {
			t.Run(status+" "+pre, func(t *testing.T) {
				t.Parallel()
				s := newReleaseStore(t)
				todo(t, s, "AAA") // AAA-1, the dependent
				todo(t, s, pre)
				id := pre + "-1"
				if pre == "AAA" {
					id = "AAA-2"
				}
				todo(t, s, "AAA") // unrelated, waits for the window
				blocks(t, s, id, "AAA-1")
				wantReleased(t, s)
				moveStatus(t, s, id, status)
				wantReleased(t, s, "AAA-1<"+id)
				// Reopening the prerequisite takes it back.
				moveStatus(t, s, id, "Todo")
				wantReleased(t, s)
			})
		}
	}
}

func TestReleaseWaitsForTheLastPrerequisite(t *testing.T) {
	t.Parallel()
	s := newReleaseStore(t)
	for range 4 {
		todo(t, s, "AAA")
	}
	for _, pre := range []string{"AAA-2", "AAA-3", "AAA-4"} {
		blocks(t, s, pre, "AAA-1")
	}
	moveStatus(t, s, "AAA-2", "Done")
	wantReleased(t, s)
	moveStatus(t, s, "AAA-3", "Done")
	wantReleased(t, s)
	moveStatus(t, s, "AAA-4", "Done")
	wantReleased(t, s, "AAA-1<AAA-4")
}

func TestReleaseSeveralDependentsInPriorityOrder(t *testing.T) {
	t.Parallel()
	s := newReleaseStore(t)
	todo(t, s, "AAA")
	todo(t, s, "AAA")
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "x", Status: ptr("Todo"), Priority: ptr("P0")})
	blocks(t, s, "AAA-1", "AAA-2")
	blocks(t, s, "AAA-1", "AAA-3")
	moveStatus(t, s, "AAA-1", "Done")
	wantReleased(t, s, "AAA-3<AAA-1", "AAA-2<AAA-1")
}

func TestNoReleaseUnlessCandidate(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*testing.T, *Store){
		"project setting off": func(t *testing.T, s *Store) { setUnblocked(t, s, false) },
		"server switch off":   func(t *testing.T, s *Store) { setAutoStartEnabled(t, s, false) },
		"agent_auto_start off": func(t *testing.T, s *Store) {
			if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AgentAutoStart: ptr(false)}); err != nil {
				t.Fatal(err)
			}
		},
		"dependent in Backlog": func(t *testing.T, s *Store) { moveStatus(t, s, "AAA-2", "Backlog") },
		"live session":         func(t *testing.T, s *Store) { newSession(t, s, "AAA-2") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newReleaseStore(t)
			todo(t, s, "AAA")
			todo(t, s, "AAA")
			blocks(t, s, "AAA-1", "AAA-2")
			set(t, s)
			moveStatus(t, s, "AAA-1", "Done")
			if n := countRows(t, s, `SELECT COUNT(*) FROM auto_start_releases`); n != 0 {
				t.Errorf("releases = %d, want 0", n)
			}
			wantReleased(t, s)
		})
	}
}

func TestReleaseEnds(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, *Store){
		"dropped": func(t *testing.T, s *Store) {
			if err := s.DropAutoStartRelease(t.Context(), mustDisplayID(t, "AAA-2")); err != nil {
				t.Fatal(err)
			}
		},
		"project setting turned off and on": func(t *testing.T, s *Store) { setUnblocked(t, s, false); setUnblocked(t, s, true) },
		"server switched off and on":        func(t *testing.T, s *Store) { setAutoStartEnabled(t, s, false); setAutoStartEnabled(t, s, true) },
		"moved out of Todo and back":        func(t *testing.T, s *Store) { moveStatus(t, s, "AAA-2", "Backlog"); moveStatus(t, s, "AAA-2", "Todo") },
		"unlinked": func(t *testing.T, s *Store) {
			if err := s.UnlinkTasks(t.Context(), "me", mustDisplayID(t, "AAA-1"), mustDisplayID(t, "AAA-2"), "blocks"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newReleaseStore(t)
			todo(t, s, "AAA")
			todo(t, s, "AAA")
			blocks(t, s, "AAA-1", "AAA-2")
			moveStatus(t, s, "AAA-1", "Done")
			wantReleased(t, s, "AAA-2<AAA-1")
			end(t, s)
			wantReleased(t, s)
		})
	}
	s := newReleaseStore(t)
	if err := s.DropAutoStartRelease(t.Context(), mustDisplayID(t, "AAA-99")); err != nil {
		t.Errorf("drop of a missing task: %v", err)
	}
}

// A session that is given back to try the next backend is the same start.
func TestReleaseSurvivesDiscardAutoStart(t *testing.T) {
	t.Parallel()
	s := newReleaseStore(t)
	todo(t, s, "AAA")
	todo(t, s, "AAA")
	blocks(t, s, "AAA-1", "AAA-2")
	moveStatus(t, s, "AAA-1", "Done")
	a := startAutoSession(t, s, "AAA-2")
	wantReleased(t, s)
	if err := s.DiscardAutoStart(t.Context(), "milepost-auto-start", a.ID); err != nil {
		t.Fatal(err)
	}
	wantReleased(t, s, "AAA-2<AAA-1")
}

func TestReleaseOnAgentFinish(t *testing.T) {
	t.Parallel()
	s := newReleaseStore(t)
	todo(t, s, "AAA")
	todo(t, s, "AAA")
	blocks(t, s, "AAA-1", "AAA-2")
	newSession(t, s, "AAA-1")
	if _, err := s.RecordAgentFinish(t.Context(), "owner", mustDisplayID(t, "AAA-1"), "merged", ""); err != nil {
		t.Fatal(err)
	}
	wantReleased(t, s, "AAA-2<AAA-1")
	if n := countRows(t, s, `SELECT COUNT(*) FROM auto_start_releases`); n != 1 {
		t.Errorf("releases = %d, want 1", n)
	}
}

// A scoped OAuth client may close a task but not start an agent by doing so.
func TestNoReleaseByScopedClient(t *testing.T) {
	t.Parallel()
	s := newReleaseStore(t)
	todo(t, s, "AAA")
	todo(t, s, "AAA")
	blocks(t, s, "AAA-1", "AAA-2")
	p, err := s.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MCPTasks([]string{p.ID}, true, "mcp:client").Update(t.Context(), "AAA-1", nil, nil, ptr("Done")); err != nil {
		t.Fatal(err)
	}
	wantReleased(t, s)
}
