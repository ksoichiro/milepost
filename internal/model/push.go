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

// PushMessage is a notification with a text of its own, sent by a script.
type PushMessage struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
}
