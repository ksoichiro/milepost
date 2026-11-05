package refine

import (
	"fmt"
	"os"
	"path/filepath"
)

// homebrewBin is where Homebrew puts binaries on Apple silicon. A variable so
// a test can point it at a temporary directory.
var homebrewBin = "/opt/homebrew/bin"

// Resolve finds the claude binary: the configured path, then PATH, then
// ~/.local/bin/claude, then /opt/homebrew/bin/claude. A configured path that
// does not exist is an error rather than a silent fallback, so a typo in the
// config is visible. launchd starts the server with a minimal PATH, which is
// why the fixed locations are tried.
func Resolve(configured string, lookPath func(string) (string, error), home string) (string, error) {
	return resolveBinary("claude", configured, lookPath, home)
}

// ResolveCodex finds the codex binary the way Resolve finds claude.
func ResolveCodex(configured string, lookPath func(string) (string, error), home string) (string, error) {
	return resolveBinary("codex", configured, lookPath, home)
}

func resolveBinary(name, configured string, lookPath func(string) (string, error), home string) (string, error) {
	if configured != "" {
		if !isFile(configured) {
			return "", fmt.Errorf("configured %s path %s does not exist", name, configured)
		}
		return configured, nil
	}
	if p, err := lookPath(name); err == nil {
		return p, nil
	}
	local := filepath.Join(home, ".local", "bin", name)
	homebrew := filepath.Join(homebrewBin, name)
	for _, p := range []string{local, homebrew} {
		if isFile(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s not found: tried PATH, %s and %s", name, local, homebrew)
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}
