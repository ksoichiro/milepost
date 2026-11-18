package model

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// MaxInstructionPaths caps the patterns of one project.
const MaxInstructionPaths = 50

// DefaultInstructionPaths are the files whose change alters what an agent is
// told or allowed to do. A project with no list of its own uses them. Callers
// must copy it before modifying.
var DefaultInstructionPaths = []string{"CLAUDE.md", "AGENTS.md", ".claude/**", "**/SKILL.md", "**/hooks/**", ".codex/**"}

// NormalizeInstructionPaths trims the patterns, drops duplicates and rejects
// the ones that cannot match inside the repository. The result is never nil.
func NormalizeInstructionPaths(in []string) ([]string, error) {
	if len(in) > MaxInstructionPaths {
		return nil, fmt.Errorf("instruction_paths has %d patterns, at most %d are allowed", len(in), MaxInstructionPaths)
	}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		p := strings.TrimSpace(raw)
		switch {
		case p == "":
			return nil, fmt.Errorf("instruction_paths pattern must not be empty")
		case strings.HasPrefix(p, "/") || filepath.IsAbs(p):
			return nil, fmt.Errorf("instruction_paths pattern %q must be relative to the repository", p)
		case slices.Contains(strings.Split(filepath.ToSlash(p), "/"), ".."):
			return nil, fmt.Errorf("instruction_paths pattern %q must not contain a .. component", p)
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// EffectiveInstructionPaths returns the project's own list, or the default
// when it has none.
func EffectiveInstructionPaths(own []string) []string {
	if len(own) > 0 {
		return own
	}
	return slices.Clone(DefaultInstructionPaths)
}

// globRegexp turns a pattern into an anchored expression: "*" and "?" stay
// inside one path segment, "**/" matches any number of leading directories and
// a trailing "/**" or a bare "**" matches everything below.
func globRegexp(pattern string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case strings.HasPrefix(pattern[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(pattern[i:], "**"):
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// MatchInstructionPaths returns the files (slash-separated, relative to the
// repository root) that match any pattern, in the order given.
func MatchInstructionPaths(patterns, files []string) []string {
	res := make([]*regexp.Regexp, 0, len(patterns))
	for _, p := range patterns {
		res = append(res, globRegexp(p))
	}
	out := []string{}
	for _, f := range files {
		f = strings.TrimPrefix(filepath.ToSlash(f), "./")
		if slices.ContainsFunc(res, func(re *regexp.Regexp) bool { return re.MatchString(f) }) {
			out = append(out, f)
		}
	}
	return out
}
