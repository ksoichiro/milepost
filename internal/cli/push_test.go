package cli

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

func TestPushSend(t *testing.T) {
	st, err := storetest.Open(t.Context(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var got []model.PushMessage
	srv := httptest.NewServer(server.New(st, server.Options{Version: "test", PushMessage: func(m model.PushMessage) bool {
		got = append(got, m)
		return true
	}}))
	t.Cleanup(srv.Close)

	if out := mustRun(t, srv, "push", "send", "Test"); !strings.Contains(out, "no browser has notifications on") {
		t.Errorf("output without browsers = %q", out)
	}
	if err := st.PutPushSubscription(t.Context(), model.PushSubscription{Endpoint: "https://push.example/1", P256dh: "p", Auth: "a"}); err != nil {
		t.Fatal(err)
	}
	if out := mustRun(t, srv, "push", "send", "Test", "--body", "More"); out != "sent to 1 browser(s)\n" {
		t.Errorf("output = %q", out)
	}
	if out := mustRun(t, srv, "push", "send", "Test", "--json"); !strings.Contains(out, `"subscriptions": 1`) {
		t.Errorf("json output = %q", out)
	}
	if len(got) != 3 || got[1] != (model.PushMessage{Title: "Test", Body: "More"}) {
		t.Errorf("messages = %+v", got)
	}
	if _, err := runCLI(t, srv, "push", "send"); err == nil {
		t.Error("no title was accepted")
	}
}
