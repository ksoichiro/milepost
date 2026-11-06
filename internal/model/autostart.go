package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// AutoStartWindow is a weekly time window in which the scheduler may start
// agent sessions. Days are lowercase weekday keys (mon..sun), Start and End
// are "HH:MM" in the server's local time zone.
type AutoStartWindow struct {
	Days  []string `json:"days"`
	Start string   `json:"start"`
	End   string   `json:"end"`
}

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
	Backend        string            `json:"backend" enum:",claude,codex" doc:"The CLI that runs the sessions; empty means claude"`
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
	// The option lists live in agentdefaults.go; "" is the backend's default.
	if _, err := NormalizeAgentBackend(s.Backend); err != nil {
		return err
	}
	c := AgentChoicesFor(s.Backend)
	if s.Model != "" && !slices.Contains(c.Models, s.Model) {
		return fmt.Errorf("model must be one of %s", strings.Join(c.Models, ", "))
	}
	if s.Effort != "" && !slices.Contains(c.Efforts, s.Effort) {
		return fmt.Errorf("effort must be one of %s", strings.Join(c.Efforts, ", "))
	}
	if s.PermissionMode != "" && !slices.Contains(c.Modes, s.PermissionMode) {
		return fmt.Errorf("permission_mode must be one of %s", strings.Join(c.Modes, ", "))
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

// Modes of a manual override of agent auto start.
const (
	AutoStartOverrideOn  = "on"
	AutoStartOverrideOff = "off"

	MinAutoStartOverrideHours = 1
	MaxAutoStartOverrideHours = 24
)

// AutoStartOverride forces auto start on or off from Since to Until whatever
// the windows say. It always ends: there is no override without an end.
type AutoStartOverride struct {
	Mode  string    `json:"mode" enum:"on,off"`
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
}

// SetAutoStartOverrideInput is the body of the request that sets the override.
type SetAutoStartOverrideInput struct {
	Mode  string `json:"mode" enum:"on,off"`
	Hours int    `json:"hours" minimum:"1" maximum:"24" doc:"Whole hours until the override ends"`
}

// NewAutoStartOverride returns the override that starts at now and lasts the
// given whole hours. The error message is plain; callers wrap it in ErrInvalid.
func NewAutoStartOverride(mode string, hours int, now time.Time) (AutoStartOverride, error) {
	if mode != AutoStartOverrideOn && mode != AutoStartOverrideOff {
		return AutoStartOverride{}, fmt.Errorf("mode must be %s or %s", AutoStartOverrideOn, AutoStartOverrideOff)
	}
	if hours < MinAutoStartOverrideHours || hours > MaxAutoStartOverrideHours {
		return AutoStartOverride{}, fmt.Errorf("hours must be between %d and %d", MinAutoStartOverrideHours, MaxAutoStartOverrideHours)
	}
	return AutoStartOverride{Mode: mode, Since: now, Until: now.Add(time.Duration(hours) * time.Hour)}, nil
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
	// Override is the manual on or off in force, or nil.
	Override *AutoStartOverride `json:"override"`
	// The zone the windows are evaluated in, so the form can name it and show
	// the times in it instead of the browser's zone.
	TimeZone         string `json:"time_zone"`
	UTCOffsetMinutes int    `json:"utc_offset_minutes"`
}

// TransformSchema declares the override nullable. Huma leaves a pointer to a
// struct as a bare $ref, so the generated TypeScript would not allow the null
// the API returns.
func (AutoStartStatus) TransformSchema(r huma.Registry, s *huma.Schema) *huma.Schema {
	target := s
	if s.Ref != "" {
		target = r.SchemaFromRef(s.Ref)
	}
	if p := target.Properties["override"]; p != nil && p.Ref != "" {
		target.Properties["override"] = &huma.Schema{OneOf: []*huma.Schema{p, {Type: "null"}}}
	}
	return s
}

// ZoneOf returns the zone abbreviation and UTC offset in minutes at t.
func ZoneOf(t time.Time) (string, int) {
	name, offset := t.Zone()
	return name, offset / 60
}
