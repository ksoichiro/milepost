package push

import "github.com/ksoichiro/fuda/internal/model"

// Payload is the JSON the service worker receives. Silent is the only field
// that differs between subscriptions.
type Payload struct {
	Title         string `json:"title"`
	Body          string `json:"body"`
	Tag           string `json:"tag"`
	Silent        bool   `json:"silent"`
	DisplayID     string `json:"display_id"`
	ProjectPrefix string `json:"project_prefix"`
}

// NewPayload builds the notification for a session that changed. It returns
// false for badges that never notify (working).
func NewPayload(a model.AgentAttention) (Payload, bool) {
	var label string
	switch a.Badge {
	case "needs_you":
		label = "Approval needed"
		if a.Question {
			label = "Question"
		}
		if a.Reason != "" {
			label = a.Reason
		}
	case "your_turn":
		label = "Your turn"
	case "failed":
		label = "Failed"
	default:
		return Payload{}, false
	}
	return Payload{
		Title:         label + ": " + a.DisplayID,
		Body:          a.Title,
		Tag:           "agent-" + a.SessionID + "-" + a.Badge,
		DisplayID:     a.DisplayID,
		ProjectPrefix: a.ProjectPrefix,
	}, true
}
