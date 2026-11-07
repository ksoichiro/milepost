package cli

import (
	"os"
	"os/exec"
	"sync"

	"github.com/ksoichiro/fuda/internal/agent/host"
)

// serverLookPath returns the lookup the server uses to find claude and codex
// for Refine and for agent sessions alike. It tries the server's own PATH,
// then the owner's login shell PATH (read once, on first need), because the
// server runs under launchd with a minimal PATH while the agent host already
// resolves commands against the login shell. Using one lookup for both keeps
// a CLI installed by mise or npm from being usable in one feature only.
func serverLookPath() func(string) (string, error) {
	return newLookPath(exec.LookPath, func() ([]string, error) {
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/zsh"
		}
		return host.LoginEnv(shell)
	})
}

func newLookPath(own func(string) (string, error), loginEnv func() ([]string, error)) func(string) (string, error) {
	var (
		once sync.Once
		env  []string
	)
	return func(name string) (string, error) {
		p, err := own(name)
		if err == nil {
			return p, nil
		}
		once.Do(func() { env, _ = loginEnv() })
		if env == nil {
			return "", err
		}
		return host.LookPathIn(name, env)
	}
}
