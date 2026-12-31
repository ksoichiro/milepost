package server_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

const (
	testPushPublic  = "BPublicKeyForTests"
	testPushPrivate = "SecretPrivateKeyForTests"
)

func pushServer(t *testing.T, publicKey string) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// A refine manager makes /api/v1/settings answer instead of 503, so the
	// leak test reads the real settings response.
	m := refine.NewManager(st, newGateRunner(), refine.Config{ClaudePath: "/usr/bin/claude", MaxConcurrent: 1}, "")
	t.Cleanup(m.Close)
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", PushPublicKey: publicKey, Refine: m}))
	t.Cleanup(ts.Close)
	return ts, st
}

func pushDo(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := testHTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func subBody(endpoint, quietStart string) string {
	return `{"endpoint":"` + endpoint + `","p256dh":"pk","auth":"au","quiet_start":"` + quietStart +
		`","quiet_end":"` + quietStart + `","quiet_tz":"` + map[bool]string{true: "Asia/Tokyo", false: ""}[quietStart != ""] + `"}`
}

func TestPushPublicKey(t *testing.T) {
	t.Parallel()
	ts, _ := pushServer(t, testPushPublic)
	code, body := pushDo(t, http.MethodGet, ts.URL+"/api/v1/push/public-key", "")
	if code != http.StatusOK || !strings.Contains(body, `"public_key":"`+testPushPublic+`"`) {
		t.Fatalf("got %d %s", code, body)
	}
}

func TestPushPublicKeyUnavailable(t *testing.T) {
	t.Parallel()
	ts, _ := pushServer(t, "")
	code, _ := pushDo(t, http.MethodGet, ts.URL+"/api/v1/push/public-key", "")
	if code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", code)
	}
}

func TestPutSubscriptionStoresAndReplaces(t *testing.T) {
	t.Parallel()
	ts, st := pushServer(t, testPushPublic)
	url := ts.URL + "/api/v1/push/subscription"
	ep := "https://push.example/abc"
	if code, b := pushDo(t, http.MethodPut, url, subBody(ep, "")); code != http.StatusNoContent {
		t.Fatalf("first put = %d %s", code, b)
	}
	if code, b := pushDo(t, http.MethodPut, url, subBody(ep, "22:00")); code != http.StatusNoContent {
		t.Fatalf("second put = %d %s", code, b)
	}
	subs, err := st.ListPushSubscriptions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 || subs[0].Endpoint != ep || subs[0].QuietStart != "22:00" || subs[0].QuietTZ != "Asia/Tokyo" {
		t.Fatalf("subs = %+v", subs)
	}
}

func TestPutSubscriptionInvalid422(t *testing.T) {
	t.Parallel()
	ts, _ := pushServer(t, testPushPublic)
	code, _ := pushDo(t, http.MethodPut, ts.URL+"/api/v1/push/subscription", subBody("not a url", ""))
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", code)
	}
}

func TestDeleteSubscriptionMissing204(t *testing.T) {
	t.Parallel()
	ts, _ := pushServer(t, testPushPublic)
	code, _ := pushDo(t, http.MethodDelete, ts.URL+"/api/v1/push/subscription?endpoint=https://push.example/none", "")
	if code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", code)
	}
}

func TestPrivateKeyNeverExposed(t *testing.T) {
	t.Parallel()
	ts, st := pushServer(t, testPushPublic)
	if _, _, err := st.EnsurePushKeys(context.Background(), func() (string, string, error) {
		return testPushPrivate, testPushPublic, nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/settings", "/api/openapi.json", "/api/v1/push/public-key", "/api/v1/data/export"} {
		code, body := pushDo(t, http.MethodGet, ts.URL+path, "")
		if code != http.StatusOK {
			t.Errorf("GET %s = %d", path, code)
		}
		for _, bad := range []string{"vapid_private_key", "vapid_private", testPushPrivate} {
			if strings.Contains(body, bad) {
				t.Errorf("GET %s leaks %q", path, bad)
			}
		}
	}
}

// The exact body the web client sends when no quiet hours are set.
func TestPutSubscriptionEmptyWindowAsSentByTheClient(t *testing.T) {
	t.Parallel()
	ts, st := pushServer(t, testPushPublic)
	body := `{"endpoint":"https://push.example/abc","p256dh":"pk","auth":"au","quiet_start":"","quiet_end":"","quiet_tz":""}`
	if code, b := pushDo(t, http.MethodPut, ts.URL+"/api/v1/push/subscription", body); code != http.StatusNoContent {
		t.Fatalf("put = %d %s", code, b)
	}
	subs, err := st.ListPushSubscriptions(context.Background())
	if err != nil || len(subs) != 1 || subs[0].QuietStart != "" || subs[0].QuietTZ != "" {
		t.Fatalf("subs = %+v, err = %v", subs, err)
	}
}

func TestSendPushNotification(t *testing.T) {
	st, err := storetest.Open(t.Context(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var got []model.PushMessage
	taken := true
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", PushMessage: func(m model.PushMessage) bool {
		got = append(got, m)
		return taken
	}}))
	t.Cleanup(ts.Close)
	url := ts.URL + "/api/v1/push/notifications"

	if code, body := pushDo(t, "POST", url, `{"title":"T","body":"B"}`); code != 200 || !strings.Contains(body, `"subscriptions":0`) {
		t.Fatalf("no browsers: %d %s", code, body)
	}
	if code, body := pushDo(t, "PUT", ts.URL+"/api/v1/push/subscription", subBody("https://push.example/1", "")); code != 204 {
		t.Fatalf("subscribe: %d %s", code, body)
	}
	if code, body := pushDo(t, "POST", url, `{"title":"T"}`); code != 200 || !strings.Contains(body, `"subscriptions":1`) {
		t.Fatalf("one browser: %d %s", code, body)
	}
	if len(got) != 2 || got[0] != (model.PushMessage{Title: "T", Body: "B"}) || got[1].Title != "T" {
		t.Errorf("messages = %+v", got)
	}
	for _, body := range []string{`{}`, `{"title":""}`, `{"title":"  "}`, `{"title":"` + strings.Repeat("x", 201) + `"}`} {
		if code, _ := pushDo(t, "POST", url, body); code != 422 {
			t.Errorf("%.20s: status %d, want 422", body, code)
		}
	}
	if len(got) != 2 {
		t.Errorf("a refused message was sent: %+v", got)
	}
	taken = false
	if code, _ := pushDo(t, "POST", url, `{"title":"T"}`); code != 503 {
		t.Errorf("full queue: status %d, want 503", code)
	}
}

func TestSendPushNotificationWithoutPush(t *testing.T) {
	ts, _ := pushServer(t, "")
	if code, _ := pushDo(t, "POST", ts.URL+"/api/v1/push/notifications", `{"title":"T"}`); code != 503 {
		t.Errorf("status %d, want 503", code)
	}
}
