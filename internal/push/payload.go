package push

import (
	"strconv"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

// localZone is the zone of times in a body: the owner's machine. A variable so
// tests can set it without touching time.Local.
var localZone = time.Local

// now stamps the tag of a resume notification, so each resume shows anew.
var now = time.Now

// Payload is the JSON the service worker receives. Silent is the only field
// that differs between subscriptions.
type Payload struct {
	Title         string `json:"title"`
	Body          string `json:"body"`
	Tag           string `json:"tag"`
	Silent        bool   `json:"silent"`
	DisplayID     string `json:"display_id"`
	ProjectPrefix string `json:"project_prefix"`
	Kind          string `json:"kind"`
	SessionID     string `json:"session_id"`
}

// NewPayload builds the notification for a session that changed. It returns
// false for badges that never notify (working).
func NewPayload(a model.AgentAttention) (Payload, bool) {
	label := ""
	body := a.Title
	tag := "agent-" + a.SessionID + "-" + a.Badge
	chat := a.Kind == "chat"
	switch {
	// A chat has no auto resume and no turn to take: only a wait for the owner
	// or a failure is news.
	case chat && (a.Resumed || (a.Badge != "needs_you" && a.Badge != "failed")):
		return Payload{}, false
	case a.Resumed:
		// The session is still idle, stopped or failed when the resume is
		// claimed, so the badge does not say which label to use.
		label = "Resumed"
		tag = "agent-" + a.SessionID + "-resumed-" + strconv.FormatInt(now().Unix(), 10)
	case a.Badge == "needs_you":
		label = "Approval needed"
		if a.Question {
			label = "Question"
		}
		if a.Reason != "" {
			label = a.Reason
		}
	case a.Badge == "your_turn" && a.ResumeAt != nil:
		label = "Usage limit"
		body += " · resumes at " + clock(*a.ResumeAt)
		tag = "agent-" + a.SessionID + "-limit-" + strconv.FormatInt(a.ResumeAt.Unix(), 10)
	case a.Badge == "your_turn":
		label = "Your turn"
	case a.Badge == "failed":
		label = "Failed"
	default:
		return Payload{}, false
	}
	// A chat has no display ID, so its title names it.
	subject := a.DisplayID
	if chat {
		subject = a.Title
	}
	return Payload{
		Title:         label + ": " + subject,
		Body:          body,
		Tag:           tag,
		DisplayID:     a.DisplayID,
		ProjectPrefix: a.ProjectPrefix,
		Kind:          a.Kind,
		SessionID:     a.SessionID,
	}, true
}

// clock formats t in the local zone: the time alone when it is today, else
// with the month and day.
func clock(t time.Time) string {
	l := t.In(localZone)
	y1, m1, d1 := l.Date()
	y2, m2, d2 := now().In(localZone).Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return l.Format("15:04")
	}
	return l.Format("1/2 15:04")
}
