package cli

import (
	"os"
	"os/exec"
	"runtime"
	"sync"

	"github.com/ksoichiro/milepost/internal/agent/host"
	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/refine"
)

// newDetector returns the detector Refine, agent sessions and the Preferences
// screen share. Every detection builds a new lookup because the login shell
// PATH is read once per lookup, and a re-detection exists to see a CLI that
// was installed after the server started.
func newDetector(rc config.Refine) *binaries.Detector {
	home, _ := os.UserHomeDir()
	return binaries.New(func(name string) (string, error) {
		if name == binaries.Codex {
			return refine.ResolveCodex(rc.CodexPath, serverLookPath(), home)
		}
		return refine.Resolve(rc.ClaudePath, serverLookPath(), home)
	}, binaries.ExecVersion)
}

// serverLookPath returns the lookup the server uses to find claude and codex
// for Refine and for agent sessions alike. It tries the server's own PATH,
// then the owner's login shell PATH (read once, on first need), because the
// server runs under launchd with a minimal PATH while the agent host already
// resolves commands against the login shell. Using one lookup for both keeps
// a CLI installed by mise or npm from being usable in one feature only.
func serverLookPath() func(string) (string, error) {
	return newLookPath(exec.LookPath, func() ([]string, error) {
		return host.LoginEnv(loginShell())
	})
}

// loginShell returns the shell that LoginEnv runs. A service manager may start
// milepost without SHELL.
func loginShell() string {
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	return defaultShell(runtime.GOOS, func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	})
}

// defaultShell guesses the login shell of a user. Most Linux machines have no zsh.
func defaultShell(goos string, exists func(string) bool) string {
	if goos == "darwin" {
		return "/bin/zsh"
	}
	if exists("/bin/bash") {
		return "/bin/bash"
	}
	return "/bin/sh"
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
