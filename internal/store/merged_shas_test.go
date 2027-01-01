package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
)

// countingGit counts the reads that would each be a job on a runner.
type countingGit struct {
	fakeGit
	place string
	calls atomic.Int32
	// gate holds the answer back until it is closed.
	gate chan struct{}

	mu   sync.Mutex
	shas []string
	err  error
}

func (f *countingGit) Place() string { return f.place }

func (f *countingGit) MergedSHAs(ctx context.Context, _ string, _, _ time.Time) ([]string, error) {
	f.calls.Add(1)
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.shas, f.err
}

func (f *countingGit) MainMerge(_ context.Context, _, rev string) (string, error) { return rev, nil }

func (f *countingGit) answer(shas []string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shas, f.err = shas, err
}

// mergedCounter is a store with one project that has a repository. Its clock
// stands still at noon until the test moves it.
func mergedCounter(t *testing.T, g gitstate.Evaluator) (s *Store, now *time.Time, count func() int64) {
	t.Helper()
	s = newTestStore(t)
	s.SetGitState(g)
	at := time.Date(2026, 11, 22, 12, 0, 0, 0, time.Local)
	now = &at
	s.mergedSHAs.now = func() time.Time { return *now }
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	return s, now, func() int64 {
		t.Helper()
		got, err := s.ListProjectSummaries(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range got {
			if p.Prefix == "MOD" {
				return p.UnreviewedMergedCount
			}
		}
		t.Fatal("no MOD in the list")
		return 0
	}
}

func wantReads(t *testing.T, g *countingGit, want int32) {
	t.Helper()
	if got := g.calls.Load(); got != want {
		t.Fatalf("%d reads, want %d", got, want)
	}
}

func TestProjectListReadsMergesOncePerMinute(t *testing.T) {
	t.Parallel()
	g := &countingGit{shas: []string{"c1", "c2"}}
	_, now, count := mergedCounter(t, g)
	for range 5 {
		if n := count(); n != 2 {
			t.Fatalf("count = %d, want 2", n)
		}
	}
	wantReads(t, g, 1)

	g.answer([]string{"c1", "c2", "c3"}, nil)
	*now = now.Add(mergedSHAsTTL)
	if n := count(); n != 3 {
		t.Fatalf("count after a minute = %d, want 3", n)
	}
	wantReads(t, g, 2)
}

func TestReviewMarkShowsInTheCountAtOnce(t *testing.T) {
	t.Parallel()
	const sha = "1111111111111111111111111111111111111111"
	g := &countingGit{shas: []string{sha, "2222222222222222222222222222222222222222"}}
	s, _, count := mergedCounter(t, g)
	if n := count(); n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}
	if _, err := s.PutMergedReview(t.Context(), "me", "MOD", sha, model.PutMergedReviewInput{Verdict: "ok"}); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 1 {
		t.Fatalf("count after the mark = %d, want 1", n)
	}
	if err := s.DeleteMergedReview(t.Context(), "me", "MOD", sha); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 2 {
		t.Fatalf("count after the undo = %d, want 2", n)
	}
	wantReads(t, g, 1)
}

func TestMergesAreReadAgainOnANewDay(t *testing.T) {
	t.Parallel()
	g := &countingGit{shas: []string{"c1"}}
	_, now, count := mergedCounter(t, g)
	*now = time.Date(2026, 11, 22, 23, 59, 50, 0, time.Local)
	count()
	*now = now.Add(20 * time.Second)
	count()
	wantReads(t, g, 2)
}

func TestMergesAreReadAgainWhenTheRepositoryMoves(t *testing.T) {
	t.Parallel()
	g := &countingGit{shas: []string{"c1"}}
	s, _, count := mergedCounter(t, g)
	count()
	other := t.TempDir()
	if _, err := s.UpdateProject(t.Context(), "me", "MOD", model.UpdateProjectInput{RepoPath: &other}); err != nil {
		t.Fatal(err)
	}
	count()
	wantReads(t, g, 2)

	// The same path on another machine is another repository.
	a := &countingGit{place: "runner-a", shas: []string{"c1", "c2"}}
	b := &countingGit{place: "runner-b", shas: []string{"c1", "c2", "c3"}}
	at := a
	s.SetGitSource(func(context.Context, string, string) (gitstate.Evaluator, string, error) { return at, other, nil })
	if n := count(); n != 2 {
		t.Fatalf("count on runner-a = %d, want 2", n)
	}
	at = b
	if n := count(); n != 3 {
		t.Fatalf("count on runner-b = %d, want 3", n)
	}
	wantReads(t, a, 1)
	wantReads(t, b, 1)
}

func TestConcurrentListsShareOneRead(t *testing.T) {
	t.Parallel()
	g := &countingGit{shas: []string{"c1"}, gate: make(chan struct{})}
	s, _, _ := mergedCounter(t, g)
	// The one that starts the read goes away, as a page that reloads does.
	gone, leave := context.WithCancel(t.Context())
	first := make(chan struct{})
	go func() {
		defer close(first)
		_, _ = s.ListProjectSummaries(gone, false)
	}()
	for g.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	leave()
	<-first

	var wg sync.WaitGroup
	counts := make([]int64, 4)
	for i := range counts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := s.ListProjectSummaries(t.Context(), false)
			if err != nil {
				t.Error(err)
				return
			}
			for _, p := range got {
				counts[i] += p.UnreviewedMergedCount
			}
		}()
	}
	close(g.gate)
	wg.Wait()
	for _, n := range counts {
		if n != 1 {
			t.Fatalf("counts = %v, want 1 each", counts)
		}
	}
	wantReads(t, g, 1)
}

func TestFailedReadIsNotRepeatedByEachList(t *testing.T) {
	t.Parallel()
	g := &countingGit{err: errors.New("the runner does not answer")}
	_, now, count := mergedCounter(t, g)
	for range 5 {
		if n := count(); n != 0 {
			t.Fatalf("count = %d, want 0", n)
		}
	}
	wantReads(t, g, 1)

	// It is tried again sooner than an answer is, so the badge is soon back.
	g.answer([]string{"c1"}, nil)
	*now = now.Add(mergedSHAsRetry)
	if n := count(); n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
	wantReads(t, g, 2)
}
