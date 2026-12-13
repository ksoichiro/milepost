package agent_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
)

// newCIEnv is a pull request project whose gate 7 reads GitHub CI. The check
// command would fail if it ever ran, so a pass proves it did not. The pull
// request changes a test file, so it is not a documentation-only change.
func newCIEnv(t *testing.T, checks string) *finishEnv {
	t.Helper()
	e, _ := newAutoMergeEnv(t, "exit 9")
	pr, ci, method := model.IntegrationPR, model.CheckSourceGitHubCI, model.MergeMethodSquash
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{Integration: &pr, MergeMethod: &method, AutoMergeCheckSource: &ci}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.LinkPullRequest(t.Context(), "tester", e.id, model.LinkPullRequestInput{URL: prURLOf(1), Branch: e.a.Branch, AgentID: e.a.ID}); err != nil {
		t.Fatal(err)
	}
	e.setCI(1, checks, strings.TrimSpace(gitIn(t, e.repo, "rev-parse", e.a.Branch)))
	e.gh.files = map[string][]string{prURLOf(1): {"internal/x_test.go"}}
	return e
}

// setCI makes GitHub report the pull request open with the given CI state at head.
func (e *finishEnv) setCI(n int, checks, head string) {
	s := open(int64(n), true)
	s.Checks, s.HeadSHA = checks, head
	e.gh.set(n, s)
}

func TestAutoMergeGitHubCIMergesWithoutRunningCommand(t *testing.T) {
	e := newCIEnv(t, model.PRChecksPassing)

	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeMerged {
		t.Fatalf("outcome = %+v", res)
	}
	if !slices.Equal(e.gh.merged, []string{prURLOf(1)}) {
		t.Errorf("merged = %v", e.gh.merged)
	}
	ch := e.task(t).Branches[0].Check
	head := e.gh.status[prURLOf(1)].HeadSHA
	if ch == nil || ch.Outcome != model.CheckPassed || ch.SHA != head || ch.Command != "" || ch.ExitCode != 0 || !strings.HasPrefix(ch.Reason, "GitHub CI") {
		t.Errorf("check = %+v, want passed for head %s by GitHub CI", ch, head)
	}
	got := e.commentsBy(t, agent.AutoMergeActor)
	if !slices.ContainsFunc(got, func(b string) bool { return strings.Contains(b, "GitHub CI passed") }) {
		t.Errorf("record comments = %q, want the GitHub CI evidence", got)
	}
}

func TestAutoMergeGitHubCIWaitsForCI(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, checks, reason string }{
		{"not run", model.PRChecksNone, "Checks: " + agent.ReasonCINotRun},
		{"running", model.PRChecksPending, "Checks: " + agent.ReasonCIPending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newCIEnv(t, tc.checks)
			c := firstCandidate(t, e)
			if c.AutoMerge == nil || c.AutoMerge.Gate != agent.GateChecks || c.AutoMerge.Reason != tc.reason {
				t.Fatalf("auto_merge = %+v, want gate 7 %q", c.AutoMerge, tc.reason)
			}
			// A wait is not a failure: no mark, no comment, nothing stored or merged.
			if res := e.autoMerge(t); res.Outcome != agent.AutoMergeSkipped || !strings.Contains(res.Reason, tc.reason) {
				t.Fatalf("outcome = %+v", res)
			}
			if a := e.attention(t); a != "" {
				t.Errorf("attention = %q", a)
			}
			if got := e.commentsBy(t, agent.AutoMergeActor); len(got) != 0 {
				t.Errorf("comments = %q", got)
			}
			if e.task(t).Branches[0].Check != nil || len(e.gh.merged) != 0 {
				t.Errorf("check = %+v, merged = %v", e.task(t).Branches[0].Check, e.gh.merged)
			}
			// CI finishes: the next evaluation merges.
			e.setCI(1, model.PRChecksPassing, e.gh.status[prURLOf(1)].HeadSHA)
			if res := e.autoMerge(t); res.Outcome != agent.AutoMergeMerged {
				t.Errorf("after CI passed: %+v", res)
			}
		})
	}
}

func TestAutoMergeGitHubCIFailingNeverMerges(t *testing.T) {
	e := newCIEnv(t, model.PRChecksFailing)
	// Gate 5 reads the same rollup and keeps the pull request.
	s := e.gh.status[prURLOf(1)]
	s.Mergeable, s.Reason = false, agent.ReasonChecksFailing
	e.gh.status[prURLOf(1)] = s
	if res := e.autoMerge(t); res.Outcome == agent.AutoMergeMerged || len(e.gh.merged) != 0 {
		t.Fatalf("outcome = %+v, merged %v", res, e.gh.merged)
	}
}

func TestAutoMergeGitHubCIResultBelongsToItsHead(t *testing.T) {
	e := newCIEnv(t, model.PRChecksPassing)
	if _, err := e.m.RunAutoMergeCheck(t.Context(), e.id, e.a.Branch); err != nil {
		t.Fatal(err)
	}
	if c := firstCandidate(t, e); c.AutoMerge == nil || c.AutoMerge.Reason != agent.ReasonAutoMergeReady {
		t.Fatalf("same head: %+v", c.AutoMerge)
	}
	// A push moved the head: the earlier result does not count for it.
	e.setCI(1, model.PRChecksPassing, strings.Repeat("a", 40))
	if c := firstCandidate(t, e); c.AutoMerge == nil || c.AutoMerge.Reason != agent.ReasonAutoMergeGatesPassed {
		t.Errorf("moved head: %+v", c.AutoMerge)
	}
}

func TestAutoMergeGitHubCIDocumentationOnlySkipsCI(t *testing.T) {
	e := newCIEnv(t, model.PRChecksNone)
	e.gh.files = map[string][]string{prURLOf(1): {"docs/a.md"}}
	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeMerged {
		t.Fatalf("outcome = %+v", res)
	}
	ch := e.task(t).Branches[0].Check
	if ch == nil || ch.Outcome != model.CheckSkipped || !strings.HasPrefix(ch.Reason, "GitHub CI") {
		t.Errorf("check = %+v", ch)
	}
}

func TestRunAutoMergeCheckGitHubCIRefuses(t *testing.T) {
	e := newCIEnv(t, model.PRChecksNone)
	// Called directly while CI has not run: nothing is stored.
	if _, err := e.m.RunAutoMergeCheck(t.Context(), e.id, e.a.Branch); err == nil || !strings.Contains(err.Error(), agent.ReasonCINotRun) {
		t.Fatalf("err = %v", err)
	}
	if e.task(t).Branches[0].Check != nil {
		t.Error("a result was stored for a CI that did not run")
	}
	// A failing CI is a stored failure for that head.
	e.setCI(1, model.PRChecksFailing, e.gh.status[prURLOf(1)].HeadSHA)
	res, err := e.m.RunAutoMergeCheck(t.Context(), e.id, e.a.Branch)
	if err != nil || res.Outcome != model.CheckFailed || res.Reason != agent.ReasonCIFailing || res.ExitCode != -1 {
		t.Errorf("failing: %+v, %v", res, err)
	}
}

func TestAutoMergeCommandSourceStillRunsCommandForPullRequests(t *testing.T) {
	e := newCIEnv(t, model.PRChecksPassing)
	cmd := model.CheckSourceCommand
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{AutoMergeCheckSource: &cmd}); err != nil {
		t.Fatal(err)
	}
	// "exit 9" fails: the default source ignores a passing CI.
	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeNeedsYou {
		t.Fatalf("outcome = %+v", res)
	}
}
