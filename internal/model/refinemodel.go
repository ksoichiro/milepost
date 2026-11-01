package model

import (
	"fmt"
	"regexp"
	"strings"
)

// DefaultCheckModel runs the blank-label check when neither Preferences nor
// config names a model: the check is a short rewrite, so a small model is enough.
const DefaultCheckModel = "haiku"

// refineModelRe is deliberately narrow: the value reaches `claude --model` as
// an argument, so a leading "-" or whitespace must never get through.
var refineModelRe = regexp.MustCompile(`^[A-Za-z0-9._:\[\]][A-Za-z0-9._:\[\]-]{0,99}$`)

// NormalizeRefineModel trims s and checks it is usable as a claude model alias
// or ID. An empty value is valid and means the Claude Code default.
func NormalizeRefineModel(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if !refineModelRe.MatchString(s) {
		return "", fmt.Errorf("invalid model %q: use letters, digits and . _ : [ ] -, at most 100 characters, not starting with -", s)
	}
	return s, nil
}
