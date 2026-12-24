// Package autostart holds the pure time math and the scheduler that starts
// agent sessions on todo tasks inside owner-set weekly windows.
package autostart

import (
	"sort"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

var weekdayKeys = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday,
	"wed": time.Wednesday, "thu": time.Thursday, "fri": time.Friday,
	"sat": time.Saturday,
}

type period struct{ start, end time.Time }

// parseClock splits "HH:MM" into hour and minute.
func parseClock(s string) (h, m int, ok bool) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

// periods builds the merged periods for the days around now. Nine days
// (yesterday to now+7) cover a window that started yesterday and runs past
// midnight, and a next start a full week away. Windows that cannot be parsed
// are skipped: validation happens when settings are saved.
func periods(windows []model.AutoStartWindow, now time.Time) []period {
	loc := now.Location()
	var occ []period
	for _, w := range windows {
		sh, sm, ok1 := parseClock(w.Start)
		eh, em, ok2 := parseClock(w.End)
		if !ok1 || !ok2 {
			continue
		}
		days := map[time.Weekday]bool{}
		for _, d := range w.Days {
			if wd, ok := weekdayKeys[d]; ok {
				days[wd] = true
			}
		}
		for off := -1; off <= 7; off++ {
			// time.Date normalizes day overflow, so DST-safe and month-safe.
			start := time.Date(now.Year(), now.Month(), now.Day()+off, sh, sm, 0, 0, loc)
			if !days[start.Weekday()] {
				continue
			}
			end := time.Date(start.Year(), start.Month(), start.Day(), eh, em, 0, 0, loc)
			if !end.After(start) {
				end = time.Date(start.Year(), start.Month(), start.Day()+1, eh, em, 0, 0, loc)
			}
			occ = append(occ, period{start, end})
		}
	}
	sort.Slice(occ, func(i, j int) bool { return occ[i].start.Before(occ[j].start) })
	var merged []period
	for _, p := range occ {
		if n := len(merged); n > 0 && !p.start.After(merged[n-1].end) {
			if p.end.After(merged[n-1].end) {
				merged[n-1].end = p.end
			}
			continue
		}
		merged = append(merged, p)
	}
	return merged
}

// ActivePeriod returns the merged period containing now (start inclusive,
// end exclusive).
func ActivePeriod(windows []model.AutoStartWindow, now time.Time) (start, end time.Time, ok bool) {
	for _, p := range periods(windows, now) {
		if !now.Before(p.start) && now.Before(p.end) {
			return p.start, p.end, true
		}
	}
	return time.Time{}, time.Time{}, false
}

// NextStart returns the start of the first merged period that begins after now.
func NextStart(windows []model.AutoStartWindow, now time.Time) (time.Time, bool) {
	for _, p := range periods(windows, now) {
		if p.start.After(now) {
			return p.start, true
		}
	}
	return time.Time{}, false
}

// gapPeriod returns the period outside every window that contains now. It is
// also cut at midnight, so that a stop or a tried mark lasts a day at most
// when no window is near.
func gapPeriod(windows []model.AutoStartWindow, now time.Time) (start, end time.Time) {
	start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	end = time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	for _, p := range periods(windows, now) {
		if !p.end.After(now) && p.end.After(start) {
			start = p.end
		}
		if p.start.After(now) && p.start.Before(end) {
			end = p.start
		}
	}
	return start, end
}
