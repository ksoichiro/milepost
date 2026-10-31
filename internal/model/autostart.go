package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// AutoStartWindow is a weekly time window in which the scheduler may start
// agent sessions. Days are lowercase weekday keys (mon..sun), Start and End
// are "HH:MM" in the server's local time zone.
type AutoStartWindow struct {
	Days  []string `json:"days"`
	Start string   `json:"start"`
	End   string   `json:"end"`
}

// Option lists shared by the start dialog, agent.Start and the auto start
// setting, so there is one place to add a value. The empty string (Claude
// Code default) is accepted separately.
var (
	AgentModels          = []string{"", "fable", "opus", "sonnet", "haiku"}
	AgentEfforts         = []string{"", "low", "medium", "high", "xhigh", "max"}
	AgentPermissionModes = []string{"auto", "acceptEdits", "manual", "plan"}
)

const (
	MinAutoStartMaxWorking = 1
	MaxAutoStartMaxWorking = 10

	DefaultAutoStartPrompt         = "{id} をやって"
	DefaultAutoStartPermissionMode = "auto"
)

var autoStartDays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// AutoStartSettings is the server-wide agent auto start setting, stored as
// JSON under the agent_auto_start key.
type AutoStartSettings struct {
	Enabled        bool              `json:"enabled"`
	Windows        []AutoStartWindow `json:"windows"`
	MaxWorking     int               `json:"max_working"`
	ProjectIDs     []string          `json:"project_ids"`
	Prompt         string            `json:"prompt"`
	Model          string            `json:"model"`
	Effort         string            `json:"effort"`
	PermissionMode string            `json:"permission_mode"`
	AppURL         string            `json:"app_url"`
}

// DefaultAutoStartSettings is what is used until the owner saves a value.
func DefaultAutoStartSettings() AutoStartSettings {
	return AutoStartSettings{
		Windows:        []AutoStartWindow{},
		MaxWorking:     MinAutoStartMaxWorking,
		ProjectIDs:     []string{},
		Prompt:         DefaultAutoStartPrompt,
		PermissionMode: DefaultAutoStartPermissionMode,
	}
}

// Validate checks the setting. The error message is plain; the store wraps
// it in ErrInvalid.
func (s AutoStartSettings) Validate() error {
	for i, w := range s.Windows {
		if len(w.Days) == 0 {
			return fmt.Errorf("window %d: at least one day is required", i+1)
		}
		for _, d := range w.Days {
			if !slices.Contains(autoStartDays, d) {
				return fmt.Errorf("window %d: unknown day %q", i+1, d)
			}
		}
		if !validClock(w.Start) {
			return fmt.Errorf("window %d: start %q must be HH:MM", i+1, w.Start)
		}
		if !validClock(w.End) {
			return fmt.Errorf("window %d: end %q must be HH:MM", i+1, w.End)
		}
		if w.Start == w.End {
			return fmt.Errorf("window %d: start and end must be different", i+1)
		}
	}
	if s.MaxWorking < MinAutoStartMaxWorking || s.MaxWorking > MaxAutoStartMaxWorking {
		return fmt.Errorf("max_working must be between %d and %d", MinAutoStartMaxWorking, MaxAutoStartMaxWorking)
	}
	if !slices.Contains(AgentModels, s.Model) {
		return fmt.Errorf("model must be one of %s", strings.Join(AgentModels[1:], ", "))
	}
	if !slices.Contains(AgentEfforts, s.Effort) {
		return fmt.Errorf("effort must be one of %s", strings.Join(AgentEfforts[1:], ", "))
	}
	// "" is accepted like agent.Start does (Claude Code default).
	if s.PermissionMode != "" && !slices.Contains(AgentPermissionModes, s.PermissionMode) {
		return fmt.Errorf("permission_mode must be one of %s", strings.Join(AgentPermissionModes, ", "))
	}
	if s.Enabled && strings.TrimSpace(s.Prompt) == "" {
		return errors.New("prompt must not be blank when enabled")
	}
	return nil
}

// validClock reports whether s is "HH:MM" from 00:00 to 23:59.
func validClock(s string) bool {
	if len(s) != 5 {
		return false
	}
	_, err := time.Parse("15:04", s)
	return err == nil
}

// AutoStartCandidate is a task the scheduler may start an agent session on.
type AutoStartCandidate struct {
	DisplayID DisplayID
	Title     string
	Prefix    string
	RepoPath  string
}

// Auto start states for the status line.
const (
	AutoStartOff         = "off"
	AutoStartActive      = "active"
	AutoStartStopped     = "stopped"
	AutoStartWaiting     = "waiting"
	AutoStartUnavailable = "unavailable"
)

// AutoStartStatus is the scheduler's state shown under the setting. waiting
// is outside any period, stopped is a period stopped by the usage limit or
// the backstop of failed starts.
type AutoStartStatus struct {
	State      string     `json:"state" enum:"off,active,stopped,waiting,unavailable"`
	Until      *time.Time `json:"until"`
	Next       *time.Time `json:"next"`
	Working    int        `json:"working"`
	MaxWorking int        `json:"max_working"`
	Reason     string     `json:"reason"`
	// The zone the windows are evaluated in, so the form can name it and show
	// the times in it instead of the browser's zone.
	TimeZone         string `json:"time_zone"`
	UTCOffsetMinutes int    `json:"utc_offset_minutes"`
}

// ZoneOf returns the zone abbreviation and UTC offset in minutes at t.
func ZoneOf(t time.Time) (string, int) {
	name, offset := t.Zone()
	return name, offset / 60
}
