package prwatch

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// blockingChecker waits until the context given to Check ends.
type blockingChecker struct{}

func (blockingChecker) Check(ctx context.Context, _ string) (model.PRCheck, error) {
	<-ctx.Done()
	return model.PRCheck{}, ctx.Err()
}

func TestTickTimeout(t *testing.T) {
	st, err := storetest.Open(t.Context(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	for _, u := range []string{"https://github.com/o/r/pull/1", "https://github.com/o/r/pull/2"} {
		if _, err := st.LinkPullRequest(t.Context(), "tester", id, model.LinkPullRequestInput{URL: u}); err != nil {
			t.Fatal(err)
		}
	}
	w := New(t.Context(), st, blockingChecker{}, time.Now)
	w.timeout = 50 * time.Millisecond
	start := time.Now()
	w.Tick(t.Context())
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Tick took %v, want about 2 x timeout", d)
	}
}
