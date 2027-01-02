package terminal

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestBuffer(t *testing.T) {
	var b Buffer
	b.Put(0, []byte("hello"))
	b.Put(3, []byte("lo world"))
	if at, got := b.From(0, 100); at != 0 || string(got) != "hello world" {
		t.Fatalf("overlap: %d %q", at, got)
	}
	b.Put(2, []byte("llo"))
	if at, got := b.From(6, 3); at != 6 || string(got) != "wor" {
		t.Fatalf("limit: %d %q", at, got)
	}
	b.Put(20, []byte("later"))
	if at, got := b.From(0, 100); at != 20 || string(got) != "later" {
		t.Fatalf("gap: %d %q", at, got)
	}
	b.Put(25, bytes.Repeat([]byte("x"), BufferSize))
	if at, got := b.From(0, 2*BufferSize); at != 25 || len(got) != BufferSize || b.End() != 25+BufferSize {
		t.Fatalf("full: %d, %d bytes", at, len(got))
	}
}

// expired is a context that does not wait.
func expired() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestEventsAreKeptUntilAcknowledged(t *testing.T) {
	h := NewHub(nil)
	first := h.Poll(context.Background(), "a", model.TerminalPoll{})
	if first.Epoch == "" || len(first.Events) != 0 {
		t.Fatalf("first poll = %+v", first)
	}
	for _, s := range []string{"l", "s"} {
		if err := h.Send("a", model.TerminalEvent{Data: []byte(s)}); err != nil {
			t.Fatal(err)
		}
	}
	poll := func(after int64) string {
		var out strings.Builder
		for _, ev := range h.Poll(expired(), "a", model.TerminalPoll{Epoch: first.Epoch, After: after}).Events {
			out.Write(ev.Data)
		}
		return out.String()
	}
	if got := poll(0); got != "ls" {
		t.Fatalf("got %q", got)
	}
	if got := poll(0); got != "ls" {
		t.Fatalf("a lost answer is not repeated: %q", got)
	}
	if got := poll(1); got != "s" {
		t.Fatalf("got %q", got)
	}
	if got := poll(2); got != "" {
		t.Fatalf("got %q", got)
	}
	if err := h.Send("a", model.TerminalEvent{Data: make([]byte, maxQueued+1)}); err == nil {
		t.Fatal("the queue has no limit")
	}
}

func TestPollWakesUp(t *testing.T) {
	h := NewHub(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got := make(chan model.TerminalPollReply)
	go func() { got <- h.Poll(ctx, "a", model.TerminalPoll{Epoch: h.epoch}) }()
	if err := h.Send("a", model.TerminalEvent{Cols: 80, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	if r := <-got; len(r.Events) != 1 || r.Events[0].Cols != 80 {
		t.Fatalf("got %+v", r)
	}
}

func TestRestartedServerGetsTheOldOutputFirst(t *testing.T) {
	h := NewHub(nil)
	r := h.Output("a", model.TerminalOutput{Epoch: "before", Offset: 500, Data: []byte("new")})
	if r.Next != 0 || r.Epoch != h.epoch {
		t.Fatalf("reply = %+v", r)
	}
	h.Output("a", model.TerminalOutput{Epoch: r.Epoch, Offset: 400, Data: bytes.Repeat([]byte("o"), 100)})
	h.Output("a", model.TerminalOutput{Epoch: r.Epoch, Offset: 500, Data: []byte("new")})
	if from, data, _ := h.Next(expired(), "a", 0); from != 400 || len(data) != 103 {
		t.Fatalf("from %d, %d bytes", from, len(data))
	}
}

func TestViewerGetsTheRestBeforeTheEnd(t *testing.T) {
	h := NewHub(nil)
	h.Output("a", model.TerminalOutput{Epoch: h.epoch, Data: []byte("bye")})
	h.End("a")
	if _, data, _ := h.Next(context.Background(), "a", 0); string(data) != "bye" {
		t.Fatalf("data = %q", data)
	}
	if _, data, ended := h.Next(context.Background(), "a", 3); data != nil || !ended {
		t.Fatalf("data = %q, ended = %v", data, ended)
	}
	if !h.WaitEnd(context.Background(), "a") {
		t.Fatal("it has ended")
	}
	if h.WaitEnd(expired(), "b") {
		t.Fatal("it has not ended")
	}
}

func TestTimesOfATerminal(t *testing.T) {
	now := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	h := NewHub(func() time.Time { return now })
	now = now.Add(time.Minute)
	// Not heard of since the server started.
	if s, u := h.Silence("a"), h.Unseen("a"); s != time.Minute || u != time.Minute {
		t.Fatalf("silence %v, unseen %v", s, u)
	}
	leave := h.Watch("a")
	h.Poll(expired(), "a", model.TerminalPoll{})
	now = now.Add(time.Hour)
	if s, u := h.Silence("a"), h.Unseen("a"); s != time.Hour || u != 0 {
		t.Fatalf("silence %v, unseen %v", s, u)
	}
	h.Sweep(nil)
	leave()
	now = now.Add(time.Hour)
	if u := h.Unseen("a"); u != time.Hour {
		t.Fatalf("unseen %v", u)
	}
	h.Sweep(map[string]bool{"a": true})
	if len(h.terms) != 1 {
		t.Fatal("an open terminal was forgotten")
	}
	h.Sweep(nil)
	if len(h.terms) != 0 {
		t.Fatal("it is still there")
	}
}
