package cron

import (
	"testing"
	"time"
)

func mustParse(t *testing.T, expr string) *Schedule {
	t.Helper()
	s, err := Parse(expr)
	if err != nil {
		t.Fatalf("Parse(%q): %v", expr, err)
	}
	return s
}

func at(t *testing.T, loc *time.Location, v string) time.Time {
	t.Helper()
	x, err := time.ParseInLocation("2006-01-02 15:04", v, loc)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestParseInvalid(t *testing.T) {
	for _, expr := range []string{
		"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *",
		"* * 32 * *", "* * * 0 *", "* * * 13 *", "* * * * 8", "5-1 * * * *",
		"*/0 * * * *", "a * * * *", "1,,2 * * * *", "@daily", "* * * JAN *",
		"-1 * * * *", "1- * * * *", "*/ * * * *",
	} {
		if _, err := Parse(expr); err == nil {
			t.Errorf("Parse(%q) succeeded, want error", expr)
		}
	}
}

func TestNext(t *testing.T) {
	loc := time.UTC
	cases := []struct {
		expr, after, want string
	}{
		{"* * * * *", "2026-11-13 10:00", "2026-11-13 10:01"},
		{"0 9 * * *", "2026-11-13 09:00", "2026-11-14 09:00"},
		{"0 9 * * *", "2026-11-13 08:59", "2026-11-13 09:00"},
		{"*/15 * * * *", "2026-11-13 10:01", "2026-11-13 10:15"},
		{"10-20/5 * * * *", "2026-11-13 10:16", "2026-11-13 10:20"},
		{"0 0 1,15 * *", "2026-11-02 00:00", "2026-11-15 00:00"},
		{"0 0 31 * *", "2026-11-01 00:00", "2026-12-31 00:00"},
		{"0 0 29 2 *", "2026-03-01 00:00", "2028-02-29 00:00"},
		// 2026-11-13 is a Friday. Monday is 1, Sunday 0 or 7.
		{"0 9 * * 1", "2026-11-13 00:00", "2026-11-16 09:00"},
		{"0 9 * * 7", "2026-11-13 00:00", "2026-11-15 09:00"},
		{"0 9 * * 0", "2026-11-13 00:00", "2026-11-15 09:00"},
		{"0 9 * * 1-5", "2026-11-13 09:00", "2026-11-16 09:00"},
		// Day of month and day of week both restricted: either matches.
		{"0 0 20 * 1", "2026-11-13 00:00", "2026-11-16 00:00"},
		{"0 0 14 * 1", "2026-11-13 00:00", "2026-11-14 00:00"},
		// A restricted day of week with * day of month uses the weekday only.
		{"0 0 * * 6", "2026-11-13 00:00", "2026-11-14 00:00"},
		{"30 23 31 12 *", "2026-12-31 23:30", "2027-12-31 23:30"},
	}
	for _, c := range cases {
		s := mustParse(t, c.expr)
		got := s.Next(at(t, loc, c.after))
		if want := at(t, loc, c.want); !got.Equal(want) {
			t.Errorf("%q Next(%s) = %s, want %s", c.expr, c.after, got.Format("2006-01-02 15:04"), c.want)
		}
	}
}

func TestNextIgnoresSeconds(t *testing.T) {
	s := mustParse(t, "* * * * *")
	after := time.Date(2026, 11, 13, 10, 0, 30, 5, time.UTC)
	if got, want := s.Next(after), time.Date(2026, 11, 13, 10, 1, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("Next = %s, want %s", got, want)
	}
}

func TestNextSkipsDSTGap(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata")
	}
	// 2026-03-08 02:30 does not exist in New York; the next day has it.
	s := mustParse(t, "30 2 * * *")
	got := s.Next(at(t, loc, "2026-03-07 03:00"))
	if want := at(t, loc, "2026-03-09 02:30"); !got.Equal(want) {
		t.Errorf("Next = %s, want %s", got, want)
	}
}

func TestNextNeverMatches(t *testing.T) {
	s := mustParse(t, "0 0 31 2 *")
	if got := s.Next(at(t, time.UTC, "2026-01-01 00:00")); !got.IsZero() {
		t.Errorf("Next = %s, want zero", got)
	}
}

func TestLatest(t *testing.T) {
	loc := time.UTC
	s := mustParse(t, "0 * * * *")
	slot, ok := s.Latest(at(t, loc, "2026-11-13 10:00"), at(t, loc, "2026-11-13 10:59"))
	if ok {
		t.Fatalf("Latest found %s, want none", slot)
	}
	slot, ok = s.Latest(at(t, loc, "2026-11-13 10:00"), at(t, loc, "2026-11-13 11:00"))
	if !ok || !slot.Equal(at(t, loc, "2026-11-13 11:00")) {
		t.Fatalf("Latest = %s %v, want 11:00", slot, ok)
	}
	// Many missed slots: only the last one counts.
	slot, ok = s.Latest(at(t, loc, "2026-11-01 10:00"), at(t, loc, "2026-11-13 15:30"))
	if !ok || !slot.Equal(at(t, loc, "2026-11-13 15:00")) {
		t.Fatalf("Latest = %s %v, want 2026-11-13 15:00", slot, ok)
	}
	// Every minute over a year of downtime still ends quickly.
	m := mustParse(t, "* * * * *")
	slot, ok = m.Latest(at(t, loc, "2025-11-13 10:00"), at(t, loc, "2026-11-13 10:00"))
	if !ok || !slot.Equal(at(t, loc, "2026-11-13 10:00")) {
		t.Fatalf("Latest = %s %v, want 2026-11-13 10:00", slot, ok)
	}
}

func TestNextN(t *testing.T) {
	s := mustParse(t, "0 9 * * 1")
	got := s.NextN(at(t, time.UTC, "2026-11-13 00:00"), 3)
	want := []string{"2026-11-16 09:00", "2026-11-23 09:00", "2026-11-30 09:00"}
	if len(got) != len(want) {
		t.Fatalf("NextN = %v", got)
	}
	for i := range want {
		if !got[i].Equal(at(t, time.UTC, want[i])) {
			t.Errorf("NextN[%d] = %s, want %s", i, got[i], want[i])
		}
	}
}
