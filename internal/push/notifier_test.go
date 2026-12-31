package push

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := storetest.Open(t.Context(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func attention() model.AgentAttention {
	return model.AgentAttention{SessionID: "s1", DisplayID: "FUD-1", ProjectPrefix: "FUD", Title: "T", Badge: "your_turn"}
}

func sub(endpoint, qs, qe, tz string) model.PushSubscription {
	return model.PushSubscription{Endpoint: endpoint, P256dh: "p", Auth: "a", QuietStart: qs, QuietEnd: qe, QuietTZ: tz}
}

type sendRec struct {
	mu   sync.Mutex
	seen map[string]Payload
}

func (r *sendRec) send(_ context.Context, s model.PushSubscription, body []byte) (int, error) {
	var p Payload
	if err := json.Unmarshal(body, &p); err != nil {
		return 0, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen[s.Endpoint] = p
	return 201, nil
}

func runOnce(t *testing.T, n *Notifier) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { n.Run(ctx); close(done) }()
	n.Enqueue(attention())
	// Cancelling right away could stop Run before it takes the item.
	deadline := time.Now().Add(5 * time.Second)
	for n.handled.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("item was not handled")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
}

func TestRunSendsToEverySubscriptionWithOwnSilent(t *testing.T) {
	st := newStore(t)
	n, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	rec := &sendRec{seen: map[string]Payload{}}
	n.send = rec.send
	// A window that covers every instant vs. one that never matches.
	n.now = func() time.Time { return time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC) }
	ctx := t.Context()
	_ = st.PutPushSubscription(ctx, sub("https://a.example/1", "00:00", "23:59", "UTC"))
	_ = st.PutPushSubscription(ctx, sub("https://b.example/2", "", "", ""))
	runOnce(t, n)
	if len(rec.seen) != 2 {
		t.Fatalf("sent to %d, want 2", len(rec.seen))
	}
	if !rec.seen["https://a.example/1"].Silent || rec.seen["https://b.example/2"].Silent {
		t.Fatalf("silent flags wrong: %+v", rec.seen)
	}
}

func TestRunDeletesGoneSubscriptions(t *testing.T) {
	st := newStore(t)
	n, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]int{"https://x/404": 404, "https://x/410": 410, "https://x/500": 500}
	n.send = func(_ context.Context, s model.PushSubscription, _ []byte) (int, error) {
		return status[s.Endpoint], nil
	}
	for e := range status {
		_ = st.PutPushSubscription(t.Context(), sub(e, "", "", ""))
	}
	runOnce(t, n)
	left, _ := st.ListPushSubscriptions(t.Context())
	if len(left) != 1 || left[0].Endpoint != "https://x/500" {
		t.Fatalf("left = %+v", left)
	}
}

func TestRunOneSlowEndpointDoesNotDelayOthers(t *testing.T) {
	st := newStore(t)
	n, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	runDone := make(chan struct{})
	// Cleanups run last-in first-out: release the slow send, then wait for
	// Run, so the store is not closed under a running Run.
	t.Cleanup(func() { <-runDone })
	t.Cleanup(func() { close(release) })
	fast := make(chan struct{}, 1)
	n.send = func(ctx context.Context, s model.PushSubscription, _ []byte) (int, error) {
		if s.Endpoint == "https://a-slow/1" {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return 201, nil
		}
		fast <- struct{}{}
		return 201, nil
	}
	// Endpoints sort the slow one first, so a sequential sender would hit it
	// first and block until release.
	_ = st.PutPushSubscription(t.Context(), sub("https://a-slow/1", "", "", ""))
	_ = st.PutPushSubscription(t.Context(), sub("https://b-fast/2", "", "", ""))
	go func() { n.Run(t.Context()); close(runDone) }()
	n.Enqueue(attention())
	select {
	case <-fast:
	case <-time.After(2 * time.Second):
		t.Fatal("fast endpoint was delayed by the slow one")
	}
}

func TestEnqueueNeverBlocks(t *testing.T) {
	st := newStore(t)
	n, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		for range 65 {
			n.Enqueue(attention())
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Enqueue blocked")
	}
}

func TestNewKeepsKeysAcrossRestarts(t *testing.T) {
	st := newStore(t)
	a, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if a.PublicKey() == "" || a.PublicKey() != b.PublicKey() {
		t.Fatalf("keys differ: %q vs %q", a.PublicKey(), b.PublicKey())
	}
}

func TestRunSendsRefinePayloadWithOwnSilent(t *testing.T) {
	st := newStore(t)
	n, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	rec := &sendRec{seen: map[string]Payload{}}
	n.send = rec.send
	n.now = func() time.Time { return time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC) }
	_ = st.PutPushSubscription(t.Context(), sub("https://a.example/1", "00:00", "23:59", "UTC"))
	_ = st.PutPushSubscription(t.Context(), sub("https://b.example/2", "", "", ""))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { n.Run(ctx); close(done) }()
	n.EnqueueRefine(model.RefineFinished{RefinementID: "r1", DisplayID: "FUD-1", ProjectPrefix: "FUD", Title: "T", Outcome: model.RefineRefined})
	deadline := time.Now().Add(5 * time.Second)
	for n.handled.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("item was not handled")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	a, b := rec.seen["https://a.example/1"], rec.seen["https://b.example/2"]
	if a.Kind != "refine" || a.Tab != "detail" || a.Title != "FUD-1 refined" || a.Tag != "r1" || !a.Silent || b.Silent {
		t.Fatalf("payloads = %+v / %+v", a, b)
	}
}

func TestEnqueueRefineNeverBlocks(t *testing.T) {
	st := newStore(t)
	n, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		for range 65 {
			n.EnqueueRefine(model.RefineFinished{RefinementID: "r"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("EnqueueRefine blocked")
	}
}

func TestEnqueueAnalysisIsSent(t *testing.T) {
	st := newStore(t)
	n, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	rec := &sendRec{seen: map[string]Payload{}}
	n.send = rec.send
	_ = st.PutPushSubscription(t.Context(), sub("https://a.example/1", "", "", ""))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { n.Run(ctx); close(done) }()
	n.EnqueueAnalysis(model.AnalysisFinished{AnalysisID: "a1", ProjectPrefix: "FUD", Suggestions: 2})
	deadline := time.Now().Add(5 * time.Second)
	for n.handled.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("item was not handled")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if p := rec.seen["https://a.example/1"]; p.Kind != "analysis" || p.ProjectPrefix != "FUD" || p.Title != "2 refine suggestions to review" {
		t.Errorf("payload = %+v", p)
	}
}

func TestRunAddsNeedsYouCountToPayload(t *testing.T) {
	st := newStore(t)
	n, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	rec := &sendRec{seen: map[string]Payload{}}
	n.send = rec.send
	_ = st.PutPushSubscription(t.Context(), sub("https://a.example/1", "", "", ""))
	runOnce(t, n)
	got := rec.seen["https://a.example/1"].NeedsYou
	// No sessions exist, so the count is zero, which must differ from absent.
	if got == nil || *got != 0 {
		t.Fatalf("NeedsYou = %v, want 0", got)
	}
}

func TestPayloadOmitsNeedsYouWhenUnset(t *testing.T) {
	b, err := json.Marshal(Payload{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "needs_you") {
		t.Fatalf("payload = %s", b)
	}
}

func TestEnqueueMessageIsSent(t *testing.T) {
	st := newStore(t)
	n, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	rec := &sendRec{seen: map[string]Payload{}}
	n.send = rec.send
	_ = st.PutPushSubscription(t.Context(), sub("https://a.example/1", "", "", ""))
	if !n.EnqueueMessage(model.PushMessage{Title: "Off-site backup failed", Body: "no space"}) {
		t.Fatal("message was dropped")
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { n.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for n.handled.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("item was not handled")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	rec.mu.Lock()
	defer rec.mu.Unlock()
	p := rec.seen["https://a.example/1"]
	if p.Title != "Off-site backup failed" || p.Body != "no space" || p.Kind != "message" || p.Tag == "" || p.DisplayID != "" {
		t.Errorf("payload = %+v", p)
	}
}

func TestEnqueueMessageReportsAFullQueue(t *testing.T) {
	n, err := New(t.Context(), newStore(t), "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	for range queueSize {
		if !n.EnqueueMessage(model.PushMessage{Title: "x"}) {
			t.Fatal("message was dropped before the queue was full")
		}
	}
	if n.EnqueueMessage(model.PushMessage{Title: "x"}) {
		t.Error("a full queue took the message")
	}
}
