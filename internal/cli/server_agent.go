package cli

import (
	"context"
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

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/host"
	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/repos"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/terminal"
)

// newAgentManager builds the agent session manager. Missing claude or git
// is not fatal: the reason is reported through the status endpoint and
// sessions that already run keep working. The reason changes when a
// re-detection finds claude, and each new host gets the CLI paths of the latest detection.
func newAgentManager(st *store.Store, cfg config.Config, gh agent.GitHub, det *binaries.Detector, rp *repos.Manager) (*agent.Manager, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find own executable: %w", err)
	}
	claudeArgv, codexArgv := agentArgv(exe, cfg, det)
	_, gitErr := lookGit()
	reason := func() string {
		var reasons []string
		if r := det.Reason(binaries.Claude); r != "" && !cfg.Agent.Stub {
			reasons = append(reasons, r)
		}
		if gitErr != nil {
			reasons = append(reasons, gitErr.Error())
		}
		return strings.Join(reasons, "; ")
	}
	if r := reason(); r != "" {
		slog.Warn("agent sessions cannot run on this machine", "reason", r)
	}
	spoolDir := filepath.Join(cfg.DataDir, "agents")
	if err := os.MkdirAll(spoolDir, 0o755); err != nil {
		return nil, fmt.Errorf("create agents dir: %w", err)
	}
	restrictedRepoRoot := ""
	if cfg.Agent.Stub && cfg.Token == "" {
		restrictedRepoRoot = cfg.DataDir
	}
	return agent.NewManager(st, agent.ManagerConfig{
		RestrictedRepoRoot: restrictedRepoRoot,
		Worktrees:          agent.Worktrees{Root: cfg.Agent.WorktreeDir},
		RepoReader:         runner.Local{},
		GitHub:             gh,
		Spawn:              agentSpawner(exe, spoolDir, claudeArgv, codexArgv, cfg),
		LogDir:             spoolDir,
		HelpDir:            filepath.Join(cfg.DataDir, "help-chat"),
		ChatDir:            filepath.Join(cfg.DataDir, "ask-chat"),
		LogRetention:       time.Duration(cfg.Agent.LogRetention),
		DefaultLanguage:    cfg.Language,
		Images:             images.New(cfg.DataDir),
		PendingImages:      images.NewPendingStore(cfg.DataDir),
		Repos:              rp,
		RemoteSessions:     true,
		LocalReason:        reason,
		Terminals:          terminal.NewHub(nil),
		SpawnTerminal:      terminalSpawner(exe, filepath.Join(cfg.DataDir, "terminals.log"), hostServerURL(cfg)),
	}), nil
}

// agentArgv returns how a host starts claude and codex. The path is read for
// every host, since a detection can find another one later.
func agentArgv(exe string, cfg config.Config, det *binaries.Detector) (claude, codex func() []string) {
	claude = func() []string {
		if cfg.Agent.Stub {
			// Real claude emits system/init only after the first stdin message;
			// the flag makes the stub do the same, so previews behave alike.
			return []string{exe, "agent", "stub-claude", "--init-after-first-message"}
		}
		if p := det.Path(binaries.Claude); p != "" {
			return []string{p}
		}
		return []string{"claude"}
	}
	// Codex is optional: a missing binary only matters to a session of backend
	// codex, whose host then fails to start with the reason.
	codex = func() []string {
		if p := det.Path(binaries.Codex); p != "" && !cfg.Agent.Stub {
			return []string{p}
		}
		return []string{"codex"}
	}
	return claude, codex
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

// agentSpawner starts `milepost agent host --session <id>` detached (its own
// session, so it outlives the server) with its output in <spool>/<id>.log.
// The host reads everything it needs from the variables set here.
func agentSpawner(exe, spoolDir string, claudeArgv, codexArgv func() []string, cfg config.Config) agent.Spawner {
	return func(sessionID string) (agent.HostProcess, error) {
		// Read per spawn so a CLI found by a re-detection serves the next session.
		argv, _ := json.Marshal(claudeArgv())
		codexJSON, _ := json.Marshal(codexArgv())
		logFile, err := os.OpenFile(filepath.Join(spoolDir, sessionID+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return agent.HostProcess{}, err
		}
		cmd := exec.Command(exe, "agent", "host", "--session", sessionID)
		cmd.Stdout, cmd.Stderr = logFile, logFile
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Env = append(os.Environ(),
			"MILEPOST_URL="+hostServerURL(cfg),
			"MILEPOST_TOKEN="+cfg.Token,
			"MILEPOST_AGENT_CLAUDE="+string(argv),
			"MILEPOST_AGENT_CODEX="+string(codexJSON),
			"MILEPOST_AGENT_SPOOL="+spoolDir,
			"MILEPOST_AGENT_IDLE_TIMEOUT="+time.Duration(cfg.Agent.IdleTimeout).String(),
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
		return agent.HostProcess{PID: cmd.Process.Pid, Done: done, Signal: func(sig syscall.Signal) error { return cmd.Process.Signal(sig) }}, nil
	}
}

// hostServerURL is where hosts reach this server: the listen address (a
// wildcard host becomes loopback) plus the base path, unless Agent.HostURL
// says otherwise.
func hostServerURL(cfg config.Config) string {
	if u := strings.TrimSuffix(cfg.Agent.HostURL, "/"); u != "" {
		return u
	}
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

// newHostSet returns what starts and stops the agent hosts of a Remote Runner.
// A host talks to the server at url with the token of its session, never with
// one that is in this machine's configuration.
func newHostSet(cfg config.Config, det *binaries.Detector, url string) (*agent.HostSet, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find own executable: %w", err)
	}
	// Apart from the files of a server on this machine, see HostSet.Files.
	spoolDir := filepath.Join(cfg.DataDir, "runner", "agents")
	claude, codex := agentArgv(exe, cfg, det)
	return &agent.HostSet{
		Dir:   filepath.Join(cfg.DataDir, "runner", "hosts"),
		Files: spoolDir,
		Spawn: func(in agent.SessionLaunch) (agent.HostProcess, error) {
			if in.Token == "" {
				return agent.HostProcess{}, errors.New("the server sent no session token")
			}
			if err := os.MkdirAll(spoolDir, 0o755); err != nil {
				return agent.HostProcess{}, fmt.Errorf("create agents dir: %w", err)
			}
			hc := cfg
			hc.Token, hc.Agent.HostURL = in.Token, url
			return agentSpawner(exe, spoolDir, claude, codex, hc)(in.SessionID)
		},
	}, nil
}

// newRemoteExecutor builds what does the operations of agent sessions on this
// machine for the runner queue.
func newRemoteExecutor(cfg config.Config, login []string, look func(string) (string, error)) *agent.RemoteExecutor {
	made := repos.New(cfg.Repos.Dir)
	return &agent.RemoteExecutor{
		Worktrees: agent.Worktrees{Root: cfg.Agent.WorktreeDir},
		Git:       agent.GitMerger{},
		// Looked for each time: gh can be installed while the runner runs.
		GitHub: func() agent.GitHubClient {
			if cfg.Agent.Stub {
				return agent.StubGitHub{}
			}
			path, err := agent.ResolveGH(cfg.GitHub.GhPath, look)
			if err != nil {
				return agent.UnavailableGitHub{Err: err}
			}
			return agent.NewGH(path, login)
		},
		Check: agent.MergeCheck{Dir: filepath.Join(cfg.Agent.WorktreeDir, agent.CheckDirName)},
		Repos: runner.Local{},
		CreateRepo: func(ctx context.Context, in agent.RepoCreate) (string, error) {
			return made.Make(ctx, repos.NewRepo(in))
		},
	}
}

// newGitHub returns the gh client for finishing tasks and watching pull
// request status. A missing gh is not fatal: finishing and status checks then
// fail with the reason, and starting sessions works.
// login is the owner's login shell environment (serverLoginEnv), nil for the
// server's own.
func newGitHub(cfg config.Config, login []string) agent.GitHubClient {
	if cfg.Agent.Stub {
		return agent.StubGitHub{}
	}
	path, err := agent.ResolveGH(cfg.GitHub.GhPath, exec.LookPath)
	if err != nil {
		slog.Warn("GitHub (merging and pull request status) is unavailable", "reason", err)
		return agent.UnavailableGitHub{Err: err}
	}
	return agent.NewGH(path, login)
}

// serverLoginEnv reads the owner's login shell environment for gh and for
// milepost's own git commands. It holds the gh token (keychain) and the PATH that
// finds gpg for signed commits, which launchd's environment lacks. Nil, with
// a warning, means the server's own environment: the shell could not be read,
// or the agents are stubs, whose throwaway servers must not depend on the
// owner's shell.
func serverLoginEnv(cfg config.Config) []string {
	if cfg.Agent.Stub {
		return nil
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	login, err := host.LoginEnv(shell)
	if err != nil {
		slog.Warn("run gh and git with the server environment", "err", err)
		return nil
	}
	return login
}
