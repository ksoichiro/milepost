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
// Empty fields are unset.
type AgentDefaults struct {
	Model, Effort, Mode string
}

// AgentDefaultsPatch changes the fields that are not nil. An empty value
// clears the field.
type AgentDefaultsPatch struct {
	Model, Effort, Mode *string
}

// Normalize checks every present field and returns the patch with trimmed
// values, so a caller can validate before it writes anything.
func (p AgentDefaultsPatch) Normalize() (AgentDefaultsPatch, error) {
	for _, f := range []struct {
		v    **string
		norm func(string) (string, error)
	}{{&p.Model, NormalizeAgentModel}, {&p.Effort, NormalizeAgentEffort}, {&p.Mode, NormalizeAgentMode}} {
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
