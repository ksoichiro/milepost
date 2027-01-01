package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
)

const agentActor = model.RefineActor

// newAutoCloseEnv is a project that closes finished tasks, with one stopped
// session. git is the real one, so what counts as merged is read from the
// repository.
func newAutoCloseEnv(t *testing.T, integration string) *finishEnv {
	t.Helper()
	return newAutoCloseEnvWith(t, integration, func(*agent.ManagerConfig) {})
}

func newAutoCloseEnvWith(t *testing.T, integration string, tune func(*agent.ManagerConfig)) *finishEnv {
	t.Helper()
	gh := &fakeGitHub{status: map[string]agent.PRStatus{}, viewErr: map[string]error{}, mergeErr: map[string]error{},
		heads: map[string]string{}, files: map[string][]string{}, filesErr: map[string]error{}, mergeCommit: "c0ffee"}
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.GitHub = gh; tune(c) }, hostSpawner(t))
	a := startStopped(t, e)
	id, _ := model.ParseDisplayID("MOD-1")
	// b is set because link reads both sessions.
	fe := &finishEnv{startEnv: e, gh: gh, a: a, b: a, id: id}
	on := true
	fe.project(t, model.UpdateProjectInput{Integration: &integration, AutoCloseMerged: &on})
	return fe
}

func (e *finishEnv) project(t *testing.T, in model.UpdateProjectInput) {
	t.Helper()
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", in); err != nil {
		t.Fatal(err)
	}
}

func (e *finishEnv) label(t *testing.T, name string) {
	t.Helper()
	if _, err := e.st.CreateLabel(t.Context(), "tester", "MOD", model.CreateLabelInput{Name: name}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.UpdateTask(t.Context(), "tester", e.id, model.UpdateTaskInput{AddLabels: []string{name}}); err != nil {
		t.Fatal(err)
	}
}

// write commits name on the session branch and returns the new head.
func (e *finishEnv) write(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(e.a.WorktreePath, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, e.a.WorktreePath, "add", ".")
	gitIn(t, e.a.WorktreePath, "commit", "-q", "-m", name)
	return strings.TrimSpace(gitIn(t, e.a.WorktreePath, "rev-parse", "HEAD"))
}

// mergeMain merges the session branch the way an agent does.
func (e *finishEnv) mergeMain(t *testing.T) {
	t.Helper()
	gitIn(t, e.repo, "merge", "-q", "--no-ff", "-m", "merge", e.a.Branch)
}

// mergedPR records pull request 1 of the session as merged at head.
func (e *finishEnv) mergedPR(t *testing.T, head string, files ...string) {
	t.Helper()
	e.link(t, 1, e.a.Branch, e.a.ID)
	e.gh.set(1, agent.PRStatus{State: "MERGED", HeadSHA: head})
	e.gh.files[prURLOf(1)] = files
}

func (e *finishEnv) evaluate(t *testing.T) *agent.AutoClose {
	t.Helper()
	res, err := e.m.AutoClose(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (e *finishEnv) autoClose(t *testing.T) bool {
	t.Helper()
	closed, err := e.m.AutoCloseTask(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	return closed
}

// wantClosed checks everything a close does, and returns its record comment.
func (e *finishEnv) wantClosed(t *testing.T) string {
	t.Helper()
	d := e.task(t)
	if d.StatusCategory != model.CategoryDone {
		t.Errorf("status = %s, want done", d.StatusCategory)
	}
	if got := e.state(t, e.a.ID); got != model.AgentFinished {
		t.Errorf("session = %s, want finished", got)
	}
	if _, err := os.Stat(e.a.WorktreePath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("worktree is still there: %v", err)
	}
	var records []string
	for _, b := range e.commentsBy(t, agent.AutoCloseActor) {
		if strings.HasPrefix(b, "Closed automatically: ") {
			records = append(records, b)
		}
	}
	if len(records) != 1 {
		t.Fatalf("records = %q, want one", records)
	}
	return records[0]
}

func TestAutoCloseTaskWithNothingToMerge(t *testing.T) {
	for _, integration := range []string{model.IntegrationPR, model.IntegrationLocalMerge} {
		t.Run(integration, func(t *testing.T) {
			e := newAutoCloseEnv(t, integration)
			e.comment(t, agentActor, "Looked into it.\n\nCompletion: done")
			if !e.autoClose(t) {
				t.Fatalf("not closed: %+v", e.evaluate(t))
			}
			got := e.wantClosed(t)
			for _, want := range []string{"- Nothing to merge: no branch or pull request holds work",
				"- Completion record: `Completion: done` by " + agentActor} {
				if !strings.Contains(got, want) {
					t.Errorf("record lacks %q:\n%s", want, got)
				}
			}
			if res := e.evaluate(t); res.Enabled || res.Close {
				t.Errorf("closed task = %+v", res)
			}
		})
	}
}

func TestAutoCloseLocalMerge(t *testing.T) {
	e := newAutoCloseEnv(t, model.IntegrationLocalMerge)
	head := e.write(t, "main.go")
	e.mergeMain(t)
	e.comment(t, agentActor, "Verification: pass "+head)
	e.comment(t, agentActor, "Completion: done")
	if !e.autoClose(t) {
		t.Fatalf("not closed: %+v", e.evaluate(t))
	}
	got := e.wantClosed(t)
	for _, want := range []string{"- `" + e.a.Branch + "`: merged at " + head[:7], ", code, `Verification: pass"} {
		if !strings.Contains(got, want) {
			t.Errorf("record lacks %q:\n%s", want, got)
		}
	}
}

func TestAutoClosePullRequest(t *testing.T) {
	e := newAutoCloseEnv(t, model.IntegrationPR)
	e.mergedPR(t, e.write(t, "docs/a.md"), "docs/a.md")
	e.comment(t, agentActor, "Completion: done")
	if !e.autoClose(t) {
		t.Fatalf("not closed: %+v", e.evaluate(t))
	}
	if got := e.wantClosed(t); !strings.Contains(got, "- "+prURLOf(1)+": merged at ") || !strings.Contains(got, ", docs\n") {
		t.Errorf("record = %s", got)
	}
}

// Everything that belongs to one condition keeps the task open, with its
// reason, and leaves no trace on the task.
func TestAutoCloseKeeps(t *testing.T) {
	t.Parallel()
	const pr, local = model.IntegrationPR, model.IntegrationLocalMerge
	done := func(t *testing.T, e *finishEnv) { t.Helper(); e.comment(t, agentActor, "Completion: done") }
	cases := []struct {
		name, integration, want string
		setup                   func(t *testing.T, e *finishEnv)
	}{
		{"waiting", pr, "the task is waiting", func(t *testing.T, e *finishEnv) {
			done(t, e)
			moveTo(t, e, model.CategoryWaiting)
		}},
		{"attention", pr, "waits for the owner: " + model.AttentionCIFailing, func(t *testing.T, e *finishEnv) {
			done(t, e)
			if err := e.st.SetAgentAttentionBy(t.Context(), "tester", e.a.ID, model.AttentionCIFailing, ""); err != nil {
				t.Fatal(err)
			}
		}},
		{"failed session", pr, "an agent session failed", func(t *testing.T, e *finishEnv) {
			done(t, e)
			failed := model.AgentFailed
			if err := e.st.UpdateAgentSession(t.Context(), e.a.ID, model.AgentSessionUpdate{State: &failed}); err != nil {
				t.Fatal(err)
			}
		}},
		{"open question", pr, "the description has open questions", func(t *testing.T, e *finishEnv) {
			body := "**[TBD: which one?]**"
			if _, err := e.st.UpdateTask(t.Context(), "tester", e.id, model.UpdateTaskInput{Body: &body}); err != nil {
				t.Fatal(err)
			}
			done(t, e)
		}},
		{"question to ask during the work", pr, "the description has questions to ask during the work", func(t *testing.T, e *finishEnv) {
			body := "**[Ask during work: which layout?]**"
			if _, err := e.st.UpdateTask(t.Context(), "tester", e.id, model.UpdateTaskInput{Body: &body}); err != nil {
				t.Fatal(err)
			}
			done(t, e)
		}},
		{"device check", pr, "label needs-device-check", func(t *testing.T, e *finishEnv) {
			e.label(t, "needs-device-check")
			done(t, e)
		}},
		{"no record", pr, "recorded no completion", func(*testing.T, *finishEnv) {}},
		{"record of someone else", pr, "recorded no completion", func(t *testing.T, e *finishEnv) {
			e.comment(t, "tester", "Completion: done")
		}},
		{"needs owner", pr, "asks for the owner: rotate the key", func(t *testing.T, e *finishEnv) {
			done(t, e)
			e.comment(t, agentActor, "Completion: needs-owner rotate the key")
		}},
		{"unclear record", pr, "asks for the owner: done, mostly", func(t *testing.T, e *finishEnv) {
			e.comment(t, agentActor, "Completion: done, mostly")
		}},
		{"owner wrote later", pr, "got a message after", func(t *testing.T, e *finishEnv) {
			done(t, e)
			resume(t, e)
		}},
		{"session started later", pr, "after its completion record", func(t *testing.T, e *finishEnv) {
			done(t, e)
			b, err := startTask(t, e.startEnv, agent.StartInput{Prompt: "second"})
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, "idle", func() bool { return e.state(t, b.ID) == model.AgentIdle })
		}},
		{"open pull request", pr, prURLOf(1) + " is open", func(t *testing.T, e *finishEnv) {
			e.write(t, "docs/a.md")
			e.link(t, 1, e.a.Branch, e.a.ID)
			e.gh.set(1, open(1, true))
			done(t, e)
		}},
		{"closed pull request", pr, "was closed without merging", func(t *testing.T, e *finishEnv) {
			e.link(t, 1, "", "")
			e.gh.set(1, agent.PRStatus{State: "CLOSED"})
			done(t, e)
		}},
		{"unreadable pull request", pr, "could not check it", func(t *testing.T, e *finishEnv) {
			e.link(t, 1, e.a.Branch, e.a.ID)
			e.gh.viewErr[prURLOf(1)] = errors.New("gh: offline")
			done(t, e)
		}},
		{"unknown merge commit", pr, "merge commit is unknown", func(t *testing.T, e *finishEnv) {
			e.mergedPR(t, e.write(t, "docs/a.md"), "docs/a.md")
			e.gh.mergeCommit = ""
			done(t, e)
		}},
		{"unmerged branch", local, "is not merged", func(t *testing.T, e *finishEnv) {
			e.write(t, "docs/a.md")
			done(t, e)
		}},
		{"commit after the merge", pr, "is not merged", func(t *testing.T, e *finishEnv) {
			e.mergedPR(t, e.write(t, "docs/a.md"), "docs/a.md")
			e.write(t, "docs/b.md")
			done(t, e)
		}},
		{"uncommitted file", pr, "not committed", func(t *testing.T, e *finishEnv) {
			if err := os.WriteFile(filepath.Join(e.a.WorktreePath, "note"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			done(t, e)
		}},
		{"verification failed", local, "verification failed", func(t *testing.T, e *finishEnv) {
			head := e.write(t, "docs/a.md")
			e.mergeMain(t)
			e.comment(t, agentActor, "Verification: fail "+head)
			done(t, e)
		}},
		{"verification skipped", local, "verification skipped", func(t *testing.T, e *finishEnv) {
			head := e.write(t, "docs/a.md")
			e.mergeMain(t)
			e.comment(t, agentActor, "Verification: skip "+head)
			done(t, e)
		}},
		{"code without verification", local, "changes code without a verification result", func(t *testing.T, e *finishEnv) {
			e.write(t, "main.go")
			e.mergeMain(t)
			done(t, e)
		}},
		{"instruction file", local, "changes agent instructions", func(t *testing.T, e *finishEnv) {
			head := e.write(t, "CLAUDE.md")
			e.mergeMain(t)
			e.comment(t, agentActor, "Verification: pass "+head)
			done(t, e)
		}},
		{"unknown files", pr, "could not read the changed files", func(t *testing.T, e *finishEnv) {
			e.mergedPR(t, e.write(t, "docs/a.md"))
			e.gh.filesErr[prURLOf(1)] = errors.New("gh: offline")
			done(t, e)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newAutoCloseEnv(t, tc.integration)
			tc.setup(t, e)
			before := e.task(t)
			res := e.evaluate(t)
			if !res.Enabled || res.Close || !slices.ContainsFunc(res.Reasons, func(r string) bool { return strings.Contains(r, tc.want) }) {
				t.Errorf("evaluation = %+v, want a reason with %q", res, tc.want)
			}
			if len(res.Reasons) != 1 {
				t.Errorf("reasons = %q, want one", res.Reasons)
			}
			if e.autoClose(t) {
				t.Error("closed")
			}
			after := e.task(t)
			if after.StatusCategory != before.StatusCategory || len(after.Comments) != len(before.Comments) {
				t.Errorf("the task changed: %s, %d comments", after.StatusCategory, len(after.Comments))
			}
		})
	}
}

// A change the owner merged by hand stays theirs to close.
func TestAutoCloseKeepsWhatTheOwnerMerged(t *testing.T) {
	e := newAutoCloseEnv(t, model.IntegrationLocalMerge)
	e.write(t, "docs/a.md")
	if _, err := e.m.Merge(t.Context(), "tester", e.id, []string{branchURL(e.a)}, ""); err != nil {
		t.Fatal(err)
	}
	e.comment(t, agentActor, "Completion: done")
	if res := e.evaluate(t); res.Close || !strings.Contains(strings.Join(res.Reasons, "\n"), "merged by the owner") {
		t.Errorf("evaluation = %+v", res)
	}
}

func TestAutoCloseOffReadsNothing(t *testing.T) {
	e := newAutoCloseEnv(t, model.IntegrationPR)
	off := false
	e.project(t, model.UpdateProjectInput{AutoCloseMerged: &off})
	e.comment(t, agentActor, "Completion: done")
	if res := e.evaluate(t); res.Enabled || res.Close || len(res.Reasons) != 0 {
		t.Errorf("evaluation = %+v", res)
	}
	if e.autoClose(t) {
		t.Error("closed with the setting off")
	}
}

func TestAutoCloseNeedsASession(t *testing.T) {
	e := newAutoCloseEnv(t, model.IntegrationPR)
	d, err := e.st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "by hand"})
	if err != nil {
		t.Fatal(err)
	}
	if e.id, err = model.ParseDisplayID(d.DisplayID); err != nil {
		t.Fatal(err)
	}
	if res := e.evaluate(t); res.Close || !slices.Contains(res.Reasons, "no agent session worked on the task") {
		t.Errorf("evaluation = %+v", res)
	}
}

// The record usually arrives before the turn ends, so the end of the turn
// closes the task without waiting for the sweep.
func TestAutoCloseWhenTheSessionBecomesIdle(t *testing.T) {
	e := newAutoCloseEnv(t, model.IntegrationPR)
	resume(t, e)
	go e.m.RunAutoMerger(t.Context(), time.Hour)
	time.Sleep(200 * time.Millisecond) // The first sweep finds no record.
	e.comment(t, agentActor, "Completion: done")
	evs, err := e.st.AgentEvents(t.Context(), e.a.ID, 0, 1000)
	if err != nil || len(evs) == 0 {
		t.Fatalf("events = %d, %v", len(evs), err)
	}
	// The host is live, so an event with a new number would take the place of
	// its next one. Uploading the end of the turn again is what it does after a
	// lost answer.
	ends := slices.DeleteFunc(evs, func(ev model.AgentEvent) bool { return !strings.HasPrefix(ev.Type, "result") })
	if len(ends) == 0 {
		t.Fatal("no end of a turn")
	}
	if _, err := e.m.AppendEvents(t.Context(), e.a.ID, ends); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "close", func() bool { return len(e.commentsBy(t, agent.AutoCloseActor)) > 1 })
	e.wantClosed(t)
}

// slowView holds the first View after it read the pull request.
type slowView struct {
	*fakeGitHub
	once          sync.Once
	read, release chan struct{}
}

func (g *slowView) View(ctx context.Context, u string) (agent.PRStatus, error) {
	s, err := g.fakeGitHub.View(ctx, u)
	g.once.Do(func() {
		close(g.read)
		<-g.release
	})
	return s, err
}

// What changes while an evaluation runs may be missed by it, and nothing else
// would look again before the next sweep.
func TestAutoCloseTriggerDuringAnEvaluation(t *testing.T) {
	gh := &slowView{read: make(chan struct{}), release: make(chan struct{})}
	e := newAutoCloseEnvWith(t, model.IntegrationPR, func(c *agent.ManagerConfig) {
		gh.fakeGitHub = c.GitHub.(*fakeGitHub)
		c.GitHub = gh
	})
	head := e.write(t, "docs/a.md")
	e.mergedPR(t, head, "docs/a.md")
	e.gh.set(1, agent.PRStatus{State: "OPEN", HeadSHA: head})
	e.comment(t, agentActor, "Completion: done")

	type result struct {
		closed bool
		err    error
	}
	first := make(chan result, 1)
	go func() {
		closed, err := e.m.AutoCloseTask(t.Context(), e.id)
		first <- result{closed, err}
	}()
	<-gh.read
	e.gh.mu.Lock()
	e.gh.set(1, agent.PRStatus{State: "MERGED", HeadSHA: head})
	e.gh.mu.Unlock()
	if e.autoClose(t) {
		t.Error("the second evaluation ran next to the first")
	}
	close(gh.release)
	if r := <-first; r.err != nil || !r.closed {
		t.Fatalf("closed = %v, %v, want the first evaluation to look again", r.closed, r.err)
	}
	e.wantClosed(t)
}

func TestAutoCloseSweepAndMergedPullRequest(t *testing.T) {
	for _, how := range []string{"sweep", "after auto-merge", "watcher"} {
		t.Run(how, func(t *testing.T) {
			e := newAutoCloseEnv(t, model.IntegrationPR)
			switch how {
			case "watcher":
				go e.m.RunAutoMerger(t.Context(), time.Hour)
				time.Sleep(200 * time.Millisecond)
				e.comment(t, agentActor, "Completion: done")
				e.m.AutoCloseSoon(e.task(t).ID)
			case "after auto-merge":
				setAutoMerge(t, e, model.AutoMergeDocsTests)
				fallthrough
			default:
				e.comment(t, agentActor, "Completion: done")
				go e.m.RunAutoMerger(t.Context(), time.Hour)
			}
			waitFor(t, "close", func() bool { return len(e.commentsBy(t, agent.AutoCloseActor)) > 1 })
			e.wantClosed(t)
		})
	}
}

// panicOnRemove makes a finish end with an error.
type panicOnRemove struct{ agent.Worktrees }

func (panicOnRemove) Remove(context.Context, string, string, string, bool) error {
	panic("remove")
}

func (panicOnRemove) RemoveMerged(context.Context, string, string, string, string) error {
	panic("remove")
}

// A close that fails asks the owner once instead of running again every sweep.
func TestAutoCloseFailureAsksOnce(t *testing.T) {
	e := newAutoCloseEnvWith(t, model.IntegrationPR, func(c *agent.ManagerConfig) {
		c.Worktrees = panicOnRemove{c.Worktrees.(agent.Worktrees)}
	})
	e.comment(t, agentActor, "Completion: done")
	if closed, err := e.m.AutoCloseTask(t.Context(), e.id); closed || err == nil {
		t.Fatalf("closed = %v, %v, want an error", closed, err)
	}
	if got := e.attention(t); got != model.AttentionAutoCloseFailed {
		t.Errorf("attention = %q", got)
	}
	if e.autoClose(t) {
		t.Error("closed on the second try")
	}
	if got := e.commentsBy(t, agent.AutoCloseActor); len(got) != 1 || !strings.HasPrefix(got[0], "Finish failed: ") {
		t.Errorf("comments = %q, want one with the failure", got)
	}
}
