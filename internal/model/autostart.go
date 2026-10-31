package model

// AutoStartWindow is a weekly time window in which the scheduler may start
// agent sessions. Days are lowercase weekday keys (mon..sun), Start and End
// are "HH:MM" in the server's local time zone.
type AutoStartWindow struct {
	Days  []string `json:"days"`
	Start string   `json:"start"`
	End   string   `json:"end"`
}
