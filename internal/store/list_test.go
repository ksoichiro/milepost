package store

import (
	"encoding/base64"
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/query"
)

func listIDs(t *testing.T, s *Store, opts model.ListOptions) []string {
	t.Helper()
	page, err := s.ListTasks(t.Context(), opts)
	if err != nil {
		t.Fatalf("ListTasks(%+v): %v", opts, err)
	}
	ids := []string{}
	for _, it := range page.Items {
		ids = append(ids, it.DisplayID)
	}
	return ids
}

func sameIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func setStatus(t *testing.T, s *Store, id, status string) {
	t.Helper()
	if _, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, id), model.UpdateTaskInput{Status: &status}); err != nil {
		t.Fatal(err)
	}
}

func TestListHidesFinishedByDefault(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "c"})
	setStatus(t, s, "MOD-2", "Done")
	setStatus(t, s, "MOD-3", "Canceled")
	if got := listIDs(t, s, model.ListOptions{}); !sameIDs(got, []string{"MOD-1"}) {
		t.Errorf("default = %v", got)
	}
	if got := listIDs(t, s, model.ListOptions{Query: "open:false"}); !sameIDs(got, []string{"MOD-2", "MOD-3"}) {
		t.Errorf("open:false = %v", got)
	}
}

func TestListCategoryFilterShowsFinished(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	setStatus(t, s, "MOD-2", "Done")
	if got := listIDs(t, s, model.ListOptions{Query: "category:done"}); !sameIDs(got, []string{"MOD-2"}) {
		t.Errorf("category:done = %v", got)
	}
	if got := listIDs(t, s, model.ListOptions{Query: "-category:done"}); !sameIDs(got, []string{"MOD-1"}) {
		t.Errorf("-category:done = %v", got)
	}
}

func TestListStatusNameShowsFinished(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	setStatus(t, s, "MOD-2", "Done")
	if got := listIDs(t, s, model.ListOptions{Query: "status:Done"}); !sameIDs(got, []string{"MOD-2"}) {
		t.Errorf("status:Done = %v", got)
	}
	// A negated status term names nothing to show, so the open default stays.
	if got := listIDs(t, s, model.ListOptions{Query: "-status:Backlog"}); !sameIDs(got, []string{}) {
		t.Errorf("-status:Backlog = %v", got)
	}
}

func TestListOpenAllShowsEverything(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "c"})
	setStatus(t, s, "MOD-2", "Done")
	setStatus(t, s, "MOD-3", "Canceled")
	for _, q := range []string{"open:all", "open:any"} {
		if got := listIDs(t, s, model.ListOptions{Query: q}); !sameIDs(got, []string{"MOD-1", "MOD-2", "MOD-3"}) {
			t.Errorf("%s = %v", q, got)
		}
	}
}

func TestListNegation(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a", Type: ptr("Step")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b", Type: ptr("Feature")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "c", Type: ptr("Task")})
	if got := listIDs(t, s, model.ListOptions{Query: "-type:step"}); !sameIDs(got, []string{"MOD-2", "MOD-3"}) {
		t.Errorf("-type:step = %v", got)
	}
	if got := listIDs(t, s, model.ListOptions{Query: "type:step type:FEATURE"}); !sameIDs(got, []string{"MOD-1", "MOD-2"}) {
		t.Errorf("OR = %v", got)
	}
}

func TestListFilterKeys(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustProject(t, s, "WEB")
	if _, err := s.CreateMilestone(t.Context(), "tester", "MOD", model.CreateMilestoneInput{Name: "0.3"}); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "parent", Priority: ptr("P1"), Milestone: ptr("0.3")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "child", Parent: ptr("MOD-1"), Status: ptr("In Progress")})
	mustTask(t, s, "WEB", model.CreateTaskInput{Title: "other"})
	cases := []struct {
		q    string
		want []string
	}{
		{"project:mod", []string{"MOD-1", "MOD-2"}},
		{"project:web", []string{"WEB-1"}},
		{"status:\"in progress\"", []string{"MOD-2"}},
		{"priority:P1", []string{"MOD-1"}},
		{"-priority:P1", []string{"WEB-1", "MOD-2"}},
		{"milestone:0.3", []string{"MOD-1"}},
		{"-milestone:0.3", []string{"WEB-1", "MOD-2"}},
		{"parent:mod-1", []string{"MOD-2"}},
		{"-parent:MOD-1", []string{"MOD-1", "WEB-1"}},
		{"WEB-1 mod-2", []string{"WEB-1", "MOD-2"}},
		{"category:in_progress project:MOD", []string{"MOD-2"}},
		{"status:backlog project:WEB", []string{"WEB-1"}},
	}
	for _, tc := range cases {
		if got := listIDs(t, s, model.ListOptions{Query: tc.q}); !sameIDs(got, tc.want) {
			t.Errorf("%q = %v, want %v", tc.q, got, tc.want)
		}
	}
}

func TestListTextRestrictsToFTS(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "portal lighting"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "other", Body: ptr("nether portal")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "unrelated"})
	if got := listIDs(t, s, model.ListOptions{Query: "portal"}); !sameIDs(got, []string{"MOD-1", "MOD-2"}) {
		t.Errorf("portal = %v", got)
	}
	if got := listIDs(t, s, model.ListOptions{Query: "portal lighting"}); !sameIDs(got, []string{"MOD-1"}) {
		t.Errorf("portal lighting = %v", got)
	}
}

func TestListSortPriority(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "none"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "p1", Priority: ptr("P1")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "p0", Priority: ptr("P0")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "none2"})
	if got := listIDs(t, s, model.ListOptions{Sort: "priority"}); !sameIDs(got, []string{"MOD-3", "MOD-2", "MOD-1", "MOD-4"}) {
		t.Errorf("priority sort = %v", got)
	}
	if got := listIDs(t, s, model.ListOptions{}); !sameIDs(got, []string{"MOD-1", "MOD-2", "MOD-3", "MOD-4"}) {
		t.Errorf("rank sort = %v", got)
	}
}

func TestListSortUpdatedAndCreated(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "c"})
	title := "a2"
	if _, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if got := listIDs(t, s, model.ListOptions{Sort: "updated"}); !sameIDs(got, []string{"MOD-1", "MOD-3", "MOD-2"}) {
		t.Errorf("updated = %v", got)
	}
	if got := listIDs(t, s, model.ListOptions{Sort: "created"}); !sameIDs(got, []string{"MOD-3", "MOD-2", "MOD-1"}) {
		t.Errorf("created = %v", got)
	}
}

func TestListPagination(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: n})
	}
	var all []string
	cursor, pages := "", 0
	for {
		page, err := s.ListTasks(t.Context(), model.ListOptions{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, it := range page.Items {
			all = append(all, it.DisplayID)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if pages != 3 || !sameIDs(all, []string{"MOD-1", "MOD-2", "MOD-3", "MOD-4", "MOD-5"}) {
		t.Errorf("pages = %d, all = %v", pages, all)
	}
	// An exactly full last page has no next cursor.
	page, err := s.ListTasks(t.Context(), model.ListOptions{Limit: 5})
	if err != nil || page.NextCursor != "" || len(page.Items) != 5 {
		t.Errorf("full page = %d items, cursor %q, err %v", len(page.Items), page.NextCursor, err)
	}
}

func TestListLimitAndCursorValidation(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	for _, o := range []model.ListOptions{
		{Limit: -1},
		{Sort: "bogus"},
		{Cursor: "!!!"},
		{Cursor: base64.RawURLEncoding.EncodeToString([]byte(`{"o":-3}`))},
		{Cursor: base64.RawURLEncoding.EncodeToString([]byte(`nope`))},
		{Query: "parent:notanid"},
	} {
		if _, err := s.ListTasks(t.Context(), o); !errors.Is(err, ErrInvalid) {
			t.Errorf("ListTasks(%+v) err = %v, want ErrInvalid", o, err)
		}
	}
	if _, err := s.ListTasks(t.Context(), model.ListOptions{Limit: 100000}); err != nil {
		t.Errorf("oversized limit should clamp, got %v", err)
	}
}

func TestListBadQueryReturnsErrInvalid(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	_, err := s.ListTasks(t.Context(), model.ListOptions{Query: "foo:bar"})
	var pe *query.ParseError
	if !errors.Is(err, ErrInvalid) || !errors.As(err, &pe) || pe.Token != "foo:bar" {
		t.Errorf("err = %v, want ErrInvalid wrapping *query.ParseError", err)
	}
}

func prFixture(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "c"})
	if _, err := s.LinkPullRequest(t.Context(), "me", mustDisplayID(t, "MOD-1"), model.LinkPullRequestInput{URL: prURL, Branch: "b-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkPullRequest(t.Context(), "me", mustDisplayID(t, "MOD-2"), model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/34"}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestListFilterPullRequest(t *testing.T) {
	t.Parallel()
	s := prFixture(t)
	for q, want := range map[string][]string{
		"pr:33":  {"MOD-1"},
		"pr:#33": {"MOD-1"},
		"pr:https://github.com/o/r/pull/33/files": {"MOD-1"},
		"-pr:33":      {"MOD-2", "MOD-3"},
		"branch:b-a":  {"MOD-1"},
		"pr:33 pr:34": {"MOD-1", "MOD-2"},
	} {
		if got := listIDs(t, s, model.ListOptions{Query: q}); !sameIDs(got, want) {
			t.Errorf("%q = %v, want %v", q, got, want)
		}
	}
	for _, q := range []string{"pr:abc", "pr:0", "pr:https://github.com/o/r/issues/3"} {
		if _, err := s.ListTasks(t.Context(), model.ListOptions{Query: q}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: err = %v, want ErrInvalid", q, err)
		}
	}
}

func TestListBarePullRequestRefs(t *testing.T) {
	t.Parallel()
	s := prFixture(t)
	mustProject(t, s, "OTH")
	mustTask(t, s, "OTH", model.CreateTaskInput{Title: "d"})
	if _, err := s.LinkPullRequest(t.Context(), "me", mustDisplayID(t, "OTH-1"), model.LinkPullRequestInput{URL: prURL}); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string][]string{
		"#34":                 {"MOD-2"},
		"#99":                 {},
		prURL + "/files":      {"MOD-1", "OTH-1"},
		"#33 project:MOD":     {"MOD-1"},
		"#33 #34 project:MOD": {"MOD-1", "MOD-2"},
	} {
		if got := listIDs(t, s, model.ListOptions{Query: q}); !sameIDs(got, want) {
			t.Errorf("%q = %v, want %v", q, got, want)
		}
	}
}

func TestListFilterBlocked(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for _, title := range []string{"prereq", "blocked", "free", "released"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: title})
	}
	// MOD-2 waits for MOD-1, MOD-4 waited for MOD-3 which is done now.
	for _, p := range [][2]string{{"MOD-1", "MOD-2"}, {"MOD-3", "MOD-4"}} {
		if err := s.LinkTasks(t.Context(), "me", mustDisplayID(t, p[0]), mustDisplayID(t, p[1]), "blocks"); err != nil {
			t.Fatal(err)
		}
	}
	setStatus(t, s, "MOD-3", "Done")
	if got := listIDs(t, s, model.ListOptions{Query: "blocked:true"}); !sameIDs(got, []string{"MOD-2"}) {
		t.Errorf("blocked:true = %v", got)
	}
	if got := listIDs(t, s, model.ListOptions{Query: "blocked:false"}); !sameIDs(got, []string{"MOD-1", "MOD-4"}) {
		t.Errorf("blocked:false = %v", got)
	}
}
