package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/agent/host"
	"github.com/ksoichiro/milepost/internal/client"
)

// hostActor is the actor recorded for writes by agent hosts.
const hostActor = "milepost-agent-host"

// newAgentHostCmd runs one agent session's claude (design 4.3). The server
// starts it detached and passes everything through the environment:
// MILEPOST_URL, MILEPOST_TOKEN, MILEPOST_AGENT_CLAUDE and MILEPOST_AGENT_CODEX (the claude and codex argv as JSON
// arrays),
// MILEPOST_AGENT_SPOOL and MILEPOST_AGENT_IDLE_TIMEOUT.
func newAgentHostCmd() *cobra.Command {
	var sessionID string
	cmd := &cobra.Command{
		Use:         "host --session <id>",
		Short:       "Run claude for an agent session (started by the server)",
		Hidden:      true,
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if sessionID == "" {
				return errors.New("--session is required")
			}
			cfg, err := hostConfig(sessionID)
			if err != nil {
				return err
			}
			logger := log.New(cmd.ErrOrStderr(), "", log.LstdFlags)
			cfg.Logf = logger.Printf
			c, stop := signal.NotifyContext(ctx(cmd), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			if err := host.Run(c, cfg); err != nil {
				logger.Printf("host: %v", err)
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionID, "session", "", "agent session ID")
	return cmd
}

func hostConfig(sessionID string) (host.Config, error) {
	url := envOr("MILEPOST_URL", defaultURL)
	var argv []string
	if raw := os.Getenv("MILEPOST_AGENT_CLAUDE"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &argv); err != nil {
			return host.Config{}, fmt.Errorf("MILEPOST_AGENT_CLAUDE: %w", err)
		}
	}
	if len(argv) == 0 {
		argv = []string{"claude"}
	}
	var codexArgv []string
	if raw := os.Getenv("MILEPOST_AGENT_CODEX"); raw != "" {
		// A bad value must not stop Claude sessions; Codex falls back to "codex".
		_ = json.Unmarshal([]byte(raw), &codexArgv)
	}
	var idle time.Duration
	if raw := os.Getenv("MILEPOST_AGENT_IDLE_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return host.Config{}, fmt.Errorf("MILEPOST_AGENT_IDLE_TIMEOUT: %w", err)
		}
		idle = d
	}
	shell := envOr("SHELL", "/bin/zsh")
	base, err := host.LoginEnv(shell)
	warning := ""
	if err != nil {
		base = os.Environ()
		warning = fmt.Sprintf("Using the host's own environment: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return host.Config{}, fmt.Errorf("find own executable: %w", err)
	}
	return host.Config{
		SessionID:   sessionID,
		Client:      client.New(url, hostActor, os.Getenv("MILEPOST_TOKEN")),
		Binary:      exe,
		URL:         url,
		Token:       os.Getenv("MILEPOST_TOKEN"),
		ClaudeArgv:  argv,
		CodexArgv:   codexArgv,
		Env:         host.AgentEnv(base, sessionID),
		SpoolDir:    os.Getenv("MILEPOST_AGENT_SPOOL"),
		IdleTimeout: idle,
		EnvWarning:  warning,
	}, nil
}
