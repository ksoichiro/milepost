package cli

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/config"
	termhost "github.com/ksoichiro/milepost/internal/terminal/host"
)

// The environment of a terminal's host. Everything else comes over HTTP, and
// the token stays out of the process list.
const (
	terminalURLEnv   = "MILEPOST_URL"
	terminalTokenEnv = "MILEPOST_TERMINAL_TOKEN" //nolint:gosec // the name, not a token
	terminalDirEnv   = "MILEPOST_TERMINAL_DIR"
)

func newTerminalCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "terminal", Short: "Helpers for the terminals of the web UI", Hidden: true}
	cmd.AddCommand(newTerminalHostCmd())
	return cmd
}

// newTerminalHostCmd runs the shell of one terminal. The server or a runner
// starts it detached, so the shell outlives a restart of both.
func newTerminalHostCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "host",
		Short:       "Run the shell of a terminal (started by the server)",
		Hidden:      true,
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			url, token, dir := os.Getenv(terminalURLEnv), os.Getenv(terminalTokenEnv), os.Getenv(terminalDirEnv)
			if url == "" || token == "" || dir == "" {
				return fmt.Errorf("%s, %s and %s are required", terminalURLEnv, terminalTokenEnv, terminalDirEnv)
			}
			c, stop := signal.NotifyContext(ctx(cmd), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			return termhost.Run(c, termhost.Config{
				API:  client.NewTerminal(url, token),
				Argv: termhost.Shell(os.Getenv),
				Dir:  dir,
				Env:  termhost.Env(os.Environ()),
			})
		},
	}
}

// terminalSpawner starts the hosts of terminals, in sessions of their own, for
// the server at url. logPath gets their errors, never what is typed or printed.
func terminalSpawner(exe, logPath, url string) func(agent.SessionLaunch) (agent.HostProcess, error) {
	return func(in agent.SessionLaunch) (agent.HostProcess, error) {
		if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
			return agent.HostProcess{}, err
		}
		logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return agent.HostProcess{}, err
		}
		// The child has its own copy.
		defer func() { _ = logFile.Close() }()
		cmd := exec.Command(exe, "terminal", "host")
		cmd.Stdout, cmd.Stderr = logFile, logFile
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Env = append(os.Environ(), terminalURLEnv+"="+url, terminalTokenEnv+"="+in.Token, terminalDirEnv+"="+in.Dir)
		if err := cmd.Start(); err != nil {
			return agent.HostProcess{}, err
		}
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		return agent.HostProcess{PID: cmd.Process.Pid, Done: done, Signal: func(sig syscall.Signal) error { return cmd.Process.Signal(sig) }}, nil
	}
}

// newTerminalSet returns what starts the terminals of a Remote Runner.
func newTerminalSet(cfg config.Config, url string) (*agent.HostSet, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find own executable: %w", err)
	}
	dir := filepath.Join(cfg.DataDir, "runner")
	return &agent.HostSet{Dir: filepath.Join(dir, "terminals"), Spawn: terminalSpawner(exe, filepath.Join(dir, "terminals.log"), url)}, nil
}
