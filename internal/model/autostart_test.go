package model

import (
	"strings"
	"testing"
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
