package agent_test

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// The owner's last message is replaced: the new host resumes with claude's
// truncation flags, a marker hides the discarded turn, and the new message is
// answered.
func TestRewindReplacesLastMessage(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, nil, countingSpawner(t, &spawned))
	a := startIdle(t, e)
	if err := e.m.Send(t.Context(), a.ID, "second", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second answered", func() bool { return e.hasEvent(t, a.ID, "second") && e.state(t, a.ID) == model.AgentIdle })
	point, err := e.st.AgentRewindPoint(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	spawned.Store(0)

	if err := e.m.Rewind(t.Context(), a.ID, "corrected", nil, false); err != nil {
		t.Fatal(err)
	}
	if n := spawned.Load(); n != 1 {
		t.Errorf("spawned %d hosts, want 1", n)
	}
	waitFor(t, "rewound resume and the corrected message", func() bool {
		evs, _ := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
		var marker, resumed, replaced bool
		for _, ev := range evs {
			s := string(ev.Payload)
			switch {
			case ev.Type == "host/rewind":
				marker = strings.Contains(s, `"from_seq":`) && strings.Contains(s, `"restore_files":false`)
			case ev.Type == "host/start" && marker:
				resumed = strings.Contains(s, "--resume-session-at") && strings.Contains(s, point.ResumeAt) &&
					strings.Contains(s, "--resume-drops-turn") && strings.Contains(s, point.PromptUUID)
			case ev.Source == "owner" && marker && strings.Contains(s, "corrected"):
				replaced = true
			}
		}
		return marker && resumed && replaced
	})
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	// The cut is applied once: a later restart resumes the conversation as is.
	if err := e.m.Restart(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a plain resume", func() bool {
		evs, _ := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
		last := ""
		for _, ev := range evs {
			if ev.Type == "host/start" {
				last = string(ev.Payload)
			}
		}
		return strings.Contains(last, "--resume") && !strings.Contains(last, "--resume-session-at")
	})
}

func TestRewindRestoreFilesIsPassedToTheHost(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startIdle(t, e)
	if err := e.m.Send(t.Context(), a.ID, "second", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second answered", func() bool { return e.hasEvent(t, a.ID, "second") && e.state(t, a.ID) == model.AgentIdle })
	if err := e.m.Rewind(t.Context(), a.ID, "corrected", nil, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "marker with restore_files", func() bool { return e.hasEvent(t, a.ID, `"restore_files":true`) })
}

func TestRewindRefusesTheFirstMessage(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, nil, countingSpawner(t, &spawned))
	a := startIdle(t, e)
	spawned.Store(0)
	if err := e.m.Rewind(t.Context(), a.ID, "x", nil, false); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("Rewind of the first message = %v, want ErrInvalid", err)
	}
	if n := spawned.Load(); n != 0 {
		t.Errorf("spawned %d hosts", n)
	}
	// Nothing was stopped or hidden.
	if e.state(t, a.ID) != model.AgentIdle || e.hasEvent(t, a.ID, "host/rewind") {
		t.Error("a refused rewind changed the session")
	}
}

func TestRewindNeedsIdleOrStopped(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-SLOW"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { return e.state(t, a.ID) == model.AgentRunning })
	if err := e.m.Rewind(t.Context(), a.ID, "x", nil, false); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("Rewind of a running session = %v, want ErrConflict", err)
	}
}

func TestRewindRejectsBlankText(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startIdle(t, e)
	if err := e.m.Rewind(t.Context(), a.ID, " ", nil, false); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("Rewind with blank text = %v, want ErrInvalid", err)
	}
}

func TestRewindRefusedByClaudeIsCalledOff(t *testing.T) {
	e := newSerialStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a := startIdle(t, e)
	if err := e.m.Send(t.Context(), a.ID, "second", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second answered", func() bool { return e.hasEvent(t, a.ID, "second") && e.state(t, a.ID) == model.AgentIdle })
	t.Setenv("STUB_REFUSE_CUT", "1")
	// Rewind waits for the host to acknowledge the new message, which a refused
	// cut never does, so it is left to give up on its own.
	go func() { _ = e.m.Rewind(t.Context(), a.ID, "corrected", nil, false) }()
	waitFor(t, "failed", func() bool { return e.state(t, a.ID) == model.AgentFailed })
	waitFor(t, "the rewind called off", func() bool {
		evs, _ := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
		var rewindSeq int64
		for _, ev := range evs {
			switch ev.Type {
			case "host/rewind":
				rewindSeq = ev.Seq
			case "host/rewind_failed":
				return strings.Contains(string(ev.Payload), fmt.Sprintf(`"rewind_seq":%d`, rewindSeq))
			}
		}
		return false
	})
	if open, err := e.st.AgentOpenRewind(t.Context(), a.ID); err != nil || open != nil {
		t.Errorf("open rewind = %+v, %v; want none", open, err)
	}
}

func TestLostRewindIsCalledOffAtTheNextHost(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, nil, hostSpawner(t))
	a := startIdle(t, e)
	// A server restart between the stop and the new host loses the cut, which
	// is only in memory: the marker is stored but nothing is pending, and the
	// host that starts next resumes the whole transcript.
	if err := e.st.AppendHostEvent(t.Context(), a.ID, "host/rewind", []byte(`{"from_seq":1}`), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.HostInfo(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if !e.hasEvent(t, a.ID, `"rewind_seq"`) {
		t.Error("the lost rewind was not called off")
	}
	open, err := e.st.AgentOpenRewind(t.Context(), a.ID)
	if err != nil || open != nil {
		t.Errorf("open rewind = %+v, %v; want none", open, err)
	}
}
