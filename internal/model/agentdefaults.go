package model

import (
	"fmt"
	"slices"
	"strings"
)

// The choices of the Start agent dialog. The web UI keeps its own copy in
// web/src/features/agent/choices.ts.
var (
	AgentModels          = []string{"fable", "opus", "sonnet", "haiku"}
	AgentEfforts         = []string{"low", "medium", "high", "xhigh", "max"}
	AgentPermissionModes = []string{"auto", "acceptEdits", "manual", "plan"}
)

// The agent backends. Claude Code is the default and the empty value.
const (
	AgentBackendClaude = "claude"
	AgentBackendCodex  = "codex"
)

// ChatPermissionMode is the Claude Code permission mode of an Ask chat (project
// chat design 4.4). In manual, Bash commands Claude Code cannot check
// statically (variables, loops, quoting) stopped on approval cards the owner
// often never answered. The write tools stay denied in every mode.
const ChatPermissionMode = "auto"

// AgentBackends are the values a start request and the backend setting accept.
var AgentBackends = []string{AgentBackendClaude, AgentBackendCodex}

// The Codex choices come from the visible entries of `codex debug models`
// (codex-cli 0.166.0). The effort list is the union over those models: an
// older model such as gpt-5.5 lacks max and ultra, and Codex rejects the
// combination itself. A Codex mode is a sandbox plus an approval policy:
// workspace-write and read-only are `-s <mode>` with approvals asked in the
// Agent tab, auto-review adds `--approve-for-me`, and full-access is
// danger-full-access with approvals off. Codex has no Plan mode.
var (
	CodexModels = []string{
		"gpt-6.1-sol", "gpt-6.1-terra", "gpt-6-astra", "gpt-6-sol", "gpt-6-luna",
		"gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5",
	}
	CodexEfforts         = []string{"low", "medium", "high", "xhigh", "max", "ultra"}
	CodexPermissionModes = []string{"workspace-write", "read-only", "auto-review", "full-access"}
)

// AgentChoiceSet is the Model, Effort and Mode choices of one backend.
type AgentChoiceSet struct {
	Models, Efforts, Modes []string
}

// AgentChoicesFor returns the choices of backend. An empty or unknown backend
// is Claude Code.
func AgentChoicesFor(backend string) AgentChoiceSet {
	if backend == AgentBackendCodex {
		return AgentChoiceSet{CodexModels, CodexEfforts, CodexPermissionModes}
	}
	return AgentChoiceSet{AgentModels, AgentEfforts, AgentPermissionModes}
}

// NormalizeAgentBackend trims s and checks it is one of AgentBackends. An
// empty value is valid and means unset (Claude Code).
func NormalizeAgentBackend(s string) (string, error) {
	return normalizeChoice("backend", AgentBackends, s)
}

// NormalizeCodexModel trims s and checks it is one of CodexModels. An empty
// value is valid and means unset, which leaves the choice to Codex.
func NormalizeCodexModel(s string) (string, error) {
	return normalizeChoice("codex model", CodexModels, s)
}

// NormalizeCodexEffort trims s and checks it is one of CodexEfforts.
func NormalizeCodexEffort(s string) (string, error) {
	return normalizeChoice("codex effort", CodexEfforts, s)
}

// NormalizeCodexMode trims s and checks it is one of CodexPermissionModes.
func NormalizeCodexMode(s string) (string, error) {
	return normalizeChoice("codex mode", CodexPermissionModes, s)
}

// NormalizeAgentModel trims s and checks it is one of AgentModels. An empty
// value is valid and means unset.
func NormalizeAgentModel(s string) (string, error) {
	return normalizeChoice("model", AgentModels, s)
}

// NormalizeAgentEffort trims s and checks it is one of AgentEfforts. An empty
// value is valid and means unset.
func NormalizeAgentEffort(s string) (string, error) {
	return normalizeChoice("effort", AgentEfforts, s)
}

// NormalizeAgentMode trims s and checks it is one of AgentPermissionModes. An
// empty value is valid and means unset.
func NormalizeAgentMode(s string) (string, error) {
	return normalizeChoice("mode", AgentPermissionModes, s)
}

func normalizeChoice(name string, choices []string, s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || slices.Contains(choices, s) {
		return s, nil
	}
	return "", fmt.Errorf("invalid %s %q: want one of %s", name, s, strings.Join(choices, ", "))
}

// AgentDefaults are the server-wide values the Start agent dialog opens with.
// Empty fields are unset. The Codex fields are kept apart from the Claude ones
// because the two backends offer different choices.
type AgentDefaults struct {
	Backend, Model, Effort, Mode string
	CodexModel, CodexEffort      string
	CodexMode                    string
}

// AgentDefaultsPatch changes the fields that are not nil. An empty value
// clears the field.
type AgentDefaultsPatch struct {
	Backend, Model, Effort, Mode *string
	CodexModel, CodexEffort      *string
	CodexMode                    *string
}

// Normalize checks every present field and returns the patch with trimmed
// values, so a caller can validate before it writes anything.
func (p AgentDefaultsPatch) Normalize() (AgentDefaultsPatch, error) {
	for _, f := range []struct {
		v    **string
		norm func(string) (string, error)
	}{
		{&p.Backend, NormalizeAgentBackend},
		{&p.Model, NormalizeAgentModel}, {&p.Effort, NormalizeAgentEffort}, {&p.Mode, NormalizeAgentMode},
		{&p.CodexModel, NormalizeCodexModel}, {&p.CodexEffort, NormalizeCodexEffort}, {&p.CodexMode, NormalizeCodexMode},
	} {
		if *f.v == nil {
			continue
		}
		v, err := f.norm(**f.v)
		if err != nil {
			return AgentDefaultsPatch{}, err
		}
		*f.v = &v
	}
	return p, nil
}
