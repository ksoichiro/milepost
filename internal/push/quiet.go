// Package push sends Web Push notifications for agent sessions that need the
// owner.
package push

import (
	"time"
)

// Silent reports whether now falls inside the quiet window [start, end) read
// in the IANA zone tz. A window whose start is later than its end wraps past
// midnight. Anything unparsable, empty or with start equal to end is no
// window: a notification that is sometimes wrongly loud is better than one
// that is wrongly muted.
func Silent(now time.Time, start, end, tz string) bool {
	if start == "" || end == "" || start == end {
		return false
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return false
	}
	s, err := time.Parse("15:04", start)
	if err != nil {
		return false
	}
	e, err := time.Parse("15:04", end)
	if err != nil {
		return false
	}
	local := now.In(loc)
	cur := local.Hour()*60 + local.Minute()
	sm := s.Hour()*60 + s.Minute()
	em := e.Hour()*60 + e.Minute()
	if sm < em {
		return cur >= sm && cur < em
	}
	return cur >= sm || cur < em
}
