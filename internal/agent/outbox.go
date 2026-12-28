package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// This file delivers messages to sessions on Remote Runners (design 7.3). Such
// a message is stored first, since the machine can be away for days. The stored
// message goes to the host as a command under its own ID, again and again until
// the host says that it took it. The host drops the repeats.

const (
	// storedSendWait is how long the sender of a stored message waits to hear
	// what became of it. A new host on the runner fits into it.
	storedSendWait = 45 * time.Second
	// handOverWait is how long one try waits for the host to take a message. An
	// answer to a poll can be lost on the way, so a new try has to come soon.
	handOverWait = 30 * time.Second
	// deliverEvery is how often waiting messages are looked for.
	deliverEvery = 5 * time.Second
)

// errKept says that a message stays stored, to be tried again.
var errKept = errors.New("the message waits for its host")

type outbox struct {
	mu sync.Mutex
	// busy holds the sessions whose messages are being delivered. True means
	// that there may be more since.
	busy map[string]bool
	// waiting holds the senders that still wait, by message.
	waiting map[string]*sender
	// give is held while a message goes to the queue or is withdrawn, so that
	// a withdrawn one never goes.
	give sync.Mutex
}

type sender struct {
	result chan error
	// auto is a message that must not continue a finished session.
	auto bool
}

// sendStored stores a message and tries to deliver it. A message that has to
// wait for its runner counts as sent.
func (m *Manager) sendStored(ctx context.Context, a *model.AgentSession, text string, imageIDs []string, auto bool) error {
	msg := model.AgentMessage{ID: ulid.Make().String(), SessionID: a.ID, Text: text, ImageIDs: imageIDs}
	w := &sender{result: make(chan error, 1), auto: auto}
	o := &m.outbox
	o.mu.Lock()
	if o.waiting == nil {
		o.waiting = map[string]*sender{}
	}
	o.waiting[msg.ID] = w
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		delete(o.waiting, msg.ID)
		o.mu.Unlock()
	}()
	if err := m.st.AddAgentMessage(ctx, msg); err != nil {
		return err
	}
	m.Notify(a.ID)
	m.deliver(context.WithoutCancel(ctx), a.ID)
	limit := time.NewTimer(storedSendWait)
	defer limit.Stop()
	select {
	case err := <-w.result:
		return err
	case <-limit.C:
	case <-ctx.Done():
	}
	return nil
}

// Messages returns the messages of a session its host has not taken yet.
func (m *Manager) Messages(ctx context.Context, sessionID string) ([]model.AgentMessage, error) {
	return m.st.OpenAgentMessages(ctx, sessionID)
}

// Withdraw takes back a message its host has not taken yet.
func (m *Manager) Withdraw(ctx context.Context, sessionID, messageID string) error {
	m.outbox.give.Lock()
	defer m.outbox.give.Unlock()
	if !m.queue.Withdraw(sessionID, messageID, "the message was withdrawn") {
		return fmt.Errorf("%w: the agent is taking the message now", store.ErrConflict)
	}
	ok, err := m.st.CloseAgentMessage(ctx, sessionID, messageID, model.MessageWithdrawn, "")
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: message %s does not wait any more", store.ErrNotFound, messageID)
	}
	m.Notify(sessionID)
	return nil
}

// DeliverMessages tries to deliver every stored message.
func (m *Manager) DeliverMessages(ctx context.Context) error {
	ids, err := m.st.SessionsWithOpenMessages(ctx)
	for _, id := range ids {
		m.deliver(ctx, id)
	}
	return err
}

// RunDeliverer delivers stored messages until ctx ends.
func (m *Manager) RunDeliverer(ctx context.Context) {
	t := time.NewTicker(deliverEvery)
	defer t.Stop()
	for {
		if err := m.DeliverMessages(ctx); err != nil && ctx.Err() == nil {
			slog.Error("deliver agent messages", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// deliver starts to deliver the messages of a session, unless that goes on
// already.
func (m *Manager) deliver(ctx context.Context, sessionID string) {
	o := &m.outbox
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.busy == nil {
		o.busy = map[string]bool{}
	}
	if _, on := o.busy[sessionID]; on {
		o.busy[sessionID] = true
		return
	}
	o.busy[sessionID] = false
	go func() {
		for {
			m.deliverAll(ctx, sessionID)
			o.mu.Lock()
			if !o.busy[sessionID] {
				delete(o.busy, sessionID)
				o.mu.Unlock()
				return
			}
			o.busy[sessionID] = false
			o.mu.Unlock()
		}
	}()
}

// deliverAll delivers the messages of a session in order, up to the first that
// has to wait.
func (m *Manager) deliverAll(ctx context.Context, sessionID string) {
	msgs, err := m.st.OpenAgentMessages(ctx, sessionID)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, store.ErrNotFound) {
			slog.Error("read stored agent messages", "session", sessionID, "err", err)
		}
		return
	}
	for i := range msgs {
		msg := &msgs[i]
		m.outbox.mu.Lock()
		w := m.outbox.waiting[msg.ID]
		m.outbox.mu.Unlock()
		err := m.deliverOne(ctx, msg, w != nil && w.auto)
		if errors.Is(err, errKept) {
			// Order matters more than speed: the later ones wait too.
			for _, rest := range msgs[i:] {
				m.tellSender(rest.ID, nil)
			}
			return
		}
		outcome, note := model.MessageDelivered, ""
		if err != nil {
			outcome, note = model.MessageFailed, err.Error()
		}
		closed, cerr := m.st.CloseAgentMessage(ctx, sessionID, msg.ID, outcome, note)
		if cerr != nil {
			slog.Error("record what became of an agent message", "session", sessionID, "err", cerr)
		}
		if told := m.tellSender(msg.ID, err); err != nil && closed && !told {
			// Whoever wrote it left long ago.
			m.appendWarnings(ctx, sessionID, []string{"A message was not delivered: " + note})
		}
		m.Notify(sessionID)
	}
}

// tellSender ends the wait of a message's sender. It reports false when nobody
// waits.
func (m *Manager) tellSender(messageID string, err error) bool {
	m.outbox.mu.Lock()
	defer m.outbox.mu.Unlock()
	w := m.outbox.waiting[messageID]
	if w == nil {
		return false
	}
	delete(m.outbox.waiting, messageID)
	w.result <- err
	return true
}

// deliverOne gives a message to the session's host, starting one if needed.
// errKept means that it has to be tried again, any other error is final.
func (m *Manager) deliverOne(ctx context.Context, msg *model.AgentMessage, auto bool) error {
	a, err := m.st.GetAgentSession(ctx, msg.SessionID)
	if err != nil {
		return errKept
	}
	if auto && a.State == model.AgentFinished {
		return ErrFinishedNotResumed
	}
	if a.RunnerID == "" || m.isProvisioning(a.ID) || m.reachable(ctx, a) != nil {
		return errKept
	}
	refs, err := m.imageRefs(a.ID, msg.ImageIDs)
	if err != nil {
		return err
	}
	wait := handOverWait
	if m.hostGone(a, time.Now()) {
		if err := m.resume(ctx, a, auto); err != nil {
			if offline(err) || m.reachable(ctx, a) != nil {
				return errKept
			}
			return err
		}
		wait += m.cfg.StartWait
	}
	taken, err := m.giveMessage(ctx, a.ID, Command{ID: msg.ID, Kind: "message", Line: messageLine(msg.Text, refs)}, wait)
	if err != nil {
		return errKept
	}
	tctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if err := taken(tctx); err != nil {
		var failed *CommandFailedError
		if errors.As(err, &failed) {
			return err
		}
		return errKept
	}
	// A message to a done chat reopens it.
	if a.Done {
		if err := m.st.SetAgentChatDone(ctx, a.ID, false); err != nil {
			slog.Error("reopen a chat", "session", a.ID, "err", err)
		}
	}
	return nil
}

// giveMessage queues a message for its host unless it was withdrawn.
func (m *Manager) giveMessage(ctx context.Context, sessionID string, c Command, wait time.Duration) (func(context.Context) error, error) {
	m.outbox.give.Lock()
	defer m.outbox.give.Unlock()
	open, err := m.st.OpenAgentMessages(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	for _, o := range open {
		if o.ID == c.ID {
			return m.queue.PushAfterStart(sessionID, c, wait), nil
		}
	}
	return nil, errKept
}

// reachable says why the host of a session cannot be asked anything now.
func (m *Manager) reachable(ctx context.Context, a *model.AgentSession) error {
	// A host talks to the server itself, so it can be there without its runner.
	if !onRemote(a) || m.queue.Polling(a.ID) {
		return nil
	}
	return m.needHost(ctx, a)
}
