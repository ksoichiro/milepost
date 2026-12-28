package store

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/repourl"
)

func TestScopedMCPTasks(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	mustProject(t, s, "OWN")
	mustProject(t, s, "OTHER")
	first := mustTask(t, s, "OWN", model.CreateTaskInput{Title: "shared search text"})
	hidden := mustTask(t, s, "OTHER", model.CreateTaskInput{Title: "shared search text"})
	ro := s.MCPTasks([]string{first.ProjectID}, false, "mcp:client")
	rw := s.MCPTasks([]string{first.ProjectID}, true, "mcp:client")

	projects, err := ro.Projects(ctx, func(context.Context, string) string { return "" })
	if err != nil || len(projects) != 1 || projects[0].Prefix != "OWN" {
		t.Fatalf("projects: %+v, %v", projects, err)
	}
	list, err := ro.List(ctx, "", "search text", 0, 0)
	if err != nil || len(list) != 1 || list[0].ID != first.DisplayID {
		t.Fatalf("list: %+v, %v", list, err)
	}
	if _, err := ro.List(ctx, "OTHER", "", 0, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope list: %v", err)
	}
	if _, err := ro.Get(ctx, hidden.DisplayID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope get: %v", err)
	}
	if _, err := ro.Create(ctx, "OWN", "blocked", "", nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only create: %v", err)
	}
	if _, err := ro.Comment(ctx, first.DisplayID, "blocked"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only comment: %v", err)
	}
	if _, err := ro.Update(ctx, first.DisplayID, ptr("blocked"), nil, nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only update: %v", err)
	}
	if _, err := rw.Create(ctx, "OTHER", "blocked", "", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope create: %v", err)
	}
	if _, err := rw.Comment(ctx, hidden.DisplayID, "blocked"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope comment: %v", err)
	}
	if _, err := rw.Update(ctx, hidden.DisplayID, ptr("blocked"), nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-scope update: %v", err)
	}
	item, err := rw.Create(ctx, "OWN", "new title", "new body", nil)
	if err != nil {
		t.Fatal(err)
	}
	item, err = rw.Update(ctx, item.ID, ptr("updated"), ptr(""), nil)
	if err != nil || item.Title != "updated" || item.Body != nil {
		t.Fatalf("update: %+v, %v", item, err)
	}
	comment, err := rw.Comment(ctx, item.ID, "verified")
	if err != nil || comment.Actor != "mcp:client" {
		t.Fatalf("comment: %+v, %v", comment, err)
	}
	detail, err := ro.Get(ctx, item.ID)
	if err != nil || detail.Task.Title != "updated" || len(detail.Comments) != 1 || detail.Comments[0].Body != "verified" {
		t.Fatalf("detail: %+v, %v", detail, err)
	}
}

func TestScopedMCPProjectsRepoURL(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	repo := func(origin string) *string {
		t.Helper()
		dir := t.TempDir()
		cmds := [][]string{{"init", "-q"}}
		if origin != "" {
			cmds = append(cmds, []string{"remote", "add", "origin", origin})
		}
		for _, args := range cmds {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		return &dir
	}
	var granted []string
	for _, p := range []struct {
		prefix string
		path   *string
		grant  bool
	}{
		{"GHP", repo("https://user:token@github.com/o/r.git"), true},
		{"LOC", repo("/srv/git/repo.git"), true},
		{"NOR", repo(""), true},
		{"NOP", nil, true},
		{"OTHER", repo("git@github.com:o/hidden.git"), false},
	} {
		got, err := s.CreateProject(ctx, "owner", model.CreateProjectInput{Prefix: p.prefix, Name: p.prefix, RepoPath: p.path})
		if err != nil {
			t.Fatal(err)
		}
		if p.grant {
			granted = append(granted, got.ID)
		}
	}
	var asked []string
	projects, err := s.MCPTasks(granted, false, "mcp:client").Projects(ctx, func(ctx context.Context, repo string) string {
		asked = append(asked, repo)
		return repourl.Origin(ctx, repo)
	})
	if err != nil {
		t.Fatal(err)
	}
	// The project outside the grant and the one without a path are not looked up.
	if len(asked) != 3 {
		t.Errorf("looked up %v", asked)
	}
	urls := map[string]string{}
	for _, p := range projects {
		urls[p.Prefix] = p.RepoURL
	}
	if len(urls) != 4 || urls["GHP"] != "https://github.com/o/r" || urls["LOC"] != "" || urls["NOR"] != "" || urls["NOP"] != "" {
		t.Fatalf("repo urls = %v", urls)
	}
	b, err := json.Marshal(projects)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"user", "token", "hidden", "/srv/git", "repo_path"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("projects leak %q: %s", leak, b)
		}
	}
}

func TestScopedMCPWriteback(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	mustProject(t, s, "OWN")
	mustProject(t, s, "OTHER")
	a := mustTask(t, s, "OWN", model.CreateTaskInput{Title: "a"})
	b := mustTask(t, s, "OWN", model.CreateTaskInput{Title: "b"})
	c := mustTask(t, s, "OTHER", model.CreateTaskInput{Title: "c"})
	rw := s.MCPTasks([]string{a.ProjectID}, true, "mcp:client")
	ro := s.MCPTasks([]string{a.ProjectID}, false, "mcp:read")
	if values, err := rw.Names(ctx, "OWN", "statuses"); err != nil || len(values) == 0 {
		t.Fatalf("statuses: %v, %v", values, err)
	}
	if _, err := rw.Names(ctx, "OTHER", "labels"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ungranted metadata: %v", err)
	}
	if err := ro.Link(ctx, a.DisplayID, b.DisplayID, "related", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only link: %v", err)
	}
	if err := rw.Link(ctx, a.DisplayID, c.DisplayID, "related", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("scope on linked task: %v", err)
	}
	if err := rw.Link(ctx, a.DisplayID, b.DisplayID, "related", false); err != nil {
		t.Fatal(err)
	}
	if err := rw.Link(ctx, a.DisplayID, b.DisplayID, "related", true); err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Move(ctx, a.DisplayID, model.MoveInput{After: ptr(c.DisplayID)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ungranted rank anchor: %v", err)
	}
	if _, err := rw.Move(ctx, a.DisplayID, model.MoveInput{After: ptr(b.DisplayID)}); err != nil {
		t.Fatal(err)
	}
	ordered, err := rw.List(ctx, "OWN", "", 0, 0)
	if err != nil || len(ordered) != 2 || ordered[0].ID != b.DisplayID || ordered[1].ID != a.DisplayID {
		t.Fatalf("list after move: %+v, %v", ordered, err)
	}
	if _, err := rw.RecordPR(ctx, c.DisplayID, "https://github.com/example/repo/pull/1", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ungranted PR: %v", err)
	}
	if _, err := rw.RecordPR(ctx, a.DisplayID, "https://github.com/example/repo/pull/1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := rw.RecordBranch(ctx, c.DisplayID, "work", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ungranted branch: %v", err)
	}
	if _, err := rw.RecordBranch(ctx, a.DisplayID, "work", ""); err != nil {
		t.Fatal(err)
	}
	own, err := rw.Comment(ctx, a.DisplayID, "before")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Edit(ctx, own.ID, "after"); err != nil {
		t.Fatal(err)
	}
	foreign, err := s.AddComment(ctx, "owner", mustDisplayID(t, a.DisplayID), model.CreateCommentInput{Body: "not yours"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Edit(ctx, foreign.ID, "blocked"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("someone else's comment: %v", err)
	}
	other, err := s.AddComment(ctx, "mcp:client", mustDisplayID(t, c.DisplayID), model.CreateCommentInput{Body: "not in scope"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Edit(ctx, other.ID, "blocked"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("owned comment outside grant: %v", err)
	}
}
