package gitstate

import (
	"context"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestStandings(t *testing.T) {
	r := newRepo(t)
	r.git("branch", "fresh")
	r.feature("open")
	r.feature("merged")
	r.git("merge", "-q", "--no-ff", "--no-edit", "merged")
	r.feature("ff")
	r.git("merge", "-q", "--ff-only", "ff")
	// A pull request merged on the remote: origin/main moved, local main did not.
	r.feature("remote")
	r.git("checkout", "-q", "-b", "up")
	r.git("merge", "-q", "--no-ff", "--no-edit", "remote")
	r.git("update-ref", "refs/remotes/origin/main", "up")
	r.git("checkout", "-q", "main")

	want := map[string]string{
		"fresh": model.BranchContained, "open": model.BranchNotMerged, "merged": model.BranchMerged,
		"ff": model.BranchContained, "remote": model.BranchMerged, "gone": model.BranchUnknown,
	}
	var names []string
	for n := range want {
		names = append(names, n)
	}
	got := Git{}.Standings(context.Background(), r.dir, names)
	for i, n := range names {
		if got[i].State != want[n] {
			t.Errorf("%s = %q, want %q", n, got[i].State, want[n])
		}
	}
}

func TestStandingsUnknownWithoutARepository(t *testing.T) {
	for _, dir := range []string{"", t.TempDir()} {
		if got := (Git{}).Standings(context.Background(), dir, []string{"x"}); got[0].State != model.BranchUnknown {
			t.Errorf("%q = %+v, want unknown", dir, got)
		}
	}
}
