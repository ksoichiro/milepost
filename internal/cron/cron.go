// Package cron parses five-field cron expressions (minute, hour, day of
// month, month, day of week) and finds the slots they match.
package cron

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is a parsed expression. Each field is a bit set of allowed values.
type Schedule struct {
	minute, hour, dom, month, dow uint64
	// domStar and dowStar record a field written with a leading "*". As in
	// standard cron, a day matches both day fields when either starts with
	// "*", and either one when both are restricted.
	domStar, dowStar bool
}

type field struct {
	name     string
	min, max int
}

var fields = [5]field{
	{"minute", 0, 59},
	{"hour", 0, 23},
	{"day of month", 1, 31},
	{"month", 1, 12},
	{"day of week", 0, 7},
}

// Parse parses an expression of five space-separated fields. Each field takes
// "*", a number, a range "a-b", a step "*/n" or "a-b/n", or a comma list of
// those. Day of week 7 is Sunday like 0.
func Parse(expr string) (*Schedule, error) {
	parts := strings.Fields(expr)
	if len(parts) != 5 {
		return nil, fmt.Errorf("cron expression needs 5 fields (minute hour day month weekday), got %d", len(parts))
	}
	var sets [5]uint64
	for i, p := range parts {
		set, err := parseField(p, fields[i])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fields[i].name, err)
		}
		sets[i] = set
	}
	if sets[4]&(1<<7) != 0 {
		sets[4] |= 1
	}
	return &Schedule{
		minute: sets[0], hour: sets[1], dom: sets[2], month: sets[3], dow: sets[4],
		domStar: strings.HasPrefix(parts[2], "*"),
		dowStar: strings.HasPrefix(parts[4], "*"),
	}, nil
}

func parseField(s string, f field) (uint64, error) {
	var set uint64
	for item := range strings.SplitSeq(s, ",") {
		if item == "" {
			return 0, errors.New("empty list item")
		}
		rng, stepStr, hasStep := strings.Cut(item, "/")
		lo, hi := f.min, f.max
		if rng != "*" {
			a, b, isRange := strings.Cut(rng, "-")
			var err error
			if lo, err = parseNum(a, f); err != nil {
				return 0, err
			}
			hi = lo
			if isRange {
				if hi, err = parseNum(b, f); err != nil {
					return 0, err
				}
				if hi < lo {
					return 0, fmt.Errorf("range %s goes backwards", rng)
				}
			} else if hasStep {
				// "5/10" means from 5 to the end in steps of 10.
				hi = f.max
			}
		}
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 {
				return 0, fmt.Errorf("step %q must be a positive number", stepStr)
			}
			step = n
		}
		for v := lo; v <= hi; v += step {
			set |= 1 << v
		}
	}
	return set, nil
}

func parseNum(s string, f field) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || s == "" || s[0] == '+' || s[0] == '-' {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	if n < f.min || n > f.max {
		return 0, fmt.Errorf("%d is outside %d-%d", n, f.min, f.max)
	}
	return n, nil
}

func (s *Schedule) dayMatches(t time.Time) bool {
	dom := s.dom&(1<<t.Day()) != 0
	dow := s.dow&(1<<int(t.Weekday())) != 0
	if s.domStar || s.dowStar {
		return dom && dow
	}
	return dom || dow
}

// searchLimit bounds the search for an expression that never matches, such
// as February 31.
const searchLimit = 5 * 366 * 24 * time.Hour

// Next returns the first slot strictly after the given time, in its location,
// or the zero time when there is none within five years.
func (s *Schedule) Next(after time.Time) time.Time {
	loc := after.Location()
	t := after.Truncate(time.Minute).Add(time.Minute)
	end := after.Add(searchLimit)
	for t.Before(end) {
		y, mo, d := t.Date()
		var nt time.Time
		switch {
		case s.month&(1<<int(mo)) == 0:
			nt = time.Date(y, mo+1, 1, 0, 0, 0, 0, loc)
		case !s.dayMatches(t):
			nt = time.Date(y, mo, d+1, 0, 0, 0, 0, loc)
		case s.hour&(1<<t.Hour()) == 0:
			nt = time.Date(y, mo, d, t.Hour()+1, 0, 0, 0, loc)
		case s.minute&(1<<t.Minute()) == 0:
			nt = t.Add(time.Minute)
		default:
			return t
		}
		// A wall clock time inside a DST gap can normalize to an earlier
		// instant; step by a minute there so the search always moves on.
		if !nt.After(t) {
			nt = t.Add(time.Minute)
		}
		t = nt
	}
	return time.Time{}
}

// NextN returns up to n slots after the given time.
func (s *Schedule) NextN(after time.Time, n int) []time.Time {
	out := make([]time.Time, 0, n)
	for len(out) < n {
		after = s.Next(after)
		if after.IsZero() {
			break
		}
		out = append(out, after)
	}
	return out
}

// Latest returns the last slot in (after, now] and whether there is one. It
// searches backwards from now, so a long gap costs no more than a short one.
func (s *Schedule) Latest(after, now time.Time) (time.Time, bool) {
	loc := now.Location()
	t := now.Truncate(time.Minute)
	for t.After(after) {
		y, mo, d := t.Date()
		var nt time.Time
		switch {
		case s.month&(1<<int(mo)) == 0:
			nt = time.Date(y, mo, 1, 0, 0, 0, 0, loc).Add(-time.Minute)
		case !s.dayMatches(t):
			nt = time.Date(y, mo, d, 0, 0, 0, 0, loc).Add(-time.Minute)
		case s.hour&(1<<t.Hour()) == 0:
			nt = time.Date(y, mo, d, t.Hour(), 0, 0, 0, loc).Add(-time.Minute)
		case s.minute&(1<<t.Minute()) == 0:
			nt = t.Add(-time.Minute)
		default:
			return t, true
		}
		// See Next: around a DST change the wall clock can jump the wrong way.
		if !nt.Before(t) {
			nt = t.Add(-time.Minute)
		}
		t = nt
	}
	return time.Time{}, false
}
