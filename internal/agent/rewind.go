package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func (m *Manager) takeRewind(sessionID string) (model.AgentRewind, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rewinds[sessionID]
	delete(m.rewinds, sessionID)
	return r, ok
}

// rewindable checks that the session's conversation can be cut back now: a
// claude session that waits for the owner (idle) or whose host has ended.
func rewindable(a *model.AgentSession) error {
	if a.Backend == model.AgentBackendCodex {
		return fmt.Errorf("%w: only Claude Code sessions can be rewound", store.ErrInvalid)
	}
	switch a.State {
	case model.AgentIdle, model.AgentStopped:
		return nil
	}
	return fmt.Errorf("%w: only an idle or stopped session can be rewound (it is %s)", store.ErrConflict, a.State)
}

// callOffRewind undoes the hiding of a rewind that did not reach claude, so
// the conversation is shown in full again, as claude still has all of it. It
// does so when the host ended before claude's system/init (claude refused the
// cut), and, with lost set, when the server forgot the cut before the new host
// started (a restart): that host resumes the whole transcript. Call it only
// while no host runs for the session, since the event is numbered after the
// stored ones.
func (m *Manager) callOffRewind(ctx context.Context, sessionID string, lost bool) {
	open, err := m.st.AgentOpenRewind(ctx, sessionID)
	if err != nil {
		slog.Error("read open rewind", "session", sessionID, "err", err)
		return
	}
	if open == nil || open.Inited || (lost && open.Started) {
		return
	}
	payload, _ := json.Marshal(map[string]any{"rewind_seq": open.Seq})
	if err := m.st.AppendHostEvent(ctx, sessionID, "host/rewind_failed", payload, m.spoolMaxSeq(sessionID)); err != nil {
		slog.Error("record failed rewind", "session", sessionID, "err", err)
	}
}

// Rewind replaces the owner's last message: the conversation is cut back to
// before it and text is sent in its place (rewind design 3). With restoreFiles
// the worktree files go back to their state at that message as well, as far as
// Claude Code's file checkpoints cover them (edits made with its own tools).
// The events of the discarded turn stay stored, hidden by a host/rewind event.
func (m *Manager) Rewind(ctx context.Context, sessionID, text string, imageIDs []string, restoreFiles bool) error {
	if m.cfg.Spawn == nil {
		return errors.New("agent sessions have no host spawner")
	}
	if strings.TrimSpace(text) == "" && len(imageIDs) == 0 {
		return fmt.Errorf("%w: text must not be blank", store.ErrInvalid)
	}
	imageIDs = uniqueIDs(imageIDs)
	if len(imageIDs) > MaxMessageImages {
		return fmt.Errorf("%w: at most %d images per message", store.ErrInvalid, MaxMessageImages)
	}
	refs, err := m.imageRefs(sessionID, imageIDs)
	if err != nil {
		return err
	}
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if err := rewindable(a); err != nil {
		return err
	}
	// A Send or Restart meanwhile waits here instead of starting a second host.
	release, err := m.lockResume(ctx, sessionID)
	if err != nil {
		return err
	}
	defer release()
	// Half a rewind would leave the session without a host.
	bg := context.WithoutCancel(ctx)
	cur, err := m.st.GetAgentSession(bg, sessionID)
	if err != nil {
		return err
	}
	if err := rewindable(cur); err != nil {
		return err
	}
	// Checked before anything is stopped, so a refusal changes nothing.
	if _, err := m.st.AgentRewindPoint(bg, sessionID); err != nil {
		return err
	}
	if !m.stopAndWait(bg, *cur) || !m.waitHostGone(bg, sessionID, nil) {
		slog.Warn("agent host did not stop at rewind", "session", sessionID)
		return errHostWillNotStop
	}
	// A message sent while the host was stopping would reach the new host
	// before the edited one, so it is dropped, and its sender told.
	m.queue.Discard(sessionID, "the conversation was rewound meanwhile")
	// The owner took the session over: a pending auto resume would otherwise
	// send a message into whatever they do next.
	if err := m.st.ClearAgentResume(bg, sessionID); err != nil {
		return err
	}
	cur, err = m.st.GetAgentSession(bg, sessionID)
	if err != nil {
		return err
	}
	// Read again now the host is gone: a message sent while it was stopping
	// is part of the conversation too.
	point, err := m.st.AgentRewindPoint(bg, sessionID)
	if err != nil {
		return err
	}
	rw := model.AgentRewind{ResumeAt: point.ResumeAt, DropsTurn: point.PromptUUID}
	// A chat cannot write, so there is nothing to restore.
	restore := restoreFiles && cur.Kind != model.AgentKindChat
	if restore {
		rw.RestoreFilesTo = point.PromptUUID
	}
	// The host numbers its events after last_seq, which this marker raises, so
	// it goes in while no host runs.
	payload, _ := json.Marshal(map[string]any{"from_seq": point.OwnerSeq, "restore_files": restore})
	if err := m.st.AppendHostEvent(bg, sessionID, "host/rewind", payload, m.spoolMaxSeq(sessionID)); err != nil {
		return err
	}
	m.mu.Lock()
	m.rewinds[sessionID] = rw
	m.mu.Unlock()
	if err := m.resumeLocked(bg, cur, false); err != nil {
		m.takeRewind(sessionID)
		return err
	}
	line := stream.UserMessage(text)
	if len(refs) > 0 {
		line = stream.UserMessageWithImages(text, refs)
	}
	if err := m.queue.Push(sessionID, Command{Kind: "message", Line: line})(bg); err != nil {
		return err
	}
	if cur.Done {
		return m.st.SetAgentChatDone(bg, sessionID, false)
	}
	return nil
}
