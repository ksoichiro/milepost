package refine

import (
	"fmt"
	"os"
	"path/filepath"
)

const homebrewClaude = "/opt/homebrew/bin/claude"

// Resolve finds the claude binary: the configured path, then PATH, then
// ~/.local/bin/claude, then /opt/homebrew/bin/claude. A configured path that
// does not exist is an error rather than a silent fallback, so a typo in the
// config is visible. launchd starts the server with a minimal PATH, which is
// why the fixed locations are tried.
func Resolve(configured string, lookPath func(string) (string, error), home string) (string, error) {
	if configured != "" {
		if !isFile(configured) {
			return "", fmt.Errorf("configured claude path %s does not exist", configured)
		}
		return configured, nil
	}
	if p, err := lookPath("claude"); err == nil {
		return p, nil
	}
	local := filepath.Join(home, ".local", "bin", "claude")
	for _, p := range []string{local, homebrewClaude} {
		if isFile(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("claude not found: tried PATH, %s and %s", local, homebrewClaude)
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}
