package push

import (
	"testing"
	"time"
)

func TestSilent(t *testing.T) {
	// 2026-11-01 14:30 UTC is 23:30 in Tokyo.
	at := func(h, m int) time.Time { return time.Date(2026, 11, 1, h, m, 0, 0, time.UTC) }
	tests := []struct {
		name           string
		now            time.Time
		start, end, tz string
		want           bool
	}{
		{"no window", at(12, 0), "", "", "", false},
		{"equal start and end", at(12, 0), "10:00", "10:00", "UTC", false},
		{"inside", at(12, 0), "10:00", "14:00", "UTC", true},
		{"start inclusive", at(10, 0), "10:00", "14:00", "UTC", true},
		{"end exclusive", at(14, 0), "10:00", "14:00", "UTC", false},
		{"before", at(9, 59), "10:00", "14:00", "UTC", false},
		{"wrap at 23:30", at(23, 30), "22:00", "07:00", "UTC", true},
		{"wrap at 06:59", at(6, 59), "22:00", "07:00", "UTC", true},
		{"wrap at 07:00", at(7, 0), "22:00", "07:00", "UTC", false},
		{"wrap outside", at(12, 0), "22:00", "07:00", "UTC", false},
		{"zone inside for Tokyo", at(14, 30), "22:00", "07:00", "Asia/Tokyo", true},
		{"zone outside for UTC", at(14, 30), "22:00", "07:00", "UTC", false},
		{"bad zone is no window", at(23, 30), "22:00", "07:00", "Nowhere/Land", false},
		{"bad time is no window", at(23, 30), "xx", "07:00", "UTC", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Silent(tt.now, tt.start, tt.end, tt.tz); got != tt.want {
				t.Fatalf("Silent = %v, want %v", got, tt.want)
			}
		})
	}
}
