package model

import (
	"fmt"
	"regexp"
	"strings"
)

// The CLIs refine can run: refine.backend in config.toml. An empty value means claude.
const (
	RefineBackendClaude = "claude"
	RefineBackendCodex  = "codex"
)

// ValidRefineBackend reports whether s is a backend name. The empty string is
// not one: callers decide what it means.
func ValidRefineBackend(s string) bool { return s == RefineBackendClaude || s == RefineBackendCodex }

// DefaultCheckModel runs the blank-label check when neither Preferences nor
// config names a model: the check is a short rewrite, so a small model is enough.
// It is a Claude alias. The codex backend has no built-in default and leaves
// the choice to Codex, because which models a ChatGPT plan offers changes.
const DefaultCheckModel = "haiku"

// DefaultLightModel is the Claude model used for simple refines.
const DefaultLightModel = "haiku"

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
