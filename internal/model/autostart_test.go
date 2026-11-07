package model

import (
	"strings"
	"testing"
	"time"
)

func TestAutoStartSettingsValidate(t *testing.T) {
	win := func(days []string, start, end string) []AutoStartWindow {
		return []AutoStartWindow{{Days: days, Start: start, End: end}}
	}
	weekdays := []string{"mon", "tue"}
	cases := []struct {
		name   string
		mutate func(s *AutoStartSettings)
		want   string
	}{
		{"bad time", func(s *AutoStartSettings) { s.Windows = win(weekdays, "25:00", "06:00") }, "25:00"},
		{"no days", func(s *AutoStartSettings) { s.Windows = win(nil, "01:00", "06:00") }, "day"},
		{"start equals end", func(s *AutoStartSettings) { s.Windows = win(weekdays, "01:00", "01:00") }, "different"},
		{"unknown day", func(s *AutoStartSettings) { s.Windows = win([]string{"funday"}, "01:00", "06:00") }, "funday"},
		{"max working 0", func(s *AutoStartSettings) { s.MaxWorking = 0 }, "max_working"},
		{"max working 11", func(s *AutoStartSettings) { s.MaxWorking = 11 }, "max_working"},
		{"unknown model", func(s *AutoStartSettings) { s.Model = "gpt" }, "model"},
		{"unknown effort", func(s *AutoStartSettings) { s.Effort = "extreme" }, "effort"},
		{"unknown mode", func(s *AutoStartSettings) { s.PermissionMode = "yolo" }, "permission_mode"},
		{"unknown backend", func(s *AutoStartSettings) { s.Backend = "gemini" }, "backend"},
		{"claude model with codex", func(s *AutoStartSettings) { s.Backend = "codex"; s.Model = "opus" }, "model"},
		{"fallback without backend", func(s *AutoStartSettings) { s.Fallbacks = []AutoStartBackend{{}} }, "backend"},
		{"fallback unknown backend", func(s *AutoStartSettings) { s.Fallbacks = []AutoStartBackend{{Backend: "gemini"}} }, "backend"},
		{"fallback repeats the empty first", func(s *AutoStartSettings) { s.Fallbacks = []AutoStartBackend{{Backend: "claude"}} }, "twice"},
		{"fallback repeats a fallback", func(s *AutoStartSettings) {
			s.Fallbacks = []AutoStartBackend{{Backend: "codex"}, {Backend: "codex"}}
		}, "twice"},
		{"fallback claude model with codex", func(s *AutoStartSettings) {
			s.Fallbacks = []AutoStartBackend{{Backend: "codex", Model: "opus"}}
		}, "fallback 1: model"},
		{"claude mode with codex", func(s *AutoStartSettings) { s.Backend = "codex"; s.PermissionMode = "auto" }, "permission_mode"},
		{"codex model with claude", func(s *AutoStartSettings) { s.Model = "gpt-5.5" }, "model"},
		{"blank prompt enabled", func(s *AutoStartSettings) { s.Enabled = true; s.Prompt = "  " }, "prompt"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := DefaultAutoStartSettings()
			c.mutate(&s)
			err := s.Validate()
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Validate() = %v, want error containing %q", err, c.want)
			}
		})
	}

	t.Run("defaults are valid", func(t *testing.T) {
		if err := DefaultAutoStartSettings().Validate(); err != nil {
			t.Fatalf("Validate() = %v", err)
		}
	})
	t.Run("blank prompt disabled is valid", func(t *testing.T) {
		s := DefaultAutoStartSettings()
		s.Prompt = ""
		if err := s.Validate(); err != nil {
			t.Fatalf("Validate() = %v", err)
		}
	})
	t.Run("overnight window and empty mode are valid", func(t *testing.T) {
		s := DefaultAutoStartSettings()
		s.Windows = win([]string{"fri", "sat", "sun"}, "23:00", "02:30")
		s.PermissionMode = ""
		s.Model, s.Effort = "opus", "max"
		if err := s.Validate(); err != nil {
			t.Fatalf("Validate() = %v", err)
		}
	})
}

func TestNewAutoStartOverride(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	got, err := NewAutoStartOverride("on", 8, now)
	if err != nil {
		t.Fatalf("NewAutoStartOverride: %v", err)
	}
	if got.Mode != AutoStartOverrideOn || !got.Since.Equal(now) || !got.Until.Equal(now.Add(8*time.Hour)) {
		t.Fatalf("got %+v", got)
	}
	for _, c := range []struct {
		mode  string
		hours int
		want  string
	}{
		{"maybe", 1, "mode"},
		{"", 1, "mode"},
		{"on", 0, "hours"},
		{"off", 25, "hours"},
		{"off", -1, "hours"},
	} {
		if _, err := NewAutoStartOverride(c.mode, c.hours, now); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("(%q, %d): err = %v, want it to mention %q", c.mode, c.hours, err, c.want)
		}
	}
	for _, hours := range []int{1, 24} {
		if _, err := NewAutoStartOverride("off", hours, now); err != nil {
			t.Errorf("hours %d: %v", hours, err)
		}
	}
}

func TestAutoStartSettingsValidateAcceptsCodexChoices(t *testing.T) {
	s := DefaultAutoStartSettings()
	s.Backend, s.Model, s.Effort, s.PermissionMode = AgentBackendCodex, "gpt-5.5", "high", "read-only"
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestAutoStartSettingsChain(t *testing.T) {
	s := DefaultAutoStartSettings()
	s.Model = "opus"
	s.Fallbacks = []AutoStartBackend{{Backend: "codex", Model: "gpt-5.5", PermissionMode: "read-only"}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	got := s.Chain()
	if len(got) != 2 || got[0].Backend != "claude" || got[0].Model != "opus" || got[0].PermissionMode != "auto" ||
		got[1].Backend != "codex" || got[1].Model != "gpt-5.5" {
		t.Errorf("chain = %+v", got)
	}
}
