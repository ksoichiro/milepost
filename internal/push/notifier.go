package push

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SherClockHolmes/webpush-go"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

const (
	queueSize   = 64
	sendTimeout = 10 * time.Second
	pushTTL     = 86400
)

// event is one queued notification: exactly one field is set.
type event struct {
	agent  *model.AgentAttention
	refine *model.RefineFinished
	swtch  *model.AutoStartSwitch
	// analysis is an automatic refine analysis that found suggestions.
	analysis *model.AnalysisFinished
	// message is a notification with a text of its own.
	message *model.PushMessage
}

// Notifier turns agent attention and refine completion events into Web Push
// messages.
type Notifier struct {
	st      *store.Store
	subject string
	priv    string
	pub     string
	queue   chan event
	now     func() time.Time
	// send posts one encrypted message. It is a field so tests can avoid the
	// library, whose payload is encrypted per subscription.
	send    func(ctx context.Context, sub model.PushSubscription, body []byte) (status int, err error)
	handled atomic.Int64
}

// New loads the VAPID key pair from the store, generating it on first use.
func New(ctx context.Context, st *store.Store, subject string) (*Notifier, error) {
	priv, pub, err := st.EnsurePushKeys(ctx, webpush.GenerateVAPIDKeys)
	if err != nil {
		return nil, err
	}
	n := &Notifier{
		st:      st,
		subject: subject,
		priv:    priv,
		pub:     pub,
		queue:   make(chan event, queueSize),
		now:     time.Now,
	}
	n.send = n.sendWebPush
	return n, nil
}

// PublicKey is the VAPID public key browsers subscribe with.
func (n *Notifier) PublicKey() string { return n.pub }

// Enqueue hands an event to Run. It is called from the store's write path, so
// it must never block: when the queue is full the event is dropped.
func (n *Notifier) Enqueue(a model.AgentAttention) {
	n.enqueue(event{agent: &a}, "session", a.SessionID)
}

// EnqueueRefine is Enqueue for a refinement that finished.
func (n *Notifier) EnqueueRefine(f model.RefineFinished) {
	n.enqueue(event{refine: &f}, "refinement", f.RefinementID)
}

// EnqueueSwitch is Enqueue for an auto start that moved to another backend.
func (n *Notifier) EnqueueSwitch(w model.AutoStartSwitch) {
	n.enqueue(event{swtch: &w}, "task", w.DisplayID)
}

// EnqueueAnalysis is Enqueue for an automatic refine analysis that found
// suggestions.
func (n *Notifier) EnqueueAnalysis(f model.AnalysisFinished) {
	n.enqueue(event{analysis: &f}, "analysis", f.AnalysisID)
}

// EnqueueMessage is Enqueue for a notification that a script sends. It reports
// whether the queue took it, so that the caller can try again.
func (n *Notifier) EnqueueMessage(m model.PushMessage) bool {
	return n.enqueue(event{message: &m}, "message", m.Title)
}

func (n *Notifier) enqueue(e event, key, id string) bool {
	select {
	case n.queue <- e:
		return true
	default:
		slog.Warn("push queue full, dropping notification", key, id)
		return false
	}
}

// Run sends queued events until ctx is done.
func (n *Notifier) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-n.queue:
			n.handle(ctx, e)
			n.handled.Add(1)
		}
	}
}

func (n *Notifier) handle(ctx context.Context, e event) {
	var p Payload
	switch {
	case e.agent != nil:
		var ok bool
		if p, ok = NewPayload(*e.agent); !ok {
			return
		}
	case e.refine != nil:
		p = NewRefinePayload(*e.refine)
	case e.swtch != nil:
		p = NewSwitchPayload(*e.swtch)
	case e.analysis != nil:
		p = NewAnalysisPayload(*e.analysis)
	case e.message != nil:
		p = NewMessagePayload(*e.message)
	default:
		return
	}
	subs, err := n.st.ListPushSubscriptions(ctx)
	if err != nil {
		slog.Error("list push subscriptions", "err", err)
		return
	}
	if count, ok := n.needsYou(ctx); ok {
		p.NeedsYou = &count
	}
	// One goroutine per endpoint, and wait, so a slow push service delays
	// only itself and the next event starts after this one has settled.
	var wg sync.WaitGroup
	for _, sub := range subs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n.deliver(ctx, sub, p)
		}()
	}
	wg.Wait()
}

// needsYou counts the sessions that wait for the owner, the same set the web
// UI counts for its rail (needs_you and failed, and a chat's your_turn). It reports
// false on a read error, so the badge is left alone instead of cleared.
func (n *Notifier) needsYou(ctx context.Context) (int, bool) {
	items, err := n.st.AgentAttention(ctx)
	if err != nil {
		slog.Warn("count sessions that need the owner", "err", err)
		return 0, false
	}
	count := 0
	for _, it := range items {
		if it.Badge == "needs_you" || it.Badge == "failed" || (it.Kind == "chat" && it.Badge == "your_turn") {
			count++
		}
	}
	return count, true
}

func (n *Notifier) deliver(ctx context.Context, sub model.PushSubscription, p Payload) {
	p.Silent = Silent(n.now(), sub.QuietStart, sub.QuietEnd, sub.QuietTZ)
	body, err := json.Marshal(p)
	if err != nil {
		slog.Error("marshal push payload", "err", err)
		return
	}
	status, err := n.send(ctx, sub, body)
	switch {
	case status == http.StatusNotFound || status == http.StatusGone:
		if err := n.st.DeletePushSubscription(ctx, sub.Endpoint); err != nil {
			slog.Error("delete gone push subscription", "host", host(sub.Endpoint), "err", err)
		}
	case err != nil:
		slog.Warn("push failed", "host", host(sub.Endpoint), "err", redact(err, sub.Endpoint))
	case status >= 300:
		slog.Warn("push rejected", "host", host(sub.Endpoint), "status", status)
	}
}

func (n *Notifier) sendWebPush(ctx context.Context, sub model.PushSubscription, body []byte) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	// webpush-go prefixes "mailto:" to any subscriber that does not start
	// with "https:", so a subject that already has it would get it twice.
	resp, err := webpush.SendNotificationWithContext(ctx, body, &webpush.Subscription{
		Endpoint: sub.Endpoint,
		Keys:     webpush.Keys{Auth: sub.Auth, P256dh: sub.P256dh},
	}, &webpush.Options{
		Subscriber:      strings.TrimPrefix(n.subject, "mailto:"),
		VAPIDPublicKey:  n.pub,
		VAPIDPrivateKey: n.priv,
		TTL:             pushTTL,
		Urgency:         webpush.UrgencyHigh,
	})
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode, nil
}

// host returns only the host of an endpoint: the path identifies the browser
// and acts as a secret.
func host(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "invalid"
	}
	return u.Host
}

// redact removes the endpoint from an error text, since net/http errors
// include the full URL.
func redact(err error, endpoint string) string {
	return strings.ReplaceAll(err.Error(), endpoint, "<"+host(endpoint)+">")
}
