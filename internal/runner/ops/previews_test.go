package ops

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/preview"
)

// healthyPort is the port of a server that answers as a preview does.
func healthyPort(t *testing.T) int {
	t.Helper()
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
	return port
}

func TestPreviewsForOtherMachines(t *testing.T) {
	port := healthyPort(t)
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

// The server compares the reported path with the one the session was created
// at, and it cannot resolve links on this machine.
func TestPreviewsNameTheWorktreeAsTheSessionDoes(t *testing.T) {
	port := healthyPort(t)
	t.Setenv("MILEPOST_PREVIEW_ORIGIN", "https://studio.example.ts.net:8443")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link := filepath.Join(dir, "real"), filepath.Join(dir, "link")
	inside, outside := filepath.Join(real, "mod", "mod-1"), filepath.Join(dir, "real-other")
	for _, d := range []string{inside, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	reg := preview.Registry{Root: t.TempDir()}
	for name, wt := range map[string]string{"mod-1": inside, "other": outside} {
		if err := reg.Save(preview.Entry{Name: name, Worktree: wt, Port: port, PID: os.Getpid()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ root, want string }{
		{link, filepath.Join(link, "mod", "mod-1")},
		{real, inside},
		{"", inside},
	} {
		r := &Runner{PreviewRegistry: reg, Agent: &agent.RemoteExecutor{Worktrees: agent.Worktrees{Root: tc.root}}}
		got := r.Previews()
		if len(got) != 2 || got[0].Worktree != tc.want || got[1].Worktree != outside {
			t.Errorf("root %q: previews = %+v, want %s and %s", tc.root, got, tc.want, outside)
		}
	}
}
