package push

import (
	"strconv"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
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

func TestNewPayloadLimitAndResume(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	// Not parallel: these package variables are shared.
	oldZone, oldNow := localZone, now
	t.Cleanup(func() { localZone, now = oldZone, oldNow })
	localZone = tokyo
	clockNow := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	now = func() time.Time { return clockNow }

	at := time.Date(2026, 11, 1, 6, 3, 0, 0, time.UTC)
	base := model.AgentAttention{SessionID: "s1", DisplayID: "FUD-1", ProjectPrefix: "FUD", Title: "T", Badge: "your_turn"}

	a := base
	a.ResumeAt = &at
	p, ok := NewPayload(a)
	if !ok || p.Title != "Usage limit: FUD-1" || p.Body != "T · resumes at 15:03" || p.Tag != "agent-s1-limit-"+strconv.FormatInt(at.Unix(), 10) {
		t.Errorf("same day = %+v", p)
	}

	signIn := base
	signIn.ResumeAt, signIn.ResumeKind = &at, model.ResumeKindSignIn
	p, ok = NewPayload(signIn)
	if !ok || p.Title != "Not signed in: FUD-1" || p.Body != "T · retries at 15:03" || p.Tag != "agent-s1-signin-"+strconv.FormatInt(at.Unix(), 10) {
		t.Errorf("sign-in = %+v", p)
	}

	later := time.Date(2026, 11, 3, 6, 3, 0, 0, time.UTC)
	a.ResumeAt = &later
	if p, _ := NewPayload(a); p.Body != "T · resumes at 11/3 15:03" {
		t.Errorf("another day body = %q", p.Body)
	}

	a = base
	a.Resumed = true
	p, ok = NewPayload(a)
	if !ok || p.Title != "Resumed: FUD-1" || p.Body != "T" || p.Tag != "agent-s1-resumed-"+strconv.FormatInt(clockNow.Unix(), 10) {
		t.Errorf("resumed = %+v", p)
	}

	a = base
	a.Badge, a.ResumeAt = "failed", &at
	if p, _ := NewPayload(a); p.Title != "Failed: FUD-1" || p.Body != "T" || p.Tag != "agent-s1-failed" {
		t.Errorf("failed = %+v", p)
	}
}

func TestPayloadUsesReason(t *testing.T) {
	p, ok := NewPayload(model.AgentAttention{SessionID: "s", DisplayID: "FUDA-1", Badge: "needs_you", Reason: "CI failing"})
	if !ok || p.Title != "CI failing: FUDA-1" {
		t.Errorf("payload = %+v, %v", p, ok)
	}
}

func TestNewPayloadChat(t *testing.T) {
	base := model.AgentAttention{SessionID: "s1", Kind: "chat", ProjectPrefix: "FUD", Title: "How does the cache work?"}
	tests := []struct {
		name      string
		badge     string
		question  bool
		resumed   bool
		wantTitle string
		wantTag   string
		wantOK    bool
	}{
		{"approval", "needs_you", false, false, "Approval needed: FUD Ask", "agent-s1-needs_you", true},
		{"question", "needs_you", true, false, "Question: FUD Ask", "agent-s1-needs_you", true},
		{"failed", "failed", false, false, "Failed: FUD Ask", "agent-s1-failed", true},
		{"your turn", "your_turn", false, false, "Your turn: FUD Ask", "agent-s1-your_turn", true},
		{"resumed", "your_turn", false, true, "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := base
			a.Badge, a.Question, a.Resumed = tt.badge, tt.question, tt.resumed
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
			if p.Kind != "chat" || p.Tab != "" || p.SessionID != "s1" || p.ProjectPrefix != "FUD" || p.DisplayID != "" {
				t.Errorf("payload = %+v", p)
			}
		})
	}
}

func TestNewPayloadChatLimitAndHelp(t *testing.T) {
	at := time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC)
	limit := model.AgentAttention{SessionID: "s1", Kind: "chat", ProjectPrefix: "FUD", Title: "q", Badge: "your_turn", ResumeAt: &at}
	if _, ok := NewPayload(limit); ok {
		t.Error("a chat's limit result notified")
	}
	help := model.AgentAttention{SessionID: "s2", Kind: "chat", Title: "q", Badge: "your_turn"}
	p, ok := NewPayload(help)
	if !ok || p.Title != "Your turn: Help" || p.SessionID != "s2" || p.ProjectPrefix != "" {
		t.Errorf("payload = %+v, ok = %v", p, ok)
	}
}

func TestNewPayloadFinishFailed(t *testing.T) {
	a := model.AgentAttention{SessionID: "job1", DisplayID: "FUDA-1", ProjectPrefix: "FUDA", Title: "Ship it", Badge: "finish_failed", Reason: "boom"}
	p, ok := NewPayload(a)
	if !ok || p.Title != "Finish failed: FUDA-1" || p.Body != "Ship it" || p.Tag != "agent-job1-finish_failed" {
		t.Errorf("payload = %+v, ok = %v", p, ok)
	}
}

func TestNewPayloadWorktreeKept(t *testing.T) {
	a := model.AgentAttention{SessionID: "s1", DisplayID: "FUDA-1", ProjectPrefix: "FUDA", Title: "Ship it", Badge: "worktree_kept"}
	p, ok := NewPayload(a)
	if !ok || p.Title != "Worktree kept: FUDA-1" || p.Tag != "agent-s1-worktree_kept" {
		t.Errorf("payload = %+v, ok = %v", p, ok)
	}
}

func TestNewPayloadWorktreeKeptOfDeletedTask(t *testing.T) {
	a := model.AgentAttention{SessionID: "s1", DisplayID: "FUDA-1", ProjectPrefix: "FUDA", Title: "Ship it",
		Badge: "worktree_kept", Reason: "/wt/a, /wt/b", Deleted: true}
	p, ok := NewPayload(a)
	// The task is gone: the click opens the project and names no task tab.
	if !ok || p.Title != "Worktree kept: FUDA-1" || p.Kind != kindAnalysis || p.Tab != "" || p.DisplayID != "" ||
		p.ProjectPrefix != "FUDA" || p.Body != "Ship it · /wt/a, /wt/b" {
		t.Errorf("payload = %+v, ok = %v", p, ok)
	}
}

func TestNewRefinePayload(t *testing.T) {
	base := model.RefineFinished{RefinementID: "r1", DisplayID: "FUD-7", ProjectPrefix: "FUD", Title: "Fix the thing"}
	tests := []struct {
		outcome   model.RefineOutcome
		wantTitle string
	}{
		{model.RefineRefined, "FUD-7 refined"},
		{model.RefineApplied, "FUD-7 refined and applied"},
		{model.RefineFailed, "FUD-7 refine failed"},
	}
	for _, tt := range tests {
		f := base
		f.Outcome = tt.outcome
		p := NewRefinePayload(f)
		want := Payload{
			Title: tt.wantTitle, Body: "Fix the thing", Tag: "r1", DisplayID: "FUD-7", ProjectPrefix: "FUD",
			Kind: "refine", Tab: "detail",
		}
		if p != want {
			t.Errorf("%s: payload = %+v, want %+v", tt.outcome, p, want)
		}
	}
}

func TestNewPayloadIsAgentKind(t *testing.T) {
	p, ok := NewPayload(model.AgentAttention{SessionID: "s1", DisplayID: "FUD-7", Badge: "failed"})
	if !ok || p.Kind != "agent" || p.Tab != "agent" || p.SessionID != "" {
		t.Errorf("payload = %+v, ok %v", p, ok)
	}
}

func TestNewSwitchPayload(t *testing.T) {
	p := NewSwitchPayload(model.AutoStartSwitch{DisplayID: "FUD-7", ProjectPrefix: "FUD", Title: "Fix it", From: "claude", To: "codex"})
	if p.Title != "FUD-7 started on Codex" || p.Body != "Claude Code is at its usage limit · Fix it" {
		t.Errorf("title/body = %q/%q", p.Title, p.Body)
	}
	if p.Kind != "agent" || p.Tab != "agent" || p.DisplayID != "FUD-7" || p.ProjectPrefix != "FUD" {
		t.Errorf("payload = %+v", p)
	}
}

func TestNewAnalysisPayload(t *testing.T) {
	p := NewAnalysisPayload(model.AnalysisFinished{AnalysisID: "a1", ProjectPrefix: "FUD", Suggestions: 3})
	if p.Title != "3 refine suggestions to review" || p.Kind != "analysis" || p.ProjectPrefix != "FUD" || p.Tag != "analysis-a1" || p.DisplayID != "" {
		t.Errorf("payload = %+v", p)
	}
	one := NewAnalysisPayload(model.AnalysisFinished{AnalysisID: "a2", ProjectPrefix: "FUD", Suggestions: 1})
	if one.Title != "1 refine suggestion to review" {
		t.Errorf("title = %q", one.Title)
	}
}

func TestNewSwitchPayloadSignedOut(t *testing.T) {
	p := NewSwitchPayload(model.AutoStartSwitch{DisplayID: "FUD-7", Title: "Fix it", From: "claude", To: "codex", SignedOut: true})
	if p.Body != "Claude Code is not signed in · Fix it" {
		t.Errorf("body = %q", p.Body)
	}
}
