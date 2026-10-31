package agent_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/fuda/internal/agent"
)

const prURL = "https://github.com/o/r/pull/7"

// stubGH returns a GitHub backed by testdata/gh, which prints the fixture and
// records its arguments in the returned file.
func stubGH(t *testing.T, fixture string) (agent.GitHub, string) {
	t.Helper()
	gh, err := filepath.Abs("testdata/gh")
	if err != nil {
		t.Fatal(err)
	}
	fx, err := filepath.Abs(filepath.Join("testdata", fixture+".json"))
	if err != nil {
		t.Fatal(err)
	}
	args := filepath.Join(t.TempDir(), "args")
	return agent.NewGH(gh, []string{"GH_FIXTURE=" + fx, "GH_ARGS_FILE=" + args}), args
}

func TestViewParsesChecks(t *testing.T) {
	cases := []struct {
		fixture, state, reason string
		mergeable              bool
	}{
		{"pr_failing", "OPEN", agent.ReasonChecksFailing, false},
		{"pr_pending", "OPEN", agent.ReasonChecksPending, false},
		{"pr_success", "OPEN", "", true},
		{"pr_conflict", "OPEN", agent.ReasonNotMergeable, false},
		{"pr_merged", "MERGED", agent.ReasonMerged, false},
		{"pr_empty_rollup", "OPEN", "", true},
		{"pr_skipped", "OPEN", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			gh, args := stubGH(t, tc.fixture)
			got, err := gh.View(t.Context(), prURL)
			if err != nil {
				t.Fatal(err)
			}
			if got.URL != prURL || got.Number != 7 || got.Title != "T" || got.State != tc.state || got.Reason != tc.reason || got.Mergeable != tc.mergeable {
				t.Errorf("View = %+v", got)
			}
			b, _ := os.ReadFile(args)
			want := "pr view " + prURL + " --json number,title,state,mergeable,mergeStateStatus,statusCheckRollup\n"
			if string(b) != want {
				t.Errorf("args = %q, want %q", b, want)
			}
		})
	}
}

func TestMergeArgs(t *testing.T) {
	gh, args := stubGH(t, "pr_success")
	if err := gh.Merge(t.Context(), prURL); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(args)
	if got := strings.TrimSpace(string(b)); got != "pr merge "+prURL+" --merge" {
		t.Errorf("args = %q", got)
	}
}

func TestResolveGH(t *testing.T) {
	look := func(string) (string, error) { return "/usr/bin/gh", nil }
	if p, err := agent.ResolveGH("", look); err != nil || p != "/usr/bin/gh" {
		t.Errorf("ResolveGH = %q, %v", p, err)
	}
	if _, err := agent.ResolveGH("/does/not/exist", look); err == nil {
		t.Error("a missing configured path is an error")
	}
}
