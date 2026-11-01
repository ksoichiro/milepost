package model

import "time"

// PushSubscription is one browser's Web Push subscription. The quiet fields
// are all empty (no quiet window) or all set.
type PushSubscription struct {
	Endpoint   string
	P256dh     string
	Auth       string
	QuietStart string // "HH:MM" in QuietTZ
	QuietEnd   string // "HH:MM" in QuietTZ
	QuietTZ    string // IANA zone name
	CreatedAt  time.Time
	UpdatedAt  time.Time
}
