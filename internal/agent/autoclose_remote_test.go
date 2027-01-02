package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

// mergedOnRunner is a session on a runner whose branch changed file, passed its
// verification, was merged into main there and is recorded as done.
func mergedOnRunner(t *testing.T, file string) (r *remoteRig, m *Manager, h *fakeHosts, a model.AgentSession, stop func()) {
	t.Helper()
	r, m, h, a, stop = runningSession(t, false)
	r.st.SetGitSource(m.GitSource)
	integration, on := model.IntegrationLocalMerge, true
	_, err := r.st.UpdateProject(t.Context(), "test", "RUN", model.UpdateProjectInput{Integration: &integration, AutoCloseMerged: &on})
	r.must(err)

	for _, kv := range [][2]string{{"user.name", "t"}, {"user.email", "t@example.com"}, {"commit.gpgsign", "false"}} {
		gitIn(t, r.repo, "config", kv[0], kv[1])
	}
	r.must(os.WriteFile(filepath.Join(a.WorktreePath, file), []byte("x\n"), 0o644))
	gitIn(t, a.WorktreePath, "add", ".")
	gitIn(t, a.WorktreePath, "commit", "-q", "-m", "change")
	head := gitIn(t, a.WorktreePath, "rev-parse", "HEAD")
	gitIn(t, r.repo, "merge", "-q", "--no-ff", "-m", "merge", a.Branch)

	idle := model.AgentIdle
	r.must(r.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &idle}))
	for _, body := range []string{"Verification: pass " + head, "Completion: done"} {
		_, err := r.st.AddComment(t.Context(), model.RefineActor, run1(), model.CreateCommentInput{Body: body})
		r.must(err)
	}
	return r, m, h, a, stop
}

func TestAutoCloseLocalMergeOnARunner(t *testing.T) {
	t.Parallel()
	r, m, h, a, _ := mergedOnRunner(t, "main.go")
	closed, err := m.AutoCloseTask(t.Context(), run1())
	r.must(err)
	if !closed {
		res, err := m.AutoClose(t.Context(), run1())
		t.Fatalf("not closed: %+v, %v", res, err)
	}
	if got := r.task().StatusCategory; got != model.CategoryDone {
		t.Errorf("status = %s, want done", got)
	}
	if n, body := r.comments(closedComment); n != 1 || !strings.Contains(body, "`"+a.Branch+"`: merged at ") {
		t.Errorf("%d records, the last is %q", n, body)
	}
	r.wantCleaned(h, a)
}

func TestAutoCloseKeepsLocalMergeOnARunner(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		file, want string
		before     func(r *remoteRig, stop func())
	}{
		"instruction file": {"CLAUDE.md", "changes agent instructions", func(*remoteRig, func()) {}},
		"files that cannot be read": {"main.go", "could not read the changed files", func(r *remoteRig, _ func()) {
			r.exec.Git = struct{ LocalGit }{GitMerger{}}
		}},
		"older runner": {"main.go", "Runner studio needs a newer milepost", func(r *remoteRig, _ func()) {
			// The last protocol without the files of a merge. The server gives such
			// a runner no jobs at all, so an earlier step may say it.
			r.beatAs(model.RunnerJobKinds[model.RunnerJobGitReadMergeFiles].MinProtocol - 1)
		}},
		"runner away": {"main.go", "studio", func(r *remoteRig, stop func()) { r.away(stop) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, m, _, _, stop := mergedOnRunner(t, tc.file)
			tc.before(r, stop)
			res, err := m.AutoClose(t.Context(), run1())
			r.must(err)
			if res.Close || !strings.Contains(strings.Join(res.Reasons, "\n"), tc.want) {
				t.Errorf("evaluation = %+v, want a reason with %q", res, tc.want)
			}
			if closed, err := m.AutoCloseTask(t.Context(), run1()); closed || err != nil {
				t.Errorf("closed = %v, %v", closed, err)
			}
			if got := r.task().StatusCategory; got != model.CategoryInProgress {
				t.Errorf("status = %s, want in progress", got)
			}
		})
	}
}
