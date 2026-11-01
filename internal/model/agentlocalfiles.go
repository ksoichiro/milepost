package model

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// MaxAgentLocalFiles caps the patterns of one project.
const MaxAgentLocalFiles = 50

// DefaultAgentLocalFiles is what a project copies into an agent worktree
// unless it says otherwise. Callers must copy it before modifying.
var DefaultAgentLocalFiles = []string{"CLAUDE.local.md", ".claude/settings.local.json"}

// NormalizeAgentLocalFiles trims the patterns, drops duplicates and rejects
// the ones that cannot be matched inside the repository. The result is never
// nil.
func NormalizeAgentLocalFiles(in []string) ([]string, error) {
	if len(in) > MaxAgentLocalFiles {
		return nil, fmt.Errorf("agent_local_files has %d patterns, at most %d are allowed", len(in), MaxAgentLocalFiles)
	}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		p := strings.TrimSpace(raw)
		switch {
		case p == "":
			return nil, fmt.Errorf("agent_local_files pattern must not be empty")
		case strings.HasPrefix(p, "/") || filepath.IsAbs(p):
			return nil, fmt.Errorf("agent_local_files pattern %q must be relative to the repository", p)
		case slices.Contains(strings.Split(filepath.ToSlash(p), "/"), ".."):
			return nil, fmt.Errorf("agent_local_files pattern %q must not contain a .. component", p)
		case strings.Contains(p, "**"):
			return nil, fmt.Errorf("agent_local_files pattern %q: ** is not supported", p)
		}
		if _, err := filepath.Match(p, ""); err != nil {
			return nil, fmt.Errorf("agent_local_files pattern %q is malformed: %w", p, err)
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}
