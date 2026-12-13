package agent_test

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
)

func setAutoMerge(t *testing.T, e *finishEnv, mode string) {
	t.Helper()
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{AutoMerge: &mode}); err != nil {
		t.Fatal(err)
	}
}

// firstCandidate returns the candidate of session a.
func firstCandidate(t *testing.T, e *finishEnv) agent.PRStatus {
	t.Helper()
	got, err := e.m.FinishCandidates(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 {
		t.Fatal("no candidates")
	}
	return got[0]
}

func TestAutoMergeOffAddsNothing(t *testing.T) {
	e, lg := newLocalEnv(t)
	lg.files = map[string][]string{e.a.Branch: {"docs/a.md"}}
	if c := firstCandidate(t, e); c.AutoMerge != nil {
		t.Errorf("AutoMerge = %+v, want nil while auto_merge is off", c.AutoMerge)
	}
}

func TestLocalMergeAutoMergeGates(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// setup prepares the fake for branch a.
		setup     func(t *testing.T, e *finishEnv, lg *fakeLocalGit)
		gate      int
		reason    string
		mergeable bool
	}{
		{"passes", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{"docs/a.md", "internal/x_test.go"}
			lg.sizes[e.a.Branch] = model.DiffSize{Files: 2, Lines: 500}
		}, 0, agent.ReasonAutoMergeGatesPassed, true},
		{"code change", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{"internal/x.go", "internal/x_test.go"}
		}, agent.GateScope, "Scope: code change", true},
		{"no changes", func(*testing.T, *finishEnv, *fakeLocalGit) {}, agent.GateScope, "Scope: no changes", true},
		{"files unknown", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.filesErr[e.a.Branch] = errors.New("bad revision")
		}, agent.GateScope, "Scope: Could not check: bad revision", false},
		{"instruction file", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{"AGENTS.md", "docs/a.md"}
		}, agent.GateInstructionFiles, "Instruction files: AGENTS.md", true},
		{"many instruction files", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			paths := []string{"docs/rules/**"}
			if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{InstructionPaths: &paths}); err != nil {
				t.Fatal(err)
			}
			lg.files[e.a.Branch] = []string{"docs/a.md", "docs/rules/1.md", "docs/rules/2.md", "docs/rules/3.md", "docs/rules/4.md"}
		}, agent.GateInstructionFiles, "Instruction files: docs/rules/1.md, docs/rules/2.md, docs/rules/3.md and 1 more", true},
		{"not mergeable", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{"docs/a.md"}
			lg.reasons[e.a.Branch] = agent.ReasonDirtyMain
		}, agent.GateMergeable, "Mergeable: " + agent.ReasonDirtyMain, false},
		{"too many files", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{"docs/a.md"}
			lg.sizes[e.a.Branch] = model.DiffSize{Files: 21, Lines: 40}
		}, agent.GateSize, "Size: 21 files (limit 20)", true},
		{"too many lines", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{"docs/a.md"}
			lg.sizes[e.a.Branch] = model.DiffSize{Files: 1, Lines: 501}
		}, agent.GateSize, "Size: 501 lines (limit 500)", true},
		{"too many files and lines", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{"docs/a.md"}
			lg.sizes[e.a.Branch] = model.DiffSize{Files: 21, Lines: 501}
		}, agent.GateSize, "Size: 21 files (limit 20), 501 lines (limit 500)", true},
		{"instruction file counted as code", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{".claude/settings.json", "docs/a.md"}
		}, agent.GateInstructionFiles, "Instruction files: .claude/settings.json", true},
		{"only instruction files", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{".claude/settings.json"}
		}, agent.GateInstructionFiles, "Instruction files: .claude/settings.json", true},
		{"instruction file next to code", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{".claude/settings.json", "main.go"}
		}, agent.GateScope, "Scope: code change", true},
		{"branch gone", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.filesErr[e.a.Branch] = errors.New("bad revision")
			lg.reasons[e.a.Branch] = agent.ReasonNoBranch
		}, agent.GateMergeable, "Mergeable: " + agent.ReasonNoBranch, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, lg := newLocalEnv(t)
			lg.files, lg.filesErr, lg.sizes = map[string][]string{}, map[string]error{}, map[string]model.DiffSize{}
			setAutoMerge(t, e, model.AutoMergeDocsTests)
			tc.setup(t, e, lg)
			c := firstCandidate(t, e)
			if c.AutoMerge == nil || c.AutoMerge.Gate != tc.gate || c.AutoMerge.Reason != tc.reason {
				t.Errorf("AutoMerge = %+v, want gate %d %q", c.AutoMerge, tc.gate, tc.reason)
			}
			// The evaluation leaves what the owner can merge alone.
			if c.Mergeable != tc.mergeable {
				t.Errorf("Mergeable = %v, want %v (reason %q)", c.Mergeable, tc.mergeable, c.Reason)
			}
		})
	}
}

func TestLocalMergeAutoMergeWaitsForPrerequisite(t *testing.T) {
	e, lg := newLocalEnv(t)
	lg.files = map[string][]string{e.a.Branch: {"docs/a.md"}}
	setAutoMerge(t, e, model.AutoMergeDocsTests)
	ctx := t.Context()
	if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "prerequisite"}); err != nil {
		t.Fatal(err)
	}
	pre := mustID(t, "MOD-2")
	if err := e.st.LinkTasks(ctx, "tester", pre, e.id, "blocks"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.RecordBranch(ctx, "tester", pre, model.RecordBranchInput{Branch: "prereq"}); err != nil {
		t.Fatal(err)
	}
	c := firstCandidate(t, e)
	if c.AutoMerge == nil || c.AutoMerge.Gate != agent.GateOrder || c.AutoMerge.Reason != "Order: Merge MOD-2 first" {
		t.Errorf("AutoMerge = %+v", c.AutoMerge)
	}
	if c.Reason != "Merge MOD-2 first" || c.Mergeable {
		t.Errorf("candidate = %+v, want the existing prerequisite reason", c)
	}
}

func TestPullRequestAutoMergeGates(t *testing.T) {
	e := newFinishEnv(t)
	setAutoMerge(t, e, model.AutoMergeDocsTests)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, e.b.Branch, "")
	e.link(t, 3, "", e.a.ID)
	e.link(t, 4, "", e.a.ID)
	small := open(1, true)
	small.Size = model.DiffSize{Files: 1, Lines: 10}
	e.gh.set(1, small)
	e.gh.set(2, open(2, true))
	failing := open(3, false)
	e.gh.set(3, failing)
	big := open(4, true)
	big.Size = model.DiffSize{Files: 3, Lines: 900}
	e.gh.set(4, big)
	e.gh.files = map[string][]string{
		prURLOf(1): {"docs/a.md"},
		prURLOf(2): {"main.go"},
		prURLOf(3): {"docs/b.md"},
		prURLOf(4): {"web/e2e/x.spec.ts"},
	}

	got, err := e.m.FinishCandidates(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		gate      int
		reason    string
		mergeable bool
	}{
		{0, agent.ReasonAutoMergeGatesPassed, true},
		{agent.GateScope, "Scope: code change", true},
		{agent.GateMergeable, "Mergeable: " + agent.ReasonChecksFailing, false},
		{agent.GateSize, "Size: 900 lines (limit 500)", true},
	}
	if len(got) != len(want) {
		t.Fatalf("candidates = %+v", got)
	}
	for i, w := range want {
		c := got[i]
		if c.AutoMerge == nil || c.AutoMerge.Gate != w.gate || c.AutoMerge.Reason != w.reason || c.Mergeable != w.mergeable {
			t.Errorf("%s: AutoMerge = %+v, mergeable %v; want gate %d %q, mergeable %v", c.URL, c.AutoMerge, c.Mergeable, w.gate, w.reason, w.mergeable)
		}
	}
	// A candidate the owner cannot merge still lists no instruction files, as before.
	if len(got[2].InstructionFiles) != 0 {
		t.Errorf("InstructionFiles of the failing PR = %v", got[2].InstructionFiles)
	}
}

func TestPullRequestAutoMergeUncheckedAndPrerequisite(t *testing.T) {
	e := newFinishEnv(t)
	setAutoMerge(t, e, model.AutoMergeDocsTests)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.viewErr[prURLOf(2)] = errors.New("gh: timeout")
	e.gh.filesErr = map[string]error{prURLOf(1): errors.New("gh: rate limited")}

	got, err := e.m.FinishCandidates(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if c := got[0]; c.AutoMerge == nil || c.AutoMerge.Reason != "Scope: Could not check: gh: rate limited" || c.Mergeable {
		t.Errorf("files failing: %+v, AutoMerge %+v", c, c.AutoMerge)
	}
	if c := got[1]; c.AutoMerge == nil || c.AutoMerge.Reason != "Mergeable: Could not check: gh: timeout" {
		t.Errorf("unchecked: AutoMerge %+v", c.AutoMerge)
	}

	// A prerequisite holds back only the auto-merge of a pull request.
	e.gh.filesErr = nil
	e.gh.files = map[string][]string{prURLOf(1): {"docs/a.md"}}
	ctx := t.Context()
	if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "prerequisite"}); err != nil {
		t.Fatal(err)
	}
	pre := mustID(t, "MOD-2")
	if err := e.st.LinkTasks(ctx, "tester", pre, e.id, "blocks"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.RecordBranch(ctx, "tester", pre, model.RecordBranchInput{Branch: "prereq"}); err != nil {
		t.Fatal(err)
	}
	got, err = e.m.FinishCandidates(ctx, e.id)
	if err != nil {
		t.Fatal(err)
	}
	if c := got[0]; c.AutoMerge == nil || c.AutoMerge.Reason != "Order: Merge MOD-2 first" || !c.Mergeable {
		t.Errorf("prerequisite: %+v, AutoMerge %+v", c, c.AutoMerge)
	}
}

// Gate 9: only a pull request the owner created can be auto-merged. The
// other gates all hold for these candidates.
func TestPullRequestAutoMergeAuthorGate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, author, owner string
		gate                int
		reason              string
	}{
		{"owner", "owner", "owner", 0, agent.ReasonAutoMergeGatesPassed},
		{"owner with other case", "Owner", "owner", 0, agent.ReasonAutoMergeGatesPassed},
		{"contributor", "alice", "owner", agent.GateAuthor, "Author: alice is not the owner"},
		{"bot", "app/dependabot", "owner", agent.GateAuthor, "Author: app/dependabot is not the owner"},
		{"author unknown", "", "owner", agent.GateAuthor, "Author: could not read the author of the pull request"},
		{"owner unknown", "alice", "", agent.GateAuthor, "Author: could not tell who the owner is (alice created it)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newFinishEnv(t)
			setAutoMerge(t, e, model.AutoMergeDocsTests)
			e.link(t, 1, "", e.a.ID)
			s := open(1, true)
			s.Author, s.Owner = tc.author, tc.owner
			e.gh.set(1, s)
			e.gh.files = map[string][]string{prURLOf(1): {"docs/a.md"}}
			got, err := e.m.FinishCandidates(t.Context(), e.id)
			if err != nil || len(got) != 1 {
				t.Fatalf("candidates = %+v, %v", got, err)
			}
			c := got[0]
			if c.AutoMerge == nil || c.AutoMerge.Gate != tc.gate || c.AutoMerge.Reason != tc.reason {
				t.Errorf("AutoMerge = %+v, want gate %d %q", c.AutoMerge, tc.gate, tc.reason)
			}
			// The owner's own click stays possible whoever wrote the pull request.
			if !c.Mergeable {
				t.Errorf("Mergeable = false (%q), the owner may still merge it", c.Reason)
			}
		})
	}
}

// The author gate is evaluated before the scope gate, so a code change from
// someone else reports the author.
func TestAuthorGateComesBeforeScope(t *testing.T) {
	e := newFinishEnv(t)
	setAutoMerge(t, e, model.AutoMergeDocsTests)
	e.link(t, 1, "", e.a.ID)
	s := open(1, true)
	s.Author = "alice"
	e.gh.set(1, s)
	e.gh.files = map[string][]string{prURLOf(1): {"main.go"}}
	got, err := e.m.FinishCandidates(t.Context(), e.id)
	if err != nil || len(got) != 1 {
		t.Fatalf("candidates = %+v, %v", got, err)
	}
	if ev := got[0].AutoMerge; ev == nil || ev.Gate != agent.GateAuthor {
		t.Errorf("AutoMerge = %+v", ev)
	}
}
