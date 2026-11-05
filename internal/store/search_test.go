package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/query"
)

func searchIDs(t *testing.T, s *Store, q string) []model.SearchHit {
	t.Helper()
	hits, err := s.SearchTasks(t.Context(), q, 0)
	if err != nil {
		t.Fatalf("SearchTasks(%q): %v", q, err)
	}
	return hits
}

func hitIDs(hits []model.SearchHit) []string {
	ids := []string{}
	for _, h := range hits {
		ids = append(ids, h.Task.DisplayID)
	}
	return ids
}

func TestSearchFindsBodyAndComments(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "alpha", Body: ptr("needs a dragonfruit patch")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "beta"})
	c, err := s.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-2"), model.CreateCommentInput{Body: "see the zeppelin notes"})
	if err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(searchIDs(t, s, "dragonfruit")); !sameIDs(got, []string{"MOD-1"}) {
		t.Errorf("body = %v", got)
	}
	hits := searchIDs(t, s, "zeppelin")
	if !sameIDs(hitIDs(hits), []string{"MOD-2"}) {
		t.Fatalf("comment = %v", hitIDs(hits))
	}
	if !strings.Contains(hits[0].Snippet, "\x02zeppelin\x03") {
		t.Errorf("snippet = %q", hits[0].Snippet)
	}
	if _, err := s.UpdateComment(t.Context(), "a", c.ID, "now about quokkas"); err != nil {
		t.Fatal(err)
	}
	if got := searchIDs(t, s, "zeppelin"); len(got) != 0 {
		t.Errorf("old comment text still found: %v", hitIDs(got))
	}
	if got := hitIDs(searchIDs(t, s, "quokkas")); !sameIDs(got, []string{"MOD-2"}) {
		t.Errorf("updated comment = %v", got)
	}
	if err := s.DeleteComment(t.Context(), "a", c.ID); err != nil {
		t.Fatal(err)
	}
	if got := searchIDs(t, s, "quokkas"); len(got) != 0 {
		t.Errorf("deleted comment still found: %v", hitIDs(got))
	}
}

func TestSearchDisplayIDFirst(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "mentions MOD-2 in passing portal"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "unrelated"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "portal again"})
	got := hitIDs(searchIDs(t, s, "portal mod-2"))
	if !sameIDs(got, []string{"MOD-2", "MOD-1", "MOD-3"}) && !sameIDs(got, []string{"MOD-2", "MOD-3", "MOD-1"}) {
		t.Errorf("order = %v", got)
	}
	if got[0] != "MOD-2" {
		t.Errorf("exact ID must come first: %v", got)
	}
}

func TestSearchAfterTaskUpdateReflectsNewTitle(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "old marmot"})
	title, body := "new wombat", "capybara"
	if _, err := s.UpdateTask(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{Title: &title, Body: &body}); err != nil {
		t.Fatal(err)
	}
	if got := searchIDs(t, s, "marmot"); len(got) != 0 {
		t.Errorf("old title still found")
	}
	for _, q := range []string{"wombat", "capybara"} {
		if got := hitIDs(searchIDs(t, s, q)); !sameIDs(got, []string{"MOD-1"}) {
			t.Errorf("%s = %v", q, got)
		}
	}
	if err := s.DeleteTask(t.Context(), "a", mustDisplayID(t, "MOD-1")); err != nil {
		t.Fatal(err)
	}
	if got := searchIDs(t, s, "wombat"); len(got) != 0 {
		t.Errorf("deleted task still found")
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM tasks_fts`).Scan(&n); err != nil || n != 0 {
		t.Errorf("tasks_fts rows = %d, err %v", n, err)
	}
}

func TestSearchIncludesFinishedAndAppliesFilters(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "portal one"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "portal two"})
	setStatus(t, s, "MOD-2", "Done")
	if got := hitIDs(searchIDs(t, s, "portal")); !sameIDs(got, []string{"MOD-1", "MOD-2"}) && !sameIDs(got, []string{"MOD-2", "MOD-1"}) {
		t.Errorf("finished must be included: %v", got)
	}
	if got := hitIDs(searchIDs(t, s, "portal open:true")); !sameIDs(got, []string{"MOD-1"}) {
		t.Errorf("open:true = %v", got)
	}
}

func TestSearchSpecialCharactersDoNotError(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "the nether-portal fix"})
	for _, q := range []string{"nether-portal", `"nether-portal"`, "NEAR AND OR", "a*"} {
		if _, err := s.SearchTasks(t.Context(), q, 10); err != nil {
			t.Errorf("SearchTasks(%q): %v", q, err)
		}
	}
	if got := hitIDs(searchIDs(t, s, "nether-portal")); !sameIDs(got, []string{"MOD-1"}) {
		t.Errorf("nether-portal = %v", got)
	}
}

func TestSearchBadQueryAndLimit(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	_, err := s.SearchTasks(t.Context(), "foo:bar", 10)
	var pe *query.ParseError
	if !errors.Is(err, ErrInvalid) || !errors.As(err, &pe) {
		t.Errorf("err = %v, want ErrInvalid wrapping *query.ParseError", err)
	}
	if _, err := s.SearchTasks(t.Context(), "x", -1); !errors.Is(err, ErrInvalid) {
		t.Errorf("negative limit err = %v", err)
	}
	for _, n := range []string{"a", "b", "c"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "shared " + n})
	}
	hits, err := s.SearchTasks(t.Context(), "shared", 2)
	if err != nil || len(hits) != 2 {
		t.Errorf("limit 2 = %d hits, err %v", len(hits), err)
	}
}

func TestSearchSnippetUsesControlMarkers(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "lighting", Body: ptr("see [WIP] portal lighting")})
	hits := searchIDs(t, s, "portal")
	if len(hits) != 1 {
		t.Fatalf("hits = %v", hitIDs(hits))
	}
	sn := hits[0].Snippet
	if !strings.Contains(sn, model.SnippetStart+"portal"+model.SnippetEnd) {
		t.Errorf("snippet lacks control markers: %q", sn)
	}
	if !strings.Contains(sn, "[WIP]") {
		t.Errorf("literal brackets were altered: %q", sn)
	}
}

func TestSearchPullRequestRefs(t *testing.T) {
	t.Parallel()
	s := prFixture(t)
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "d", Body: ptr("mentions b-a and 33")})
	for _, q := range []string{"#33", prURL, prURL + "/files"} {
		if got := hitIDs(searchIDs(t, s, q)); !sameIDs(got, []string{"MOD-1"}) {
			t.Errorf("%q = %v", q, got)
		}
	}
	if got := hitIDs(searchIDs(t, s, "b-a")); !sameIDs(got, []string{"MOD-1", "MOD-4"}) {
		t.Errorf("b-a = %v", got)
	}
	if got := hitIDs(searchIDs(t, s, "33")); !sameIDs(got, []string{"MOD-4"}) {
		t.Errorf("33 = %v", got)
	}
	if got := hitIDs(searchIDs(t, s, "MOD-3 #33")); !sameIDs(got, []string{"MOD-3", "MOD-1"}) {
		t.Errorf("id then pr = %v", got)
	}
}

func TestSearchInvalidPullRequestFilter(t *testing.T) {
	t.Parallel()
	s := prFixture(t)
	if _, err := s.SearchTasks(t.Context(), "pr:abc", 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
}
