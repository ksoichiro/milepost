package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// Send delivers an owner message. A session without a host first gets one
// that resumes the conversation (design 4.7); the message then waits for the
// new host to take it.
func (m *Manager) Send(ctx context.Context, sessionID, text string, imageIDs []string) error {
	return m.send(ctx, sessionID, text, imageIDs, false)
}

// SendAutoResume is Send for the auto resumer. It differs only for a finished
// session: the owner may message one on purpose to continue it, but an
// automatic resume claimed before the owner finished the session must not
// bring it back, so it returns ErrFinishedNotResumed instead.
func (m *Manager) SendAutoResume(ctx context.Context, sessionID, text string, imageIDs []string) error {
	return m.send(ctx, sessionID, text, imageIDs, true)
}

func (m *Manager) send(ctx context.Context, sessionID, text string, imageIDs []string, autoResume bool) error {
	if strings.TrimSpace(text) == "" && len(imageIDs) == 0 {
		return fmt.Errorf("%w: text must not be blank", store.ErrInvalid)
	}
	// The same image listed twice would reach the agent twice; once is enough.
	imageIDs = uniqueIDs(imageIDs)
	if len(imageIDs) > MaxMessageImages {
		return fmt.Errorf("%w: at most %d images per message", store.ErrInvalid, MaxMessageImages)
	}
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	refs, err := m.imageRefs(sessionID, imageIDs)
	if err != nil {
		return err
	}
	if a.RunnerID != model.LocalRunnerID {
		return m.sendStored(ctx, a, text, imageIDs, autoResume)
	}
	// Decided before resume: a request that waited for another one's resume
	// also sends to a host that is still starting.
	hostStarting := m.hostGone(a, time.Now()) && !m.hostAlive(sessionID)
	if hostStarting {
		if err := m.resume(ctx, a, autoResume); err != nil {
			return err
		}
	}
	line := messageLine(text, refs)
	if err := m.pushCommand(ctx, sessionID, Command{Kind: "message", Line: line}, hostStarting); err != nil {
		return err
	}
	// A message to a done chat reopens it, whether or not it needed a new
	// host. Cleared once the message is taken, so a failed send leaves it done.
	if a.Done {
		return m.st.SetAgentChatDone(ctx, sessionID, false)
	}
	return nil
}

func messageLine(text string, refs []stream.ImageRef) []byte {
	if len(refs) > 0 {
		return stream.UserMessageWithImages(text, refs)
	}
	return stream.UserMessage(text)
}

// pushCommand queues c for the session's host and waits for its ack.
func (m *Manager) pushCommand(ctx context.Context, sessionID string, c Command, hostStarting bool) error {
	push := m.queue.Push
	if hostStarting || m.hostAwaitingPoll(sessionID) {
		// The wait starts when the host is spawned, so it must cover the
		// host's startup too (design 4.3).
		push = func(id string, c Command) func(context.Context) error {
			return m.queue.PushAfterStart(id, c, m.cfg.StartWait)
		}
	}
	return push(sessionID, c)(ctx)
}

// MaxShellCommand is the longest shell command the message box may send.
const MaxShellCommand = 4000

// Shell has the session's host run a shell command in the worktree (message
// box "!", see 2026-11-19-fuda-message-box-commands-design.md). Like Send it
// first gives a session without a host one that resumes the conversation. It
// returns when the host took the command, not when the command ended: the
// result arrives as a host/shell event.
func (m *Manager) Shell(ctx context.Context, sessionID, command string) error {
	if strings.TrimSpace(command) == "" {
		return fmt.Errorf("%w: command must not be blank", store.ErrInvalid)
	}
	if len(command) > MaxShellCommand {
		return fmt.Errorf("%w: command is longer than %d bytes", store.ErrInvalid, MaxShellCommand)
	}
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if err := m.reachable(ctx, a); err != nil {
		return err
	}
	hostStarting := m.hostGone(a, time.Now()) && !m.hostAlive(sessionID)
	if hostStarting {
		if err := m.resume(ctx, a, false); err != nil {
			return err
		}
	}
	line, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		return err
	}
	return m.pushCommand(ctx, sessionID, Command{Kind: "shell", Line: line}, hostStarting)
}
