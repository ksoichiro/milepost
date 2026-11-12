package codex

import "encoding/json"

// Codex reports plan usage as a primary and a secondary window, each with its
// length in minutes. The store and the web UI know two windows, named after
// Claude's, so a window is filed by its length: 300 minutes is five_hour and
// 10080 minutes is seven_day. A window of any other length is not shown,
// rather than shown under a wrong name.
const (
	fiveHourMins = 300
	sevenDayMins = 10080
)

type limitWindow struct {
	UsedPercent        float64  `json:"usedPercent"`
	WindowDurationMins *float64 `json:"windowDurationMins"`
	ResetsAt           *float64 `json:"resetsAt"`
}

// limitState is the newest plan usage. account/rateLimits/updated is sparse
// ("merge available values into the most recent snapshot"), so a window that
// an update leaves out keeps its earlier value.
type limitState struct {
	primary, secondary *limitWindow
}

func (l *limitState) merge(raw json.RawMessage) {
	var s struct {
		Primary   *limitWindow `json:"primary"`
		Secondary *limitWindow `json:"secondary"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return
	}
	if s.Primary == nil && s.Secondary == nil {
		return
	}
	if s.Primary != nil {
		l.primary = s.Primary
	}
	if s.Secondary != nil {
		l.secondary = s.Secondary
	}
}

// emitRateLimit writes the snapshot as the rate_limit_event claude prints, so
// the store derives the meters, the resume time and the push from it exactly
// as it does for Claude. The status is rejected while a window is used up and
// says when it resets. Without a reset time the event stays allowed: the store
// would guess a time, and an unreadable reset time means no automatic resume.
func (t *translator) emitRateLimit(b *batch) {
	info := t.limits.info()
	if info == nil {
		return
	}
	b.emit(obj{"type": "rate_limit_event", "rate_limit_info": info, "session_id": t.threadID})
}

// info is the rate_limit_info of the snapshot, nil when no window is known.
func (l *limitState) info() obj {
	windows := obj{}
	status, resetsAt, limitType := "allowed", 0.0, ""
	for _, w := range []*limitWindow{l.primary, l.secondary} {
		if w == nil || w.WindowDurationMins == nil {
			continue
		}
		name := ""
		switch int64(*w.WindowDurationMins) {
		case fiveHourMins:
			name = "five_hour"
		case sevenDayMins:
			name = "seven_day"
		default:
			continue
		}
		ws := "allowed"
		var at float64
		if w.ResetsAt != nil {
			at = *w.ResetsAt
		}
		if w.UsedPercent >= 100 && at > 0 {
			ws = "rejected"
			// With both windows used up, the later reset ends the limit.
			if at >= resetsAt {
				resetsAt, limitType = at, name
			}
			status = "rejected"
		}
		windows[name] = obj{"utilization": w.UsedPercent / 100, "resetsAt": at, "status": ws}
	}
	if len(windows) == 0 {
		return nil
	}
	info := obj{"status": status, "unifiedWindows": windows}
	if status == "rejected" {
		info["resetsAt"] = resetsAt
		if limitType != "" {
			info["rateLimitType"] = limitType
		}
	}
	return info
}
