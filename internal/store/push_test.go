package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func validSub() model.PushSubscription {
	return model.PushSubscription{
		Endpoint:   "https://push.example.com/abc",
		P256dh:     "key1",
		Auth:       "auth1",
		QuietStart: "22:00",
		QuietEnd:   "07:30",
		QuietTZ:    "Asia/Tokyo",
	}
}

func TestPutPushSubscriptionRoundTrip(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	in := validSub()
	if err := s.PutPushSubscription(ctx, in); err != nil {
		t.Fatalf("Put: %v", err)
	}
	got, err := s.ListPushSubscriptions(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	g := got[0]
	if g.Endpoint != in.Endpoint || g.P256dh != in.P256dh || g.Auth != in.Auth ||
		g.QuietStart != in.QuietStart || g.QuietEnd != in.QuietEnd || g.QuietTZ != in.QuietTZ {
		t.Errorf("got %+v, want %+v", g, in)
	}
	if g.CreatedAt.IsZero() || g.UpdatedAt.IsZero() {
		t.Errorf("timestamps not set: %+v", g)
	}
}

func TestPutPushSubscriptionReplaces(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.PutPushSubscription(ctx, validSub()); err != nil {
		t.Fatalf("Put: %v", err)
	}
	second := model.PushSubscription{Endpoint: validSub().Endpoint, P256dh: "key2", Auth: "auth2"}
	if err := s.PutPushSubscription(ctx, second); err != nil {
		t.Fatalf("Put 2: %v", err)
	}
	got, err := s.ListPushSubscriptions(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	g := got[0]
	if g.P256dh != "key2" || g.Auth != "auth2" || g.QuietStart != "" || g.QuietEnd != "" || g.QuietTZ != "" {
		t.Errorf("not replaced: %+v", g)
	}
}

func TestPutPushSubscriptionInvalid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		mod  func(*model.PushSubscription)
	}{
		{"bad endpoint", func(p *model.PushSubscription) { p.Endpoint = "not a url" }},
		{"relative endpoint", func(p *model.PushSubscription) { p.Endpoint = "/abc" }},
		{"ftp endpoint", func(p *model.PushSubscription) { p.Endpoint = "ftp://example.com/x" }},
		{"empty auth", func(p *model.PushSubscription) { p.Auth = "" }},
		{"empty p256dh", func(p *model.PushSubscription) { p.P256dh = "" }},
		{"start without end", func(p *model.PushSubscription) { p.QuietEnd = "" }},
		{"start without tz", func(p *model.PushSubscription) { p.QuietTZ = "" }},
		{"24:00", func(p *model.PushSubscription) { p.QuietStart = "24:00" }},
		{"9:5", func(p *model.PushSubscription) { p.QuietStart = "9:5" }},
		{"bad zone", func(p *model.PushSubscription) { p.QuietTZ = "Mars/Base" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStore(t)
			sub := validSub()
			tt.mod(&sub)
			err := s.PutPushSubscription(t.Context(), sub)
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestDeletePushSubscriptionMissing(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.DeletePushSubscription(ctx, "https://nope.example.com/x"); err != nil {
		t.Errorf("Delete missing: %v", err)
	}
	if err := s.PutPushSubscription(ctx, validSub()); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePushSubscription(ctx, validSub().Endpoint); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListPushSubscriptions(ctx)
	if err != nil || len(got) != 0 {
		t.Errorf("List = %v, %v; want empty", got, err)
	}
}

func TestEnsurePushKeysOnce(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	calls := 0
	gen := func() (string, string, error) {
		calls++
		return "priv-1", "pub-1", nil
	}
	priv, pub, err := s.EnsurePushKeys(ctx, gen)
	if err != nil || priv != "priv-1" || pub != "pub-1" {
		t.Fatalf("first = %q %q %v", priv, pub, err)
	}
	priv, pub, err = s.EnsurePushKeys(ctx, gen)
	if err != nil || priv != "priv-1" || pub != "pub-1" {
		t.Fatalf("second = %q %q %v", priv, pub, err)
	}
	if calls != 1 {
		t.Errorf("gen calls = %d, want 1", calls)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE key IN (?, ?)`,
		settingVAPIDPrivate, settingVAPIDPublic).Scan(&n); err != nil || n != 2 {
		t.Errorf("settings rows = %d, %v; want 2", n, err)
	}
}

func TestPutPushSubscriptionIgnoresZoneWithoutWindow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	sub := validSub()
	sub.QuietStart, sub.QuietEnd, sub.QuietTZ = "", "", "Asia/Tokyo"
	if err := s.PutPushSubscription(t.Context(), sub); err != nil {
		t.Fatalf("Put: %v", err)
	}
	got, err := s.ListPushSubscriptions(t.Context())
	if err != nil || len(got) != 1 {
		t.Fatalf("List: %v %+v", err, got)
	}
	if got[0].QuietTZ != "" || got[0].QuietStart != "" || got[0].QuietEnd != "" {
		t.Errorf("stored %+v, want empty window and zone", got[0])
	}
}
