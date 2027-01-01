package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

// gitRun runs git in dir, isolated from the developer's git configuration.
func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	full := append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// gitInit creates a repository with one empty commit and returns its directory.
func gitInit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init")
	gitRun(t, dir, "commit", "--allow-empty", "-m", "init")
	return dir
}

// agentProject creates project MOD linked to repo, optionally with a refine language.
func agentProject(t *testing.T, srv *httptest.Server, repo, language string) {
	t.Helper()
	c := client.New(srv.URL, "test", "")
	in := model.CreateProjectInput{Prefix: "MOD", Name: "Module", RepoPath: &repo}
	if language != "" {
		in.RefineLanguage = &language
	}
	if _, err := c.CreateProject(t.Context(), in); err != nil {
		t.Fatal(err)
	}
}

func TestAgentContextMainCheckout(t *testing.T) {
	srv := newTestServer(t)
	repo := gitInit(t)
	agentProject(t, srv, repo, "")
	out, errOut, err := runCLIErr(t, srv, "agent", "context", "--dir", repo)
	if err != nil {
		t.Fatalf("err = %v (stderr %q)", err, errOut)
	}
	if !strings.Contains(out, "project MOD (Module)") {
		t.Errorf("stdout = %q", out)
	}
	if !strings.Contains(out, "related_to") {
		t.Errorf("stdout lacks the derived-task linking line: %q", out)
	}
	if !strings.Contains(out, "category todo") || !strings.Contains(out, "TBD") || !strings.Contains(out, "Ask during work") {
		t.Errorf("stdout lacks the task status guidance: %q", out)
	}
}

func TestAgentContextWorktree(t *testing.T) {
	srv := newTestServer(t)
	repo := gitInit(t)
	agentProject(t, srv, repo, "")
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, repo, "worktree", "add", wt)
	out, _, err := runCLIErr(t, srv, "agent", "context", "--dir", wt)
	if err != nil || !strings.Contains(out, "project MOD (Module)") {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestAgentContextSubdirectory(t *testing.T) {
	srv := newTestServer(t)
	repo := gitInit(t)
	agentProject(t, srv, repo, "")
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	out, _, err := runCLIErr(t, srv, "agent", "context", "--dir", sub)
	if err != nil || !strings.Contains(out, "project MOD (Module)") {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestAgentContextProjectLanguage(t *testing.T) {
	srv := newTestServer(t)
	repo := gitInit(t)
	agentProject(t, srv, repo, "Japanese")
	out, _, err := runCLIErr(t, srv, "agent", "context", "--dir", repo)
	if err != nil || !strings.Contains(out, "in Japanese.") {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestAgentContextDefaultLanguage(t *testing.T) {
	real := newTestServer(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/refine/status" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"available":false,"default_language":"French","model":null,"running":[]}`))
			return
		}
		real.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	repo := gitInit(t)
	agentProject(t, srv, repo, "")
	out, _, err := runCLIErr(t, srv, "agent", "context", "--dir", repo)
	if err != nil || !strings.Contains(out, "in French.") {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestAgentContextNoLanguage(t *testing.T) {
	srv := newTestServer(t)
	repo := gitInit(t)
	agentProject(t, srv, repo, "")
	out, _, err := runCLIErr(t, srv, "agent", "context", "--dir", repo)
	if err != nil || strings.Contains(out, "Write milepost") || !strings.Contains(out, "project MOD") {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestAgentContextNoMatch(t *testing.T) {
	srv := newTestServer(t)
	agentProject(t, srv, gitInit(t), "")
	out, _, err := runCLIErr(t, srv, "agent", "context", "--dir", gitInit(t))
	if err != nil || !strings.Contains(out, "No milepost project") {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestAgentContextNotARepo(t *testing.T) {
	srv := newTestServer(t)
	agentProject(t, srv, gitInit(t), "")
	out, _, err := runCLIErr(t, srv, "agent", "context", "--dir", t.TempDir())
	if err != nil || out != "" {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestAgentContextIgnoresArchived(t *testing.T) {
	srv := newTestServer(t)
	repo := gitInit(t)
	agentProject(t, srv, repo, "")
	archived := true
	if _, err := client.New(srv.URL, "test", "").UpdateProject(t.Context(), "MOD", model.UpdateProjectInput{Archived: &archived}); err != nil {
		t.Fatal(err)
	}
	out, _, err := runCLIErr(t, srv, "agent", "context", "--dir", repo)
	if err != nil || !strings.Contains(out, "No milepost project") {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestAgentContextServerDown(t *testing.T) {
	srv := newTestServer(t)
	srv.URL = "http://127.0.0.1:1"
	start := time.Now()
	out, _, err := runCLIErr(t, srv, "agent", "context", "--dir", gitInit(t))
	if err != nil || out != "" {
		t.Errorf("out = %q, err = %v", out, err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestAgentContextBadConfig(t *testing.T) {
	srv := newTestServer(t)
	cfgHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cfgHome, "milepost"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgHome, "milepost", "config.toml"), []byte("url = = ["), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	cmd := NewRootCmd()
	var out, errOut strings.Builder
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"--url", srv.URL, "agent", "context", "--dir", gitInit(t)})
	if err := execute(cmd); err != nil {
		t.Fatalf("err = %v", err)
	}
	if out.String() != "" {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestAgentHostConfigFromEnv(t *testing.T) {
	t.Setenv("MILEPOST_AGENT_CLAUDE", `["/bin/milepost","agent","stub-claude"]`)
	t.Setenv("MILEPOST_AGENT_SPOOL", "/data/agents")
	t.Setenv("MILEPOST_AGENT_IDLE_TIMEOUT", "2h")
	t.Setenv("MILEPOST_TOKEN", "secret")
	t.Setenv("SHELL", "/nonexistent/shell")
	cfg, err := hostConfig("S1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.ClaudeArgv, " ") != "/bin/milepost agent stub-claude" || cfg.SpoolDir != "/data/agents" || cfg.IdleTimeout != 2*time.Hour {
		t.Errorf("cfg = %+v", cfg)
	}
	// The login shell failed, so the host's own environment is used, without the token.
	if cfg.EnvWarning == "" {
		t.Error("no warning for the failed login shell")
	}
	for _, kv := range cfg.Env {
		if strings.HasPrefix(kv, "MILEPOST_TOKEN=") {
			t.Error("token passed to claude")
		}
	}
	t.Setenv("MILEPOST_AGENT_CLAUDE", "not json")
	if _, err := hostConfig("S1"); err == nil {
		t.Error("bad MILEPOST_AGENT_CLAUDE accepted")
	}
}
