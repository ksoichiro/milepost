// Package idguard finds fuda task IDs in text that is about to leave for a
// tracked repository's remote (spec section 4.12).
package idguard

import (
	"regexp"
	"strings"
)

// EnvAllow is the switch that lets a push or PR command through on purpose.
const EnvAllow = "MILEPOST_ALLOW_TASK_IDS"

// Scan returns the distinct task IDs of the project with the given prefix that
// appear in text, in order of first appearance. Matching ignores case because
// branch names are usually lowercase, and requires the ID to stand alone so
// that unrelated tokens (UTF-8, CVE-2024-1) are not flagged. Only the given
// project's prefix is searched: the project is the one tracking the repository.
func Scan(prefix, text string) []string {
	// Go has no lookahead, so the character after the number is checked by hand.
	// Consuming it in the pattern would hide an ID that directly follows.
	re := regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])(` + regexp.QuoteMeta(prefix) + `-[0-9]+)`)
	var out []string
	seen := map[string]bool{}
	for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
		end := m[3]
		if end < len(text) && isAlnum(text[end]) {
			continue
		}
		id := text[m[2]:end]
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func isAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// Check says what a shell command sends to the remote.
type Check struct {
	// Push is true when the command contains git push, so the caller must
	// inspect the commits and the branch that would be sent.
	Push bool
	// Text is the literal command text that ends up on the remote: the
	// arguments of git push (ref names) and of gh pr create/edit (titles and
	// inline bodies).
	Text string
	// BodyFiles are the files given to gh pr create/edit as the body.
	BodyFiles []string
}

var (
	pushRe     = regexp.MustCompile(`\bgit\s+push\b[^;&|\n]*`)
	ghPRRe     = regexp.MustCompile(`\bgh\s+pr\s+(?:create|edit)\b`)
	bodyFileRe = regexp.MustCompile(`(?:--body-file|\s-F)(?:\s+|=)("[^"]*"|'[^']*'|\S+)`)
)

// Classify reads a Bash command line. Only the git push and gh pr
// create/edit parts are examined, so other commands that mention a task ID
// (fuda comment add, for example) are never flagged.
func Classify(command string) Check {
	var c Check
	var parts []string
	if m := pushRe.FindString(command); m != "" {
		c.Push = true
		parts = append(parts, m)
	}
	if loc := ghPRRe.FindStringIndex(command); loc != nil {
		rest := command[loc[0]:]
		parts = append(parts, rest)
		for _, m := range bodyFileRe.FindAllStringSubmatch(rest, -1) {
			f := strings.Trim(m[1], `"'`)
			if f != "" && f != "-" {
				c.BodyFiles = append(c.BodyFiles, f)
			}
		}
	}
	c.Text = strings.Join(parts, "\n")
	return c
}

// Allowed reports whether the owner's escape hatch is on: the variable in the
// hook's own environment, or set inline in the command (an inline assignment
// never reaches the hook's environment).
func Allowed(command, env string) bool {
	// The old name still works inline: a session started before the rename may
	// still be told to use it.
	return env == "1" || strings.Contains(command, EnvAllow+"=1") || strings.Contains(command, "FUDA_ALLOW_TASK_IDS=1")
}
