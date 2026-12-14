package agent_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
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
	waitFor(t, "resumed reply", func() bool { return e.hasEvent(t, a.ID, "Resumed "+a.ConversationID) })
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

// A previous host can leave events in its spool that the server does not have.
// The seq of host/worktree must come after them, or the next host would drop
// the spooled event with the same seq as already sent.
func TestResumeRecreatedWorktreeNumbersAfterSpool(t *testing.T) {
	logDir := t.TempDir()
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.LogDir = logDir }, hostSpawner(t))
	a := startStopped(t, e)
	var stored int64
	evs, err := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		stored = max(stored, ev.Seq)
	}
	spooled := stored + 3
	var lines []string
	for seq := stored + 1; seq <= spooled; seq++ {
		b, _ := json.Marshal(model.AgentEvent{SessionID: a.ID, Seq: seq, Source: "claude", Type: "assistant", Payload: json.RawMessage(`{}`)})
		lines = append(lines, string(b))
	}
	// The last line is cut, as a killed host leaves it.
	lines = append(lines, `{"seq":99,"sou`)
	if err := os.WriteFile(filepath.Join(logDir, a.ID+".jsonl"), []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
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
	evs, err = e.st.AgentEvents(t.Context(), a.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range evs {
		if ev.Type == "host/worktree" {
			found = true
			if ev.Seq <= spooled {
				t.Errorf("host/worktree seq = %d, want after the spool's %d", ev.Seq, spooled)
			}
		}
	}
	if !found {
		t.Error("no host/worktree event")
	}
}

func TestSpoolMaxSeq(t *testing.T) {
	logDir := t.TempDir()
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) { c.LogDir = logDir }, nil)
	if got := e.m.SpoolMaxSeq("none"); got != 0 {
		t.Errorf("no spool = %d, want 0", got)
	}
	body := "{\"seq\":2}\nnot json\n{\"seq\":7}\n{\"seq\":4}\n{\"seq\":9,\"so"
	if err := os.WriteFile(filepath.Join(logDir, "S1.jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := e.m.SpoolMaxSeq("S1"); got != 7 {
		t.Errorf("SpoolMaxSeq = %d, want 7", got)
	}
	if got := e.m.SpoolMaxSeq("../S1"); got != 0 {
		t.Errorf("path-like ID = %d, want 0", got)
	}
}

// A finished session's worktree path can hold a directory that is no
// worktree: hooks of the agent wrote into it after Merge and finish removed
// it. Continuing must recreate the worktree there, on a branch Merge knows,
// and tell the agent where it works.
func TestResumeFinishedOverStrayDirectory(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	if err := (agent.Worktrees{Root: e.root}).Remove(t.Context(), e.repo, a.WorktreePath, a.Branch, false); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(a.WorktreePath, ".remember"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.WorktreePath, ".remember", "now.md"), []byte("memo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	if _, err := e.st.RecordAgentFinish(t.Context(), "tester", id, "done", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Send(t.Context(), a.ID, "follow up", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed reply", func() bool { return e.hasEvent(t, a.ID, "Resumed "+a.ConversationID) })
	got, err := e.st.GetAgentSession(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WorktreePath != a.WorktreePath || got.Branch != a.Branch+"-2" {
		t.Errorf("session worktree = %s on %s, want %s on %s-2", got.WorktreePath, got.Branch, a.WorktreePath, a.Branch)
	}
	if _, err := os.Stat(filepath.Join(a.WorktreePath, ".git")); err != nil {
		t.Errorf("no worktree at the path: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(a.WorktreePath, ".remember", "now.md")); err != nil || string(b) != "memo\n" {
		t.Errorf("stray file in the worktree = %q, %v", b, err)
	}
	if !e.hasEvent(t, a.ID, `"branch":"`+a.Branch+`-2"`) {
		t.Error("no host/worktree event for the recreate")
	}
	note := agent.RecreatedWorktreeNote(a.WorktreePath, a.Branch+"-2")
	waitFor(t, "the note in the agent's input", func() bool {
		return e.hasEvent(t, a.ID, strings.TrimSuffix(note[:60], "\n"))
	})
	evs, err := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Source == "owner" && strings.Contains(string(ev.Payload), "milepost recreated") {
			t.Errorf("the owner event holds the note: %s", ev.Payload)
		}
	}
}
