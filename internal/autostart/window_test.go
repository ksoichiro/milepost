package autostart

import (
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func tokyo(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

var allDays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

func TestActivePeriod(t *testing.T) {
	loc := tokyo(t)
	at := func(day int, h, m int) time.Time {
		// 2026-11-02 is a Monday.
		return time.Date(2026, 11, 2+day, h, m, 0, 0, loc)
	}
	base := []model.AutoStartWindow{
		{Days: allDays, Start: "01:00", End: "06:00"},
		{Days: []string{"mon", "tue", "wed", "thu", "fri"}, Start: "10:00", End: "18:00"},
	}
	tests := []struct {
		name       string
		windows    []model.AutoStartWindow
		now        time.Time
		ok         bool
		start, end time.Time
	}{
		{"start inclusive", base, at(0, 1, 0), true, at(0, 1, 0), at(0, 6, 0)},
		{"end exclusive", base, at(0, 6, 0), false, time.Time{}, time.Time{}},
		{"daytime", base, at(0, 12, 0), true, at(0, 10, 0), at(0, 18, 0)},
		{"saturday daytime", base, at(5, 12, 0), false, time.Time{}, time.Time{}},
		{
			"past midnight active", []model.AutoStartWindow{{Days: []string{"fri"}, Start: "23:00", End: "05:00"}},
			at(5, 2, 0), true, at(4, 23, 0), at(5, 5, 0),
		},
		{
			"past midnight end exclusive", []model.AutoStartWindow{{Days: []string{"fri"}, Start: "23:00", End: "05:00"}},
			at(5, 5, 0), false, time.Time{}, time.Time{},
		},
		{
			"overlap merges", []model.AutoStartWindow{
				{Days: []string{"mon"}, Start: "01:00", End: "06:00"},
				{Days: []string{"mon"}, Start: "03:00", End: "08:00"},
			},
			at(0, 2, 0), true, at(0, 1, 0), at(0, 8, 0),
		},
		{
			"touching merges", []model.AutoStartWindow{
				{Days: []string{"mon"}, Start: "01:00", End: "03:00"},
				{Days: []string{"mon"}, Start: "03:00", End: "05:00"},
			},
			at(0, 2, 0), true, at(0, 1, 0), at(0, 5, 0),
		},
		{
			"end at midnight", []model.AutoStartWindow{{Days: []string{"mon"}, Start: "22:00", End: "00:00"}},
			at(0, 23, 59), true, at(0, 22, 0), at(1, 0, 0),
		},
		{
			"end at midnight exclusive", []model.AutoStartWindow{{Days: []string{"mon"}, Start: "22:00", End: "00:00"}},
			at(1, 0, 0), false, time.Time{}, time.Time{},
		},
		{
			// Windows covering every hour make one period over all the days
			// computed (yesterday to a week ahead), so its start moves at
			// each midnight and the tried marks of such a schedule last a day.
			"whole day is one period", []model.AutoStartWindow{
				{Days: allDays, Start: "00:00", End: "12:00"},
				{Days: allDays, Start: "12:00", End: "00:00"},
			},
			at(2, 15, 0), true, at(1, 0, 0), at(10, 0, 0),
		},
		{
			"unparseable skipped", []model.AutoStartWindow{{Days: []string{"mon"}, Start: "xx", End: "05:00"}},
			at(0, 2, 0), false, time.Time{}, time.Time{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, e, ok := ActivePeriod(tt.windows, tt.now)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if !ok {
				return
			}
			if !s.Equal(tt.start) || !e.Equal(tt.end) {
				t.Errorf("period = %v - %v, want %v - %v", s, e, tt.start, tt.end)
			}
		})
	}
}

func TestNextStart(t *testing.T) {
	loc := tokyo(t)
	base := []model.AutoStartWindow{
		{Days: allDays, Start: "01:00", End: "06:00"},
		{Days: []string{"mon", "tue", "wed", "thu", "fri"}, Start: "10:00", End: "18:00"},
	}
	sat := time.Date(2026, 11, 7, 12, 0, 0, 0, loc)
	got, ok := NextStart(base, sat)
	want := time.Date(2026, 11, 8, 1, 0, 0, 0, loc)
	if !ok || !got.Equal(want) {
		t.Errorf("NextStart = %v, %v, want %v", got, ok, want)
	}
	if _, ok := NextStart(nil, sat); ok {
		t.Error("NextStart with no windows: ok = true")
	}
	// A single weekly window whose next start is a week away.
	weekly := []model.AutoStartWindow{{Days: []string{"mon"}, Start: "01:00", End: "02:00"}}
	mon := time.Date(2026, 11, 2, 1, 30, 0, 0, loc)
	got, ok = NextStart(weekly, mon)
	want = time.Date(2026, 11, 9, 1, 0, 0, 0, loc)
	if !ok || !got.Equal(want) {
		t.Errorf("weekly NextStart = %v, %v, want %v", got, ok, want)
	}
}
