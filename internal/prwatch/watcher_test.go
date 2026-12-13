package prwatch_test

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/prwatch"
	"github.com/ksoichiro/milepost/internal/store"
)

type fakeChecker struct {
	mu      sync.Mutex
	results map[string]result
	calls   []string
}

type result struct {
	c   model.PRCheck
	err error
}

func (f *fakeChecker) Check(_ context.Context, url string) (model.PRCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, url)
	r, ok := f.results[url]
	if !ok {
		return model.PRCheck{}, fmt.Errorf("unexpected %s", url)
	}
	return r.c, r.err
}

func (f *fakeChecker) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// linkPRs creates a task and records pull requests numbered ns on it. Each is
// watched, as a freshly recorded one is.
func linkPRs(t *testing.T, st *store.Store, ns ...int) map[int]model.PullRequest {
	t.Helper()
	if _, err := st.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	for _, n := range ns {
		if _, err := st.LinkPullRequest(t.Context(), "tester", id, model.LinkPullRequestInput{URL: prURL(n)}); err != nil {
			t.Fatal(err)
		}
	}
	return loadPRs(t, st)
}

func loadPRs(t *testing.T, st *store.Store) map[int]model.PullRequest {
	t.Helper()
	id, _ := model.ParseDisplayID("MOD-1")
	d, err := st.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[int]model.PullRequest{}
	for _, p := range d.PullRequests {
		out[int(p.Number)] = p
	}
	return out
}

func prURL(n int) string { return fmt.Sprintf("https://github.com/o/r/pull/%d", n) }

func open() model.PRCheck {
	return model.PRCheck{State: model.PRStateOpen, Checks: model.PRChecksPassing, Mergeable: model.PRMergeable}
}

func newWatcher(t *testing.T, st *store.Store, f *fakeChecker, now func() time.Time) *prwatch.Watcher {
	t.Helper()
	return prwatch.New(t.Context(), st, f, now)
}

func TestTickRecordsAndStops(t *testing.T) {
	st := openStore(t)
	linkPRs(t, st, 1, 2)
	f := &fakeChecker{results: map[string]result{
		prURL(1): {c: open()},
		prURL(2): {c: model.PRCheck{State: model.PRStateMerged, Checks: model.PRChecksPassing, Mergeable: model.PRMergeable}},
	}}
	newWatcher(t, st, f, time.Now).Tick(t.Context())
	got := loadPRs(t, st)
	if s := got[1].State; s == nil || *s != "OPEN" || !got[1].Watching || got[1].CheckedAt == nil {
		t.Errorf("open PR = %+v", got[1])
	}
	if s := got[2].State; s == nil || *s != "MERGED" || got[2].Watching {
		t.Errorf("merged PR = %+v", got[2])
	}
}

func TestTickNotFoundStops(t *testing.T) {
	st := openStore(t)
	linkPRs(t, st, 1)
	f := &fakeChecker{results: map[string]result{prURL(1): {err: fmt.Errorf("%w: gone", store.ErrNotFound)}}}
	newWatcher(t, st, f, time.Now).Tick(t.Context())
	if got := loadPRs(t, st)[1]; got.Watching || got.State != nil {
		t.Errorf("PR = %+v, want unwatched and unchecked", got)
	}
}

func TestTickErrorKeepsWatch(t *testing.T) {
	st := openStore(t)
	linkPRs(t, st, 1)
	f := &fakeChecker{results: map[string]result{prURL(1): {c: open()}}}
	w := newWatcher(t, st, f, time.Now)
	w.Tick(t.Context())
	f.mu.Lock()
	f.results[prURL(1)] = result{err: fmt.Errorf("gh down")}
	f.mu.Unlock()
	w.Tick(t.Context())
	got := loadPRs(t, st)[1]
	if got.State == nil || *got.State != "OPEN" || !got.Watching {
		t.Errorf("PR = %+v, want previous status and still watching", got)
	}
}

func TestRefreshSkips(t *testing.T) {
	st := openStore(t)
	linkPRs(t, st, 1, 2, 3, 4, 5, 6)
	now := time.Now()
	// 1 watching, 2 merged, 3 checked 10 s ago, 4 checked 2 min ago,
	// 5 closed 2 min ago, 6 never checked.
	record := func(n int, state string, ago time.Duration) {
		id := loadPRs(t, st)[n].ID
		c := open()
		c.State = state
		if err := st.RecordPullRequestCheck(t.Context(), id, c, now.Add(-ago)); err != nil {
			t.Fatal(err)
		}
	}
	record(2, "MERGED", time.Hour)
	record(3, "OPEN", 10*time.Second)
	record(4, "OPEN", 2*time.Minute)
	record(5, "CLOSED", 2*time.Minute)
	for _, n := range []int{3, 4, 5, 6} {
		if err := st.StopPullRequestWatch(t.Context(), loadPRs(t, st)[n].ID); err != nil {
			t.Fatal(err)
		}
	}
	prs := loadPRs(t, st)
	list := []model.PullRequest{prs[1], prs[2], prs[3], prs[4], prs[5], prs[6]}
	f := &fakeChecker{results: map[string]result{}}
	for n := 1; n <= 6; n++ {
		f.results[prURL(n)] = result{c: open()}
	}
	newWatcher(t, st, f, func() time.Time { return now }).Refresh(t.Context(), list)
	want := []string{prURL(4), prURL(5), prURL(6)}
	got := f.called()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("checked %v, want %v", got, want)
	}
}

func TestCheckSoon(t *testing.T) {
	st := openStore(t)
	prs := linkPRs(t, st, 1)
	f := &fakeChecker{results: map[string]result{prURL(1): {c: open()}}}
	newWatcher(t, st, f, time.Now).CheckSoon(prs[1].ID)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if loadPRs(t, st)[1].State != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("status never appeared")
}
