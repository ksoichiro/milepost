// Package preview is preview tooling for developing milepost: per-worktree
// preview servers that run next to production. It is not part of the milepost
// product binary and never opens the SQLite database.
package preview

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// nameRe is the form Name produces. Names feed URL paths and filesystem
// paths, so anything else must never reach the registry.
var nameRe = regexp.MustCompile(`^[a-z0-9-]+$`)

func validName(name string) bool { return nameRe.MatchString(name) }

// taskRe matches a milepost display ID: a project prefix, "-", and a number.
var taskRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}-[1-9][0-9]*$`)

func validTask(task string) bool { return taskRe.MatchString(task) }

// Name derives the preview name from a worktree root: the base name,
// lowercased, with every run of characters outside [a-z0-9-] replaced by "-"
// and leading and trailing "-" trimmed. The name becomes a URL path segment
// and a directory name, so it must be restricted to safe characters.
func Name(worktreeRoot string) (string, error) {
	base := strings.ToLower(filepath.Base(worktreeRoot))
	var b strings.Builder
	lastDash := false
	for _, r := range base {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			b.WriteRune(r)
			lastDash = r == '-'
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" {
		return "", fmt.Errorf("cannot derive a preview name from %q", worktreeRoot)
	}
	// The service worker treats /api/ and /mcp as server routes, so a preview
	// under either name would have every navigation mistaken for an API call.
	if name == "api" || name == "mcp" {
		return "", fmt.Errorf("worktree directory name %q is reserved, rename the worktree directory", name)
	}
	return name, nil
}
