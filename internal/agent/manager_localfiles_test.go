package agent_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/agent"
	"github.com/ksoichiro/fuda/internal/model"
)

// ignoreLocalFile makes the test repository ignore CLAUDE.local.md and puts
// one there, as an owner's private rules file.
func ignoreLocalFile(t *testing.T, e *startEnv) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.repo, ".gitignore"), []byte("CLAUDE.local.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", ".gitignore"}, {"commit", "-q", "-m", "ignore"}} {
		c := exec.Command("git", append([]string{"-C", e.repo}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(e.repo, "CLAUDE.local.md"), []byte("rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStartCopiesLocalFiles(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	ignoreLocalFile(t, e)
	a, err := startTask(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(a.WorktreePath, "CLAUDE.local.md"))
	if err != nil || string(b) != "rules\n" {
		t.Errorf("copied file = %q, %v", b, err)
	}
}

func TestStartRecordsWarningForSkippedFile(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	// Untracked but not git-ignored, so it must not be copied.
	if err := os.WriteFile(filepath.Join(e.repo, "notes.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []string{"notes.txt"}
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{AgentLocalFiles: &files}); err != nil {
		t.Fatal(err)
	}
	a, err := startTask(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	evs, err := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var warnSeq, initSeq int64
	n := 0
	for _, ev := range evs {
		switch ev.Type {
		case "host/warning":
			n++
			warnSeq = ev.Seq
			var p struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(ev.Payload, &p)
			if !strings.Contains(p.Message, "notes.txt") {
				t.Errorf("warning = %q", p.Message)
			}
		case "system/init":
			initSeq = ev.Seq
		}
	}
	if n != 1 || initSeq == 0 || warnSeq >= initSeq {
		t.Errorf("warnings = %d at seq %d, init at seq %d", n, warnSeq, initSeq)
	}
}

func TestResumeKeptWorktreeCopiesNothing(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	ignoreLocalFile(t, e)
	a := startStopped(t, e)
	copied := filepath.Join(a.WorktreePath, "CLAUDE.local.md")
	if err := os.Remove(copied); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	if _, err := e.st.RecordAgentFinish(t.Context(), "tester", id, "done", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Send(t.Context(), a.ID, "follow up", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed reply", func() bool { return e.hasEvent(t, a.ID, "Resumed "+a.ClaudeSessionID) })
	if _, err := os.Stat(copied); !os.IsNotExist(err) {
		t.Errorf("kept worktree got the file again: %v", err)
	}
}

func TestResumeRecreatedWorktreeCopies(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	ignoreLocalFile(t, e)
	a := startStopped(t, e)
	if err := (agent.Worktrees{Root: e.root}).Remove(t.Context(), e.repo, a.WorktreePath, a.Branch, false); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	if _, err := e.st.RecordAgentFinish(t.Context(), "tester", id, "done", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Send(t.Context(), a.ID, "follow up", nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(a.WorktreePath, "CLAUDE.local.md"))
	if err != nil || string(b) != "rules\n" {
		t.Errorf("recreated worktree file = %q, %v", b, err)
	}
}

func TestResumeRecreatedWorktreeSettingErrorWarns(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	if err := (agent.Worktrees{Root: e.root}).Remove(t.Context(), e.repo, a.WorktreePath, a.Branch, false); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	if _, err := e.st.RecordAgentFinish(t.Context(), "tester", id, "done", ""); err != nil {
		t.Fatal(err)
	}
	// Invalid JSON makes AgentSessionLocalFiles fail after the worktree exists.
	if _, err := e.st.DB().ExecContext(t.Context(), `UPDATE projects SET agent_local_files = 'not json'`); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Send(t.Context(), a.ID, "follow up", nil); err != nil {
		t.Fatalf("Send = %v, want the resume to succeed", err)
	}
	evs, err := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range evs {
		if ev.Type == "host/warning" && strings.Contains(string(ev.Payload), "could not read local files setting") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("host/warning events = %d, want 1", n)
	}
}
