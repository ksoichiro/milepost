package model

import "testing"

func TestNormalizeAgentDefaults(t *testing.T) {
	cases := []struct {
		name string
		fn   func(string) (string, error)
		in   string
		want string
		ok   bool
	}{
		{"model empty", NormalizeAgentModel, "  ", "", true},
		{"model alias trimmed", NormalizeAgentModel, " opus ", "opus", true},
		{"model id refused", NormalizeAgentModel, "claude-opus-5-5", "", false},
		{"model flag refused", NormalizeAgentModel, "--x", "", false},
		{"effort empty", NormalizeAgentEffort, "", "", true},
		{"effort xhigh", NormalizeAgentEffort, "xhigh", "xhigh", true},
		{"effort unknown", NormalizeAgentEffort, "huge", "", false},
		{"mode empty", NormalizeAgentMode, "", "", true},
		{"mode acceptEdits", NormalizeAgentMode, "acceptEdits", "acceptEdits", true},
		{"mode unknown", NormalizeAgentMode, "bypassPermissions", "", false},
	}
	for _, c := range cases {
		got, err := c.fn(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%s: got %q, %v; want %q ok=%v", c.name, got, err, c.want, c.ok)
		}
	}
}
