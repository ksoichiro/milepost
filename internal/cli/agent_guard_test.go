package cli

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent/host"
)

// runGuard feeds a PreToolUse hook payload to `milepost agent guard` and returns
// the permission decision it prints ("" when it stays silent) and its reason.
func runGuard(t *testing.T, srv *httptest.Server, cwd, command string) (decision, reason string) {
	t.Helper()
	return runGuardWithToken(t, srv, cwd, command, "")
}

// runGuardWithToken runs the guard as an agent on a runner has it: with the
// file of its session token.
func runGuardWithToken(t *testing.T, srv *httptest.Server, cwd, command, tokenFile string) (decision, reason string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"tool_name":       "Bash",
		"cwd":             cwd,
		"hook_event_name": "PreToolUse",
		"turn_id":         "codex-turn",
		"model":           "codex",
		"tool_input":      map[string]any{"command": command},
	})
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"MILEPOST_URL", "MILEPOST_ACTOR", "MILEPOST_TOKEN", idguardEnv, instructionEnvAllow, externalPREnvAllow} {
		t.Setenv(k, "")
	}
	t.Setenv("MILEPOST_TOKEN_FILE", tokenFile)
	cmd := NewRootCmd()
	var out, errOut bytes.Buffer
	cmd.SetIn(bytes.NewReader(payload))
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"--url", srv.URL, "--actor", "test", "agent", "guard"})
	if err := execute(cmd); err != nil {
		t.Fatalf("guard must never fail: %v (stderr %q)", err, errOut.String())
	}
	if out.Len() == 0 {
		return "", ""
	}
	var res struct {
		Hook struct {
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("stdout %q: %v", out.String(), err)
	}
	return res.Hook.Decision, res.Hook.Reason
}

func guardRepo(t *testing.T) (*httptest.Server, string) {
	srv := newTestServer(t)
	repo := gitInit(t)
	agentProject(t, srv, repo, "")
	return srv, repo
}

func TestGuardIgnoresOtherCommands(t *testing.T) {
	srv, repo := guardRepo(t)
	gitRun(t, repo, "commit", "--allow-empty", "-m", "fix MOD-1")
	if d, _ := runGuard(t, srv, repo, "make ci"); d != "" {
		t.Errorf("decision = %q", d)
	}
	if d, _ := runGuard(t, srv, repo, "milepost comment add MOD-1 -m done"); d != "" {
		t.Errorf("decision = %q", d)
	}
}

func TestGuardPushCleanHistory(t *testing.T) {
	srv, repo := guardRepo(t)
	gitRun(t, repo, "commit", "--allow-empty", "-m", "feat: add thing")
	if d, r := runGuard(t, srv, repo, "git push"); d != "" {
		t.Errorf("decision = %q (%s)", d, r)
	}
}

func TestGuardPushCommitMessage(t *testing.T) {
	srv, repo := guardRepo(t)
	gitRun(t, repo, "commit", "--allow-empty", "-m", "fix: handle MOD-42")
	d, r := runGuard(t, srv, repo, "git push origin HEAD")
	if d != "deny" || !strings.Contains(r, "MOD-42") || !strings.Contains(r, "commit message") {
		t.Errorf("decision = %q, reason = %q", d, r)
	}
}

func TestGuardPushBranchName(t *testing.T) {
	srv, repo := guardRepo(t)
	gitRun(t, repo, "checkout", "-b", "feat/mod-7")
	d, r := runGuard(t, srv, repo, "git push")
	if d != "deny" || !strings.Contains(r, "branch name") {
		t.Errorf("decision = %q, reason = %q", d, r)
	}
}

func TestGuardPushAddedLines(t *testing.T) {
	srv, repo := guardRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "a.md"), []byte("see MOD-9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "add", "a.md")
	gitRun(t, repo, "commit", "-m", "docs: add a")
	d, r := runGuard(t, srv, repo, "git push")
	if d != "deny" || !strings.Contains(r, "a.md") {
		t.Errorf("decision = %q, reason = %q", d, r)
	}
}

func TestGuardPushIgnoresPublishedHistory(t *testing.T) {
	srv, repo := guardRepo(t)
	gitRun(t, repo, "commit", "--allow-empty", "-m", "old MOD-1")
	// Pretend the commit already reached a remote.
	gitRun(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitRun(t, repo, "commit", "--allow-empty", "-m", "new work")
	if d, r := runGuard(t, srv, repo, "git push"); d != "" {
		t.Errorf("decision = %q (%s)", d, r)
	}
}

func TestGuardPushRefspec(t *testing.T) {
	srv, repo := guardRepo(t)
	d, r := runGuard(t, srv, repo, "git push origin HEAD:refs/heads/mod-3")
	if d != "deny" || !strings.Contains(r, "MOD-3") && !strings.Contains(r, "mod-3") {
		t.Errorf("decision = %q, reason = %q", d, r)
	}
}

func TestGuardPRText(t *testing.T) {
	srv, repo := guardRepo(t)
	d, r := runGuard(t, srv, repo, `gh pr create --title "fix MOD-5" --body x`)
	if d != "deny" || !strings.Contains(r, "MOD-5") {
		t.Errorf("decision = %q, reason = %q", d, r)
	}
	if d, _ := runGuard(t, srv, repo, `gh pr create --title "fix" --body x`); d != "" {
		t.Errorf("clean PR denied: %q", d)
	}
}

func TestGuardPRBodyFile(t *testing.T) {
	srv, repo := guardRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".pr-body.local.md"), []byte("closes MOD-6\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, r := runGuard(t, srv, repo, "gh pr create --title fix --body-file .pr-body.local.md")
	if d != "deny" || !strings.Contains(r, "MOD-6") {
		t.Errorf("decision = %q, reason = %q", d, r)
	}
}

func TestGuardOtherProjectPrefixAllowed(t *testing.T) {
	srv, repo := guardRepo(t)
	gitRun(t, repo, "commit", "--allow-empty", "-m", "bump UTF-8 and CVE-2024-1 handling")
	if d, r := runGuard(t, srv, repo, "git push"); d != "" {
		t.Errorf("decision = %q (%s)", d, r)
	}
}

func TestGuardEscapeHatch(t *testing.T) {
	srv, repo := guardRepo(t)
	gitRun(t, repo, "commit", "--allow-empty", "-m", "fix MOD-42")
	if d, _ := runGuard(t, srv, repo, "MILEPOST_ALLOW_TASK_IDS=1 git push"); d != "" {
		t.Errorf("inline switch ignored: %q", d)
	}
}

func TestGuardFailsOpen(t *testing.T) {
	srv, repo := guardRepo(t)
	gitRun(t, repo, "commit", "--allow-empty", "-m", "fix MOD-42")
	if d, _ := runGuard(t, srv, t.TempDir(), "git push"); d != "" {
		t.Errorf("untracked directory denied: %q", d)
	}
	srv.Close()
	if d, _ := runGuard(t, srv, repo, "git push"); d != "" {
		t.Errorf("server down denied: %q", d)
	}
}

// Over a remote link the server is away now and then, and the guard must not be
// off for that time.
func TestGuardUsesTheProjectFactsWithoutAServer(t *testing.T) {
	srv := newTestServer(t)
	srv.Close()
	repo := instructionRepo(t, "RULES.md")
	gitRun(t, repo, "commit", "--allow-empty", "-m", "fix MOD-42")
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, repo, "worktree", "add", "-q", wt, "-b", "work")
	tokenFile, err := host.WriteTokenFile(t.TempDir(), "mpst_x", host.ProjectFacts{Prefix: "MOD", InstructionPaths: []string{"RULES.md"}, Worktree: wt})
	if err != nil {
		t.Fatal(err)
	}
	if d, r := runGuardWithToken(t, srv, wt, "git push", tokenFile); d != "deny" || !strings.Contains(r, "MOD-42") {
		t.Errorf("push: decision = %q (%s)", d, r)
	}
	if d, r := runGuardWithToken(t, srv, wt, "git merge --no-ff feat", tokenFile); d != "deny" || !strings.Contains(r, "RULES.md") {
		t.Errorf("merge: decision = %q (%s)", d, r)
	}
	other := gitInit(t)
	gitRun(t, other, "commit", "--allow-empty", "-m", "fix MOD-42")
	if d, r := runGuardWithToken(t, srv, other, "git push", tokenFile); d != "" {
		t.Errorf("another repository: decision = %q (%s)", d, r)
	}
}
