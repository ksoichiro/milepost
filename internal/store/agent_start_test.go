package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

const agentStartComment = "Auto-started agent session `abc123`, new worktree of `/tmp/repo`."

func TestRecordAgentStartMovesBacklogTodoAndWaiting(t *testing.T) {
	t.Parallel()
	for _, from := range []string{"Backlog", "Todo", "Waiting"} {
		t.Run(from, func(t *testing.T) {
			s := newTestStore(t)
			mustProject(t, s, "MOD")
			mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr(from)})
			d, err := s.RecordAgentStart(t.Context(), "owner", mustDisplayID(t, "MOD-1"), agentStartComment)
			if err != nil {
				t.Fatal(err)
			}
			if d.StatusName != "In Progress" {
				t.Errorf("status = %q, want In Progress", d.StatusName)
			}
			if len(d.Comments) != 1 || d.Comments[0].Body != agentStartComment || d.Comments[0].Actor != "owner" {
				t.Errorf("comments = %+v", d.Comments)
			}
			var statusActs, commentActs int
			for _, a := range d.Activity {
				switch a.Field {
				case "status":
					statusActs++
					if a.Actor != "owner" {
						t.Errorf("status activity actor = %q", a.Actor)
					}
				case "comment":
					commentActs++
					if a.Actor != "owner" {
						t.Errorf("comment activity actor = %q", a.Actor)
					}
				}
			}
			if statusActs != 1 || commentActs != 1 {
				t.Errorf("activity = %+v", d.Activity)
			}
		})
	}
}

func TestRecordAgentStartKeepsInProgress(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	if _, err := s.CreateStatus(t.Context(), "owner", "MOD", model.CreateStatusInput{Name: "Review", Category: model.CategoryInProgress}); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr("Review")})
	d, err := s.RecordAgentStart(t.Context(), "owner", mustDisplayID(t, "MOD-1"), agentStartComment)
	if err != nil {
		t.Fatal(err)
	}
	if d.StatusName != "Review" {
		t.Errorf("status = %q, want Review", d.StatusName)
	}
	if len(d.Comments) != 1 {
		t.Errorf("comments = %+v", d.Comments)
	}
}

func TestRecordAgentStartPicksFirstInProgressByRank(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	review, err := s.CreateStatus(t.Context(), "owner", "MOD", model.CreateStatusInput{Name: "Review", Category: model.CategoryInProgress})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MoveStatus(t.Context(), "owner", review.ID, model.MoveInput{Before: ptr(statusIDByName(t, s, "MOD", "In Progress"))}); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr("Todo")})
	d, err := s.RecordAgentStart(t.Context(), "owner", mustDisplayID(t, "MOD-1"), agentStartComment)
	if err != nil {
		t.Fatal(err)
	}
	if d.StatusName != "Review" {
		t.Errorf("status = %q, want Review", d.StatusName)
	}
}

func TestRecordAgentStartWithoutInProgressStatus(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr("Backlog")})
	if err := s.DeleteStatus(t.Context(), "owner", statusIDByName(t, s, "MOD", "In Progress"), ptr(statusIDByName(t, s, "MOD", "Todo"))); err != nil {
		t.Fatal(err)
	}
	d, err := s.RecordAgentStart(t.Context(), "owner", mustDisplayID(t, "MOD-1"), agentStartComment)
	if err != nil {
		t.Fatal(err)
	}
	if d.StatusName != "Backlog" {
		t.Errorf("status = %q, want Backlog", d.StatusName)
	}
	if len(d.Comments) != 1 || d.Comments[0].Body != agentStartComment {
		t.Errorf("comments = %+v", d.Comments)
	}
}

func TestAgentStartableTask(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  string
		repo    *string
		invalid bool
	}{
		{"done", "Done", ptr("/tmp/repo"), false},
		{"canceled", "Canceled", ptr("/tmp/repo"), false},
		{"nil repo path", "Todo", nil, true},
		{"empty repo path", "Todo", ptr(""), true},
		{"ok", "Todo", ptr("/tmp/repo"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			mustProject(t, s, "MOD")
			// The path is set directly: validateRepoPath requires a real directory.
			if _, err := s.DB().Exec(`UPDATE projects SET repo_path = ? WHERE prefix = 'MOD'`, tc.repo); err != nil {
				t.Fatal(err)
			}
			mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr(tc.status)})
			d, p, err := s.AgentStartableTask(t.Context(), mustDisplayID(t, "MOD-1"))
			if tc.invalid {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("err = %v, want ErrInvalid", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if d.DisplayID != "MOD-1" || p.Prefix != "MOD" || strVal(p.RepoPath) != "/tmp/repo" {
				t.Errorf("task = %s, project = %+v", d.DisplayID, p)
			}
		})
	}
}
