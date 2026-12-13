package agent_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

const prURL = "https://github.com/o/r/pull/7"

// stubGH returns a GitHub backed by testdata/gh, which prints the fixture and
// records its arguments in the returned file.
func stubGH(t *testing.T, fixture string) (agent.GitHubClient, string) {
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
	t.Parallel()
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
		// A failed attempt that was rerun to success must not count.
		{"pr_rerun_success", "OPEN", "", true},
		{"pr_rerun_failing", "OPEN", agent.ReasonChecksFailing, false},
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
			want := "pr view " + prURL + " --json number,title,state,isDraft,mergeable,mergeStateStatus,statusCheckRollup,headRefOid,baseRefName,additions,deletions,changedFiles,author\n"
			if string(b) != want {
				t.Errorf("args = %q, want %q", b, want)
			}
		})
	}
}

func TestMergeArgs(t *testing.T) {
	t.Parallel()
	gh, args := stubGH(t, "pr_success")
	for _, method := range []string{"merge", "squash", "rebase"} {
		if err := gh.Merge(t.Context(), prURL, method); err != nil {
			t.Fatal(err)
		}
		// The stub appends one line per run.
		b, _ := os.ReadFile(args)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if got := lines[len(lines)-1]; got != "pr merge "+prURL+" --"+method {
			t.Errorf("%s: args = %q", method, got)
		}
	}
}

func TestMergeRejectsUnknownMethod(t *testing.T) {
	t.Parallel()
	gh, args := stubGH(t, "pr_success")
	for _, method := range []string{"", "ff-only", "--admin"} {
		if err := gh.Merge(t.Context(), prURL, method); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("Merge(%q) = %v, want ErrInvalid", method, err)
		}
	}
	// Nothing reached gh, so a bad value cannot become a flag.
	if b, _ := os.ReadFile(args); len(b) != 0 {
		t.Errorf("gh ran with %q", b)
	}
}

func TestResolveGH(t *testing.T) {
	t.Parallel()
	look := func(string) (string, error) { return "/usr/bin/gh", nil }
	if p, err := agent.ResolveGH("", look); err != nil || p != "/usr/bin/gh" {
		t.Errorf("ResolveGH = %q, %v", p, err)
	}
	if _, err := agent.ResolveGH("/does/not/exist", look); err == nil {
		t.Error("a missing configured path is an error")
	}
}

func TestCheckParses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		fixture string
		want    model.PRCheck
	}{
		{"pr_failing", model.PRCheck{State: "OPEN", Checks: "failing", Mergeable: "MERGEABLE", Running: true}},
		{"pr_pending", model.PRCheck{State: "OPEN", Checks: "pending", Mergeable: "MERGEABLE", Running: true}},
		{"pr_success", model.PRCheck{State: "OPEN", Checks: "passing", Mergeable: "MERGEABLE"}},
		{"pr_empty_rollup", model.PRCheck{State: "OPEN", Checks: "none", Mergeable: "MERGEABLE"}},
		{"pr_conflict", model.PRCheck{State: "OPEN", Checks: "none", Mergeable: "CONFLICTING"}},
		{"pr_draft", model.PRCheck{State: "OPEN", IsDraft: true, Checks: "pending", Mergeable: "MERGEABLE", Running: true}},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			gh, args := stubGH(t, tc.fixture)
			got, err := gh.Check(t.Context(), prURL)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Check = %+v, want %+v", got, tc.want)
			}
			b, _ := os.ReadFile(args)
			want := "pr view " + prURL + " --json number,title,state,isDraft,mergeable,mergeStateStatus,statusCheckRollup,headRefOid,baseRefName,additions,deletions,changedFiles,author\n"
			if string(b) != want {
				t.Errorf("args = %q, want %q", b, want)
			}
		})
	}
}

func TestStubCheck(t *testing.T) {
	t.Parallel()
	var gh agent.StubGitHub
	url := func(n string) string { return "https://github.com/o/r/pull/" + n }
	cases := []struct {
		n    string
		want model.PRCheck
	}{
		{"11", model.PRCheck{State: "OPEN", Checks: "passing", Mergeable: "MERGEABLE"}},
		{"20", model.PRCheck{State: "OPEN", Checks: "passing", Mergeable: "MERGEABLE"}},
		{"2", model.PRCheck{State: "OPEN", Checks: "failing", Mergeable: "MERGEABLE"}},
		{"3", model.PRCheck{State: "OPEN", Checks: "pending", Mergeable: "UNKNOWN"}},
		{"4", model.PRCheck{State: "OPEN", IsDraft: true, Checks: "pending", Mergeable: "CONFLICTING"}},
		{"5", model.PRCheck{State: "OPEN", Checks: "none", Mergeable: "CONFLICTING"}},
		{"6", model.PRCheck{State: "MERGED", Checks: "passing", Mergeable: "MERGEABLE"}},
		{"7", model.PRCheck{State: "CLOSED", Checks: "passing", Mergeable: "MERGEABLE"}},
	}
	for _, tc := range cases {
		got, err := gh.Check(t.Context(), url(tc.n))
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Check(%s) = %+v, %v; want %+v", tc.n, got, err, tc.want)
		}
	}
	if _, err := gh.Check(t.Context(), url("8")); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Errorf("Check(8) err = %v, want a non-NotFound error", err)
	}
	if _, err := gh.Check(t.Context(), url("9")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Check(9) err = %v, want ErrNotFound", err)
	}
	if _, err := gh.View(t.Context(), url("1")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("View err = %v", err)
	}
	if err := gh.Merge(t.Context(), url("1"), "merge"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Merge err = %v", err)
	}
}

func TestCheckReadsHeadAndFailedRuns(t *testing.T) {
	t.Parallel()
	gh, args := stubGH(t, "pr_failing_actions")
	c, err := gh.Check(t.Context(), prURL)
	if err != nil {
		t.Fatal(err)
	}
	if c.HeadSHA != "abc123" || c.BaseRef != "main" {
		t.Errorf("head %q base %q", c.HeadSHA, c.BaseRef)
	}
	if !slices.Equal(c.FailedRuns, []int64{11, 12}) {
		t.Errorf("FailedRuns = %v", c.FailedRuns)
	}
	b, _ := os.ReadFile(args)
	if !strings.Contains(string(b), "headRefOid,baseRefName") {
		t.Errorf("args = %q", b)
	}
}

func TestCheckUsesLatestAttempt(t *testing.T) {
	t.Parallel()
	gh, _ := stubGH(t, "pr_rerun_success")
	c, err := gh.Check(t.Context(), prURL)
	if err != nil {
		t.Fatal(err)
	}
	if c.Checks != model.PRChecksPassing || c.Running || len(c.FailedRuns) != 0 {
		t.Errorf("after rerun success: Checks %q Running %v FailedRuns %v", c.Checks, c.Running, c.FailedRuns)
	}
	gh, _ = stubGH(t, "pr_rerun_failing")
	c, err = gh.Check(t.Context(), prURL)
	if err != nil {
		t.Fatal(err)
	}
	// Run 11 succeeded in the newest attempt of its check, so only 9 and 12 fail.
	if c.Checks != model.PRChecksFailing || !slices.Equal(c.FailedRuns, []int64{9, 12}) {
		t.Errorf("after rerun failure: Checks %q FailedRuns %v", c.Checks, c.FailedRuns)
	}
}

func TestRerunCallsGhPerRun(t *testing.T) {
	t.Parallel()
	gh, args := stubGH(t, "pr_failing_actions")
	if err := gh.Rerun(t.Context(), prURL, []int64{11, 12}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(args)
	want := "run rerun 11 --failed -R o/r\nrun rerun 12 --failed -R o/r\n"
	if string(b) != want {
		t.Errorf("args = %q, want %q", b, want)
	}
}

func TestViewReadsDiffSize(t *testing.T) {
	t.Parallel()
	gh, _ := stubGH(t, "pr_success")
	got, err := gh.View(t.Context(), prURL)
	if err != nil {
		t.Fatal(err)
	}
	if want := (model.DiffSize{Files: 2, Lines: 15}); got.Size != want {
		t.Errorf("Size = %+v, want %+v", got.Size, want)
	}
}

func TestMergeHeadMatchesHeadCommit(t *testing.T) {
	t.Parallel()
	gh, args := stubGH(t, "pr_success")
	hm, ok := gh.(agent.HeadMerger)
	if !ok {
		t.Fatal("gh client cannot merge at a head")
	}
	if err := hm.MergeHead(t.Context(), prURL, "squash", "abc123"); err != nil {
		t.Fatal(err)
	}
	if err := hm.MergeHead(t.Context(), prURL, "--admin", "abc123"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("MergeHead(--admin) = %v, want ErrInvalid", err)
	}
	b, _ := os.ReadFile(args)
	if got := string(b); got != "pr merge "+prURL+" --squash --match-head-commit abc123\n" {
		t.Errorf("args = %q", got)
	}
}

func TestMergeCommitReadsOID(t *testing.T) {
	t.Parallel()
	gh, args := stubGH(t, "pr_merge_commit")
	got, err := gh.(agent.PRMergeCommit).MergeCommit(t.Context(), prURL)
	if err != nil || got != "0123456789abcdef0123456789abcdef01234567" {
		t.Errorf("MergeCommit = %q, %v", got, err)
	}
	if b, _ := os.ReadFile(args); string(b) != "pr view "+prURL+" --json mergeCommit\n" {
		t.Errorf("args = %q", b)
	}
	// An open pull request has no merge commit yet.
	gh, _ = stubGH(t, "pr_success")
	if got, err := gh.(agent.PRMergeCommit).MergeCommit(t.Context(), prURL); err != nil || got != "" {
		t.Errorf("MergeCommit of an open PR = %q, %v", got, err)
	}
}

func TestViewReadsAuthorAndOwner(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, fixture string
		env           []string
		author, owner string
	}{
		{"owner", "pr_authored", nil, "Owner", "owner"},
		{"bot", "pr_bot", []string{"GH_USER=owner"}, "app/dependabot", "owner"},
		// gh could not say who is signed in: Owner stays empty so gate 9 stops.
		{"owner unknown", "pr_bot", []string{"GH_USER_FAIL=1"}, "app/dependabot", ""},
		// No author in the output: nothing to compare, and no extra gh call.
		{"no author", "pr_success", nil, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ghPath, _ := filepath.Abs("testdata/gh")
			fx, _ := filepath.Abs(filepath.Join("testdata", tc.fixture+".json"))
			args := filepath.Join(t.TempDir(), "args")
			gh := agent.NewGH(ghPath, append([]string{"GH_FIXTURE=" + fx, "GH_ARGS_FILE=" + args}, tc.env...))
			got, err := gh.View(t.Context(), prURL)
			if err != nil {
				t.Fatal(err)
			}
			if got.Author != tc.author || got.Owner != tc.owner {
				t.Errorf("author, owner = %q, %q; want %q, %q", got.Author, got.Owner, tc.author, tc.owner)
			}
		})
	}
}

func TestOwnerLookedUpOnce(t *testing.T) {
	t.Parallel()
	ghPath, _ := filepath.Abs("testdata/gh")
	fx, _ := filepath.Abs("testdata/pr_authored.json")
	args := filepath.Join(t.TempDir(), "args")
	gh := agent.NewGH(ghPath, []string{"GH_FIXTURE=" + fx, "GH_ARGS_FILE=" + args})
	for range 3 {
		if _, err := gh.View(t.Context(), prURL); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(args)
	if n := strings.Count(string(b), "api user"); n != 1 {
		t.Errorf("api user ran %d times, want 1", n)
	}
}
