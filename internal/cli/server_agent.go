package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ksoichiro/fuda/internal/agent"
	"github.com/ksoichiro/fuda/internal/agent/host"
	"github.com/ksoichiro/fuda/internal/agent/images"
	"github.com/ksoichiro/fuda/internal/config"
	"github.com/ksoichiro/fuda/internal/refine"
	"github.com/ksoichiro/fuda/internal/store"
)

// newAgentManager builds the agent session manager. Missing claude or git
// is not fatal: the reason is reported through the status endpoint and
// sessions that already run keep working.
func newAgentManager(st *store.Store, cfg config.Config, gh agent.GitHub) (*agent.Manager, string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, "", fmt.Errorf("find own executable: %w", err)
	}
	var reasons []string
	claudeArgv := []string{"claude"}
	if cfg.Agent.Stub {
		// Real claude emits system/init only after the first stdin message;
		// the flag makes the stub do the same, so previews behave alike.
		claudeArgv = []string{exe, "agent", "stub-claude", "--init-after-first-message"}
	} else {
		home, _ := os.UserHomeDir()
		path, err := refine.Resolve(cfg.Refine.ClaudePath, serverLookPath(), home)
		if err != nil {
			reasons = append(reasons, err.Error())
		} else {
			claudeArgv = []string{path}
		}
	}
	// Codex is optional: a missing binary only matters to a session of backend
	// codex, whose host then fails to start with the reason.
	codexArgv := []string{"codex"}
	if home, _ := os.UserHomeDir(); !cfg.Agent.Stub {
		if path, err := refine.ResolveCodex(cfg.Refine.CodexPath, serverLookPath(), home); err == nil {
			codexArgv = []string{path}
		}
	}
	if _, err := lookGit(); err != nil {
		reasons = append(reasons, err.Error())
	}
	reason := strings.Join(reasons, "; ")
	if reason != "" {
		slog.Warn("agent sessions are unavailable", "reason", reason)
	}
	spoolDir := filepath.Join(cfg.DataDir, "agents")
	if err := os.MkdirAll(spoolDir, 0o755); err != nil {
		return nil, "", fmt.Errorf("create agents dir: %w", err)
	}
	return agent.NewManager(st, agent.ManagerConfig{
		Worktrees:       agent.Worktrees{Root: cfg.Agent.WorktreeDir},
		GitHub:          gh,
		Spawn:           agentSpawner(exe, spoolDir, claudeArgv, codexArgv, cfg),
		LogDir:          spoolDir,
		LogRetention:    time.Duration(cfg.Agent.LogRetention),
		DefaultLanguage: cfg.Refine.Language,
		Images:          images.New(cfg.DataDir),
	}), reason, nil
}

// lookGit finds git on PATH, then at /usr/bin/git, where launchd's minimal
// PATH still has the Xcode shim.
func lookGit() (string, error) {
	if p, err := exec.LookPath("git"); err == nil {
		return p, nil
	}
	if fi, err := os.Stat("/usr/bin/git"); err == nil && !fi.IsDir() {
		return "/usr/bin/git", nil
	}
	return "", errors.New("git not found")
}

// agentSpawner starts `fuda agent host --session <id>` detached (its own
// session, so it outlives the server) with its output in <spool>/<id>.log.
// The host reads everything it needs from the variables set here.
func agentSpawner(exe, spoolDir string, claudeArgv, codexArgv []string, cfg config.Config) agent.Spawner {
	argv, _ := json.Marshal(claudeArgv)
	codexJSON, _ := json.Marshal(codexArgv)
	return func(sessionID string) (agent.HostProcess, error) {
		logFile, err := os.OpenFile(filepath.Join(spoolDir, sessionID+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return agent.HostProcess{}, err
		}
		cmd := exec.Command(exe, "agent", "host", "--session", sessionID)
		cmd.Stdout, cmd.Stderr = logFile, logFile
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Env = append(os.Environ(),
			"FUDA_URL="+hostServerURL(cfg),
			"FUDA_TOKEN="+cfg.Token,
			"FUDA_AGENT_CLAUDE="+string(argv),
			"FUDA_AGENT_CODEX="+string(codexJSON),
			"FUDA_AGENT_SPOOL="+spoolDir,
			"FUDA_AGENT_IDLE_TIMEOUT="+time.Duration(cfg.Agent.IdleTimeout).String(),
		)
		if err := cmd.Start(); err != nil {
			_ = logFile.Close()
			return agent.HostProcess{}, err
		}
		// Reap the child so it does not stay a zombie while the server runs,
		// and tell the manager once it is gone.
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			_ = logFile.Close()
			close(done)
		}()
		return agent.HostProcess{PID: cmd.Process.Pid, Done: done}, nil
	}
}

// hostServerURL is where hosts reach this server: the listen address (a
// wildcard host becomes loopback) plus the base path.
func hostServerURL(cfg config.Config) string {
	base := strings.TrimSuffix(cfg.BasePath, "/")
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return "http://" + cfg.Listen + base
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + base
}

// newGitHub returns the gh client for finishing tasks and watching pull
// request status. A missing gh is not fatal: finishing and status checks then
// fail with the reason, and starting sessions works.
func newGitHub(cfg config.Config) agent.GitHubClient {
	if cfg.Agent.Stub {
		return agent.StubGitHub{}
	}
	path, err := agent.ResolveGH(cfg.GitHub.GhPath, exec.LookPath)
	if err != nil {
		slog.Warn("GitHub (merging and pull request status) is unavailable", "reason", err)
		return agent.UnavailableGitHub{Err: err}
	}
	// The login shell finds the owner's gh token (keychain) and PATH, which
	// launchd's environment lacks; fall back to the server's own.
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	login, err := host.LoginEnv(shell)
	if err != nil {
		slog.Warn("run gh with the server environment", "err", err)
		login = nil
	}
	return agent.NewGH(path, login)
}
