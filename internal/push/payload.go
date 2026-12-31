package push

import (
	"strconv"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// localZone is the zone of times in a body: the owner's machine. A variable so
// tests can set it without touching time.Local.
var localZone = time.Local

// now stamps the tag of a resume notification, so each resume shows anew.
var now = time.Now

// Notification kinds and the task tab a click opens.
const (
	kindAgent  = "agent"
	kindRefine = "refine"
	kindChat   = "chat"
	// kindAnalysis opens the project's Refine screen, so the click needs only
	// the project prefix.
	kindAnalysis = "analysis"
	// kindMessage belongs to no task, so the click opens the app.
	kindMessage = "message"
	tabAgent    = "agent"
	tabDetail   = "detail"
)

// Payload is the JSON the service worker receives. Silent is the only field
// that differs between subscriptions. Kind and Tab tell the worker which page
// message to post and which tab to open.
type Payload struct {
	Title         string `json:"title"`
	Body          string `json:"body"`
	Tag           string `json:"tag"`
	Silent        bool   `json:"silent"`
	DisplayID     string `json:"display_id"`
	ProjectPrefix string `json:"project_prefix"`
	Kind          string `json:"kind"`
	// SessionID is set for a chat, whose click opens the chat and not a task.
	SessionID string `json:"session_id"`
	Tab       string `json:"tab"`
	// NeedsYou is the number of sessions waiting for the owner when the push
	// was sent, for the app icon badge. A pointer so that zero (clear the
	// badge) differs from absent (leave it alone).
	NeedsYou *int `json:"needs_you,omitempty"`
}

// NewRefinePayload builds the notification for a refinement that finished. The
// text is the one the tab notification used to show.
func NewRefinePayload(f model.RefineFinished) Payload {
	outcome := "refine failed"
	switch f.Outcome {
	case model.RefineApplied:
		outcome = "refined and applied"
	case model.RefineRefined:
		outcome = "refined"
	}
	return Payload{
		Title:         f.DisplayID + " " + outcome,
		Body:          f.Title,
		Tag:           f.RefinementID,
		DisplayID:     f.DisplayID,
		ProjectPrefix: f.ProjectPrefix,
		Kind:          kindRefine,
		Tab:           tabDetail,
	}
}

// NewAnalysisPayload builds the notification for an automatic refine analysis
// that found suggestions. A click opens /p/<prefix>/refine.
func NewAnalysisPayload(f model.AnalysisFinished) Payload {
	noun := "suggestions"
	if f.Suggestions == 1 {
		noun = "suggestion"
	}
	return Payload{
		Title:         strconv.Itoa(f.Suggestions) + " refine " + noun + " to review",
		Body:          f.ProjectPrefix,
		Tag:           "analysis-" + f.AnalysisID,
		ProjectPrefix: f.ProjectPrefix,
		Kind:          kindAnalysis,
	}
}

// NewMessagePayload builds the notification for a message from a script.
func NewMessagePayload(m model.PushMessage) Payload {
	return Payload{
		Title: m.Title,
		Body:  m.Body,
		Tag:   "message-" + strconv.FormatInt(now().UnixNano(), 10),
		Kind:  kindMessage,
	}
}

// NewPayload builds the notification for a session that changed. It returns
// false for badges that never notify (working).
func NewPayload(a model.AgentAttention) (Payload, bool) {
	label := ""
	body := a.Title
	tag := "agent-" + a.SessionID + "-" + a.Badge
	chat := a.Kind == "chat"
	switch {
	// A chat has no auto resume, so a resume or a limit result (your_turn with
	// a resume time) is not news. Its answer (your_turn) is.
	case chat && (a.Resumed || (a.Badge == "your_turn" && a.ResumeAt != nil) ||
		(a.Badge != "needs_you" && a.Badge != "failed" && a.Badge != "your_turn")):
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
	case a.Badge == "your_turn" && a.ResumeAt != nil && a.ResumeKind == model.ResumeKindSignIn:
		label = "Not signed in"
		body += " · retries at " + clock(*a.ResumeAt)
		tag = "agent-" + a.SessionID + "-signin-" + strconv.FormatInt(a.ResumeAt.Unix(), 10)
	case a.Badge == "your_turn" && a.ResumeAt != nil:
		label = "Usage limit"
		body += " · resumes at " + clock(*a.ResumeAt)
		tag = "agent-" + a.SessionID + "-limit-" + strconv.FormatInt(a.ResumeAt.Unix(), 10)
	case a.Badge == "your_turn":
		label = "Your turn"
	case a.Badge == "failed":
		label = "Failed"
	case a.Badge == "finish_failed":
		label = "Finish failed"
	case a.Badge == "worktree_kept":
		label = "Worktree kept"
	default:
		return Payload{}, false
	}
	// A chat has no display ID, so the project prefix names where it is (Help
	// for a chat about milepost, which has no project). The chat's title is already
	// in the body.
	subject := a.DisplayID
	if chat {
		subject = a.ProjectPrefix + " Ask"
		if a.ProjectPrefix == "" {
			subject = "Help"
		}
	}
	p := Payload{
		Title:         label + ": " + subject,
		Body:          body,
		Tag:           tag,
		DisplayID:     a.DisplayID,
		ProjectPrefix: a.ProjectPrefix,
		Kind:          kindAgent,
		Tab:           tabAgent,
	}
	if chat {
		// A chat has no task tab to open.
		p.Kind, p.Tab, p.SessionID = kindChat, "", a.SessionID
	}
	if a.Deleted {
		// The task is gone, so a click opens the project instead of its tab.
		// Analysis is the kind that carries a project and no task.
		p.Kind, p.Tab, p.DisplayID = kindAnalysis, "", ""
		p.Body = a.Title + " · " + a.Reason
	}
	return p, true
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

// NewSwitchPayload builds the notification for an auto start that used a
// backend after the first one. A click opens the task's Agent tab.
func NewSwitchPayload(w model.AutoStartSwitch) Payload {
	why := " is at its usage limit"
	if w.SignedOut {
		why = " is not signed in"
	}
	return Payload{
		Title:         w.DisplayID + " started on " + backendName(w.To),
		Body:          backendName(w.From) + why + " · " + w.Title,
		Tag:           "autostart-switch-" + w.DisplayID + "-" + strconv.FormatInt(now().Unix(), 10),
		DisplayID:     w.DisplayID,
		ProjectPrefix: w.ProjectPrefix,
		Kind:          kindAgent,
		Tab:           tabAgent,
	}
}

func backendName(b string) string {
	if b == model.AgentBackendCodex {
		return "Codex"
	}
	return "Claude Code"
}
