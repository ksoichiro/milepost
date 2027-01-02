package terminal

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

// maxQueued bounds what is typed while the host does not fetch it.
const maxQueued = 1 << 20

// chunk is the most output one viewer gets at a time.
const chunk = 64 << 10

// ErrNotListening means that the host does not fetch what is typed.
var ErrNotListening = errors.New("the terminal does not answer")

// Hub joins the hosts of the terminals with the browsers that show them.
type Hub struct {
	// epoch tells this process from the one before, whose numbers and offsets
	// are not known here.
	epoch   string
	now     func() time.Time
	started time.Time

	mu    sync.Mutex
	terms map[string]*term
}

type term struct {
	made    time.Time
	out     Buffer
	events  []model.TerminalEvent
	queued  int
	seq     int64
	viewers int
	// heard is when the host last called, seen when a browser last had it open.
	heard, seen time.Time
	ended       bool
	// changed is closed and replaced with each change.
	changed chan struct{}
}

func (t *term) wake() {
	close(t.changed)
	t.changed = make(chan struct{})
}

// NewHub returns an empty hub. A nil now is time.Now.
func NewHub(now func() time.Time) *Hub {
	if now == nil {
		now = time.Now
	}
	return &Hub{epoch: ulid.Make().String(), now: now, started: now(), terms: map[string]*term{}}
}

// get returns the terminal, which after a restart is new here. Callers hold mu.
func (h *Hub) get(id string) *term {
	t := h.terms[id]
	if t == nil {
		t = &term{made: h.now(), changed: make(chan struct{}), seen: h.now(), heard: h.now()}
		h.terms[id] = t
	}
	return t
}

// Poll returns the events after in.After, waiting for one until ctx ends.
func (h *Hub) Poll(ctx context.Context, id string, in model.TerminalPoll) model.TerminalPollReply {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.get(id)
	if in.Epoch == h.epoch {
		for len(t.events) > 0 && t.events[0].Seq <= in.After {
			t.queued -= len(t.events[0].Data)
			t.events = t.events[1:]
		}
	}
	for {
		t.heard = h.now()
		// A host that does not know this process yet is told at once.
		if len(t.events) > 0 || t.ended || in.Epoch != h.epoch || ctx.Err() != nil {
			return model.TerminalPollReply{Epoch: h.epoch, Events: append([]model.TerminalEvent{}, t.events...), Next: t.out.End()}
		}
		h.wait(ctx, t)
	}
}

// wait returns after the next change of t or the end of ctx. Callers hold mu,
// which is free in between.
func (h *Hub) wait(ctx context.Context, t *term) {
	changed := t.changed
	h.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-changed:
	}
	h.mu.Lock()
}

// Output takes output of the host.
func (h *Hub) Output(id string, in model.TerminalOutput) model.TerminalOutputReply {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.get(id)
	t.heard = h.now()
	if in.Epoch == h.epoch && len(in.Data) > 0 {
		t.out.Put(in.Offset, in.Data)
		t.wake()
	}
	return model.TerminalOutputReply{Epoch: h.epoch, Next: t.out.End()}
}

// Send queues an event for the host.
func (h *Hub) Send(id string, ev model.TerminalEvent) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.get(id)
	if t.queued+len(ev.Data) > maxQueued {
		return ErrNotListening
	}
	t.seq++
	ev.Seq = t.seq
	t.queued += len(ev.Data)
	t.events = append(t.events, ev)
	t.wake()
	return nil
}

// Watch counts a browser that shows the terminal until the returned function
// is called.
func (h *Hub) Watch(id string) func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.get(id)
	t.viewers++
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		t.viewers--
		t.seen = h.now()
	}
}

// Next waits for output after offset. It returns nil data when ctx ended or,
// with ended set, when there will be no more. The offset it returns is later
// than the one asked for when output in between is gone.
func (h *Hub) Next(ctx context.Context, id string, offset int64) (from int64, data []byte, ended bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.get(id)
	for {
		if from, data = t.out.From(offset, chunk); len(data) > 0 || t.ended || ctx.Err() != nil {
			return from, data, t.ended
		}
		h.wait(ctx, t)
	}
}

// Printed is the offset after the last output so far.
func (h *Hub) Printed(id string) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.get(id).out.End()
}

// End says that the shell is over.
func (h *Hub) End(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.get(id)
	t.ended = true
	t.wake()
}

// WaitEnd waits until End was called or ctx ended.
func (h *Hub) WaitEnd(ctx context.Context, id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.get(id)
	for !t.ended && ctx.Err() == nil {
		h.wait(ctx, t)
	}
	return t.ended
}

// Silence is how long the host has not called, counted from the start of this
// process at the earliest.
func (h *Hub) Silence(id string) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t := h.terms[id]; t != nil {
		return h.now().Sub(t.heard)
	}
	return h.now().Sub(h.started)
}

// Unseen is how long no browser has shown the terminal.
func (h *Hub) Unseen(id string) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch t := h.terms[id]; {
	case t == nil:
		return h.now().Sub(h.started)
	case t.viewers > 0:
		return 0
	default:
		return h.now().Sub(t.seen)
	}
}

// Sweep ends the terminals that are not in open, and forgets those that no
// browser shows.
func (h *Hub) Sweep(open map[string]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, t := range h.terms {
		// A new one can be missing in a list that was read before.
		if open[id] || h.now().Sub(t.made) < time.Minute {
			continue
		}
		if t.viewers == 0 {
			delete(h.terms, id)
		} else if !t.ended {
			t.ended = true
			t.wake()
		}
	}
}
