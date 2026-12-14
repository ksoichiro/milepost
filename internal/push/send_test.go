package push

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func TestSendWebPushSubjectTTLAndUrgency(t *testing.T) {
	var header http.Header
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Clone()
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(ts.Close)

	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authKey := make([]byte, 16)
	if _, err := rand.Read(authKey); err != nil {
		t.Fatal(err)
	}
	sub := model.PushSubscription{Endpoint: ts.URL + "/x", P256dh: b64(priv.PublicKey().Bytes()), Auth: b64(authKey)}

	for subject, want := range map[string]string{
		"mailto:milepost@localhost":      "mailto:milepost@localhost",
		"https://milepost.example/owner": "https://milepost.example/owner",
	} {
		n, err := New(t.Context(), newStore(t), subject)
		if err != nil {
			t.Fatal(err)
		}
		status, err := n.sendWebPush(t.Context(), sub, []byte(`{}`))
		if err != nil || status != http.StatusCreated {
			t.Fatalf("send = %d, %v", status, err)
		}
		if got := header.Get("TTL"); got != "86400" {
			t.Errorf("TTL = %q", got)
		}
		if got := header.Get("Urgency"); got != "high" {
			t.Errorf("Urgency = %q", got)
		}
		// "vapid t=<jwt>, k=<key>"
		auth := header.Get("Authorization")
		_, rest, _ := strings.Cut(auth, "t=")
		jwt, _, _ := strings.Cut(rest, ",")
		parts := strings.Split(jwt, ".")
		if len(parts) != 3 {
			t.Fatalf("Authorization = %q", auth)
		}
		raw, err := base64.RawURLEncoding.DecodeString(parts[1])
		if err != nil {
			t.Fatal(err)
		}
		var claims struct {
			Sub string `json:"sub"`
		}
		if err := json.Unmarshal(raw, &claims); err != nil {
			t.Fatal(err)
		}
		if claims.Sub != want {
			t.Errorf("subject %q: sub = %q, want %q", subject, claims.Sub, want)
		}
	}
}

func TestRedactReplacesEndpoint(t *testing.T) {
	ep := "https://push.example/secret-token"
	got := redact(errors.New(`Post "`+ep+`": EOF`), ep)
	if strings.Contains(got, "secret-token") || !strings.Contains(got, "<push.example>") {
		t.Errorf("redact = %q", got)
	}
}

func TestRunKeepsSubscriptionOnOtherErrorsAndDoesNotRetry(t *testing.T) {
	st := newStore(t)
	n, err := New(t.Context(), st, "mailto:a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	n.send = func(context.Context, model.PushSubscription, []byte) (int, error) {
		calls++
		return 503, nil
	}
	_ = st.PutPushSubscription(t.Context(), sub("https://x/503", "", "", ""))
	runOnce(t, n)
	left, _ := st.ListPushSubscriptions(t.Context())
	if len(left) != 1 || calls != 1 {
		t.Errorf("left = %+v, calls = %d", left, calls)
	}
}
