package ops

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"testing"

	"github.com/ksoichiro/milepost/internal/preview"
)

func TestPreviewsForOtherMachines(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	reg := preview.Registry{Root: t.TempDir()}
	for _, e := range []preview.Entry{
		{Name: "wt", Worktree: "/w/wt", Port: port, PID: os.Getpid()},
		{Name: "dead", Worktree: "/w/dead", Port: port, PID: 999999},
	} {
		if err := reg.Save(e); err != nil {
			t.Fatal(err)
		}
	}
	r := &Runner{PreviewRegistry: reg}
	t.Setenv("MILEPOST_PREVIEW_ORIGIN", "")
	if got := r.Previews(); len(got) != 0 {
		t.Fatalf("previews with a loopback address: %+v", got)
	}
	t.Setenv("MILEPOST_PREVIEW_ORIGIN", "https://studio.example.ts.net:8443")
	if got := r.Previews(); len(got) != 1 || got[0].Worktree != "/w/wt" || got[0].URL != "https://studio.example.ts.net:8443/wt/" {
		t.Fatalf("previews = %+v", got)
	}
}
