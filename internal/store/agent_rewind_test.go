package store

import (
	"errors"
	"fmt"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func ownerMsg(seq int64) model.AgentEvent {
	return model.AgentEvent{Seq: seq, Source: "owner", Type: "user", Payload: []byte(`{"type":"user","message":{"role":"user","content":"hi"}}`)}
}

func claudeUUID(seq int64, typ, uuid string, replay bool) model.AgentEvent {
	return claudeEvent(seq, typ, fmt.Sprintf(`{"type":%q,"uuid":%q,"isReplay":%t}`, typ, uuid, replay))
}

func hostRewind(seq, from int64) model.AgentEvent {
	return model.AgentEvent{Seq: seq, Source: "host", Type: "host/rewind", Payload: []byte(fmt.Sprintf(`{"from_seq":%d}`, from))}
}

func TestAgentRewindPoint(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	ctx := t.Context()

	if _, err := s.AgentRewindPoint(ctx, a.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no message = %v, want ErrInvalid", err)
	}
	// First turn: the message has nothing before it to return to.
	mustAppend(t, s, a.ID, ownerMsg(1), claudeUUID(2, "user", "p1", true))
	if _, err := s.AgentRewindPoint(ctx, a.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("first message = %v, want ErrInvalid", err)
	}
	mustAppend(t, s, a.ID, claudeUUID(3, "assistant", "a1", false), claudeUUID(4, "assistant", "a2", false),
		claudeEvent(5, "result", `{"type":"result","uuid":"r1"}`),
		ownerMsg(6), claudeUUID(7, "user", "p2", true), claudeUUID(8, "assistant", "a3", false))
	p, err := s.AgentRewindPoint(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The result is not a transcript entry, so the last assistant entry is kept.
	if p.OwnerSeq != 6 || p.PromptUUID != "p2" || p.ResumeAt != "a2" {
		t.Errorf("point = %+v", p)
	}

	// The turn after p2 was rewound and replaced; rewinding again must not
	// return to an entry of the discarded turn (a3).
	mustAppend(t, s, a.ID, hostRewind(9, 6), ownerMsg(10), claudeUUID(11, "user", "p3", true), claudeUUID(12, "assistant", "a4", false),
		ownerMsg(13), claudeUUID(14, "user", "p4", true))
	p, err = s.AgentRewindPoint(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.OwnerSeq != 13 || p.PromptUUID != "p4" || p.ResumeAt != "a4" {
		t.Errorf("point after a rewind = %+v", p)
	}
	mustAppend(t, s, a.ID, hostRewind(15, 13))
	mustAppend(t, s, a.ID, ownerMsg(16), claudeUUID(17, "user", "p5", true))
	p, err = s.AgentRewindPoint(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.ResumeAt != "a4" {
		t.Errorf("resume at = %q, want a4", p.ResumeAt)
	}
}

func TestAgentRewindPointIgnoresACalledOffRewind(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	ctx := t.Context()

	mustAppend(t, s, a.ID, ownerMsg(1), claudeUUID(2, "user", "p1", true), claudeUUID(3, "assistant", "a1", false),
		ownerMsg(4), claudeUUID(5, "user", "p2", true), claudeUUID(6, "assistant", "a2", false),
		hostRewind(7, 4))
	open, err := s.AgentOpenRewind(ctx, a.ID)
	if err != nil || open == nil || open.Seq != 7 || open.Started || open.Inited {
		t.Fatalf("open rewind = %+v, %v", open, err)
	}
	mustAppend(t, s, a.ID,
		model.AgentEvent{Seq: 8, Source: "host", Type: "host/start", Payload: []byte(`{}`)},
		model.AgentEvent{Seq: 9, Source: "host", Type: "host/rewind_failed", Payload: []byte(`{"rewind_seq":7}`)})
	if open, err = s.AgentOpenRewind(ctx, a.ID); err != nil || open != nil {
		t.Fatalf("open rewind after the call off = %+v, %v", open, err)
	}
	mustAppend(t, s, a.ID, ownerMsg(10), claudeUUID(11, "user", "p3", true))
	p, err := s.AgentRewindPoint(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	// a2 is still in claude's transcript, so it is a valid resume point.
	if p.ResumeAt != "a2" {
		t.Errorf("resume at = %q, want a2", p.ResumeAt)
	}
}
