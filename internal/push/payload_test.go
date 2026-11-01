package push

import (
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
)

func TestNewPayload(t *testing.T) {
	base := model.AgentAttention{SessionID: "s1", DisplayID: "FUD-7", ProjectPrefix: "FUD", Title: "Fix the thing"}
	tests := []struct {
		name      string
		badge     string
		question  bool
		wantTitle string
		wantTag   string
		wantOK    bool
	}{
		{"question", "needs_you", true, "Question: FUD-7", "agent-s1-needs_you", true},
		{"approval", "needs_you", false, "Approval needed: FUD-7", "agent-s1-needs_you", true},
		{"your turn", "your_turn", false, "Your turn: FUD-7", "agent-s1-your_turn", true},
		{"failed", "failed", false, "Failed: FUD-7", "agent-s1-failed", true},
		{"working", "working", false, "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := base
			a.Badge, a.Question = tt.badge, tt.question
			p, ok := NewPayload(a)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if p.Title != tt.wantTitle || p.Tag != tt.wantTag {
				t.Fatalf("title/tag = %q/%q, want %q/%q", p.Title, p.Tag, tt.wantTitle, tt.wantTag)
			}
			if p.Body != "Fix the thing" || p.DisplayID != "FUD-7" || p.ProjectPrefix != "FUD" || p.Silent {
				t.Fatalf("payload = %+v", p)
			}
		})
	}
}

func TestPayloadUsesReason(t *testing.T) {
	p, ok := NewPayload(model.AgentAttention{SessionID: "s", DisplayID: "FUDA-1", Badge: "needs_you", Reason: "CI failing"})
	if !ok || p.Title != "CI failing: FUDA-1" {
		t.Errorf("payload = %+v, %v", p, ok)
	}
}
