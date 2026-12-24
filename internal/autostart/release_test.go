package autostart

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// outside is a fixture at Monday 12:00, six hours after the window closed.
func outside(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.now = f.now.Add(10 * time.Hour)
	return f
}

func (f *fixture) release(numbers ...int64) {
	for _, n := range numbers {
		f.st.released = append(f.st.released, model.AutoStartCandidate{
			DisplayID: model.DisplayID{Prefix: "FUDA", Number: n}, Title: "T", Prefix: "FUDA", RepoPath: f.repo, ReleasedBy: "FUDA-9"})
	}
}

func TestReleasedTaskStartsOutsideWindow(t *testing.T) {
	f := outside(t)
	f.add(5) // an ordinary Todo task keeps waiting for the window
	f.release(1)
	f.tick(1)
	f.wantStarts("FUDA-1")
	if in := f.starter.calls[0].in; in.ReleasedBy != "FUDA-9" || in.Trigger != model.AgentTriggerSchedule || in.Model != "sonnet" {
		t.Errorf("start input = %+v", in)
	}
	f.tick(3)
	f.wantStarts("FUDA-1")
}

func TestReleasedTasksStartOnePerTickUpToMax(t *testing.T) {
	f := outside(t)
	f.st.settings.MaxWorking = 2
	f.release(1, 2, 3)
	f.tick(1)
	f.wantStarts("FUDA-1")
	f.tick(3)
	f.wantStarts("FUDA-1", "FUDA-2")
	// A free slot lets the waiting one start.
	f.st.working = 1
	f.tick(1)
	f.wantStarts("FUDA-1", "FUDA-2", "FUDA-3")
}

func TestReleasedTaskWaits(t *testing.T) {
	for name, set := range map[string]func(*fixture){
		"auto start off": func(f *fixture) { f.st.settings.Enabled = false },
		"manual off":     func(f *fixture) { f.setOverride(model.AutoStartOverrideOff, time.Hour, time.Hour) },
		"unavailable":    func(f *fixture) { f.reason = "claude not found" },
		"usage limit":    func(f *fixture) { f.st.rejected = true },
		"reserved for a resume": func(f *fixture) {
			f.st.resumes = []model.AgentResumeCandidate{{ResumeAt: f.now.Add(-time.Minute)}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := outside(t)
			set(f)
			f.release(1)
			f.tick(2)
			f.wantStarts()
		})
	}
}

func TestReleasedTaskFailureIsNotRepeated(t *testing.T) {
	f := outside(t)
	f.failing("FUDA-1")
	f.release(1)
	f.tick(3)
	f.wantStarts("FUDA-1")
	if got := fmt.Sprint(f.st.dropped); got != "[FUDA-1]" {
		t.Errorf("dropped = %s", got)
	}
	if got := fmt.Sprint(f.st.comments); strings.Count(got, "Auto start failed: boom") != 1 {
		t.Errorf("comments = %s", got)
	}
}

// Inside a window the ordinary candidates are used, released or not.
func TestReleaseIsNotUsedInsideWindow(t *testing.T) {
	f := newFixture(t)
	f.release(1)
	f.add(2)
	f.tick(1)
	f.wantStarts("FUDA-2")
	if in := f.starter.calls[0].in; in.ReleasedBy != "" {
		t.Errorf("ReleasedBy = %q", in.ReleasedBy)
	}
}

func TestGapPeriod(t *testing.T) {
	loc := tokyo(t)
	at := func(day, h int) time.Time { return time.Date(2026, 11, 2+day, h, 0, 0, 0, loc) }
	windows := []model.AutoStartWindow{
		{Days: allDays, Start: "22:00", End: "02:00"},
		{Days: []string{"mon"}, Start: "10:00", End: "12:00"},
	}
	for _, tt := range []struct {
		name            string
		windows         []model.AutoStartWindow
		now, start, end time.Time
	}{
		{"no windows", nil, at(0, 5), at(0, 0), at(1, 0)},
		{"after an overnight window", windows, at(0, 5), at(0, 2), at(0, 10)},
		{"at the exclusive end", windows, at(0, 12), at(0, 12), at(0, 22)},
		{"no window by day", windows, at(1, 9), at(1, 2), at(1, 22)},
	} {
		start, end := gapPeriod(tt.windows, tt.now)
		if !start.Equal(tt.start) || !end.Equal(tt.end) {
			t.Errorf("%s: gapPeriod = %v, %v, want %v, %v", tt.name, start, end, tt.start, tt.end)
		}
	}
}
