package preview

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func backendPort(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func get(t *testing.T, h http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	return getHost(t, h, "127.0.0.1:3833", target)
}

func getHost(t *testing.T, h http.Handler, host, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestProxyHostAllowlist(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	t.Setenv("MILEPOST_PREVIEW_ORIGIN", "https://mac.tail1234.ts.net:8443")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "hello from a")
	}))
	defer srv.Close()
	if err := reg.Save(Entry{Name: "a", Worktree: t.TempDir(), Port: backendPort(t, srv), PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	p := &Proxy{Registry: reg}
	for _, host := range []string{"127.0.0.1:3833", "localhost:3833", "[::1]:3833", "mac.tail1234.ts.net", "mac.tail1234.ts.net:8443", "MAC.tail1234.ts.net:8443"} {
		if rec := getHost(t, p, host, "/a/"); rec.Code != http.StatusOK {
			t.Errorf("Host %q: code = %d, want 200", host, rec.Code)
		}
	}
	for _, host := range []string{"evil.example", "evil.example:3833", "other.tail1234.ts.net", "mac.tail1234.ts.net.evil.example", ""} {
		for _, target := range []string{"/", "/a/"} {
			if rec := getHost(t, p, host, target); rec.Code != http.StatusForbidden {
				t.Errorf("Host %q %s: code = %d, want 403", host, target, rec.Code)
			}
		}
	}
}

func TestProxyHostAllowlistWithoutOrigin(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	t.Setenv("MILEPOST_PREVIEW_ORIGIN", "")
	p := &Proxy{Registry: reg}
	if rec := getHost(t, p, "127.0.0.1:3833", "/"); rec.Code != http.StatusOK {
		t.Fatalf("loopback: code = %d, want 200", rec.Code)
	}
	if rec := getHost(t, p, "mac.tail1234.ts.net", "/"); rec.Code != http.StatusForbidden {
		t.Fatalf("tailnet name without origin: code = %d, want 403", rec.Code)
	}
}

func TestProxyForwardsKeepingPath(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	var gotPath, gotQuery, gotHost string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotHost = r.URL.Path, r.URL.RawQuery, r.Host
		_, _ = io.WriteString(w, "hello from a")
	}))
	defer srv.Close()
	if err := reg.Save(Entry{Name: "a", Worktree: t.TempDir(), Port: backendPort(t, srv), PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	rec := get(t, &Proxy{Registry: reg}, "/a/api/v1/health?x=1")
	if rec.Code != http.StatusOK || rec.Body.String() != "hello from a" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if gotPath != "/a/api/v1/health" || gotQuery != "x=1" {
		t.Fatalf("backend saw %q ?%q", gotPath, gotQuery)
	}
	if !strings.HasPrefix(gotHost, "127.0.0.1:") {
		t.Fatalf("backend Host = %q, want loopback", gotHost)
	}
}

func TestProxyRedirectsBareName(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	rec := get(t, &Proxy{Registry: reg}, "/a?x=1")
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("code = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/a/?x=1" {
		t.Fatalf("Location = %q", loc)
	}
}

func TestProxyUnknownName(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	rec := get(t, &Proxy{Registry: reg}, "/nope/")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "nope") {
		t.Fatalf("body does not name the preview: %q", rec.Body.String())
	}
}

func TestProxyRejectsUnsafeNames(t *testing.T) {
	root := t.TempDir()
	reg := Registry{Root: root + "/reg"}
	// A decoy that a traversal would reach if the name were not validated.
	if err := (Registry{Root: root}).Save(Entry{Name: "reg", Worktree: "/x", Port: 1, PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/../", "/%2e%2e/", "/A/", "/a%2Fb/", "/a.b/"} {
		rec := get(t, &Proxy{Registry: reg}, target)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: code = %d, want 404", target, rec.Code)
		}
	}
}

func TestProxyStoppedPage(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	srv := httptest.NewServer(http.NotFoundHandler())
	port := backendPort(t, srv)
	srv.Close() // the port is now closed
	wt := "/work/<tree>"
	if err := reg.Save(Entry{Name: "a", Worktree: wt, Port: port, PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	rec := get(t, &Proxy{Registry: reg}, "/a/")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "make preview") || !strings.Contains(body, "/work/&lt;tree&gt;") {
		t.Fatalf("body = %q", body)
	}
	if strings.Contains(body, "·") {
		t.Fatalf("body shows a task separator without a task: %q", body)
	}

	if err := reg.Save(Entry{Name: "a", Worktree: wt, Port: port, PID: os.Getpid(), Task: "FUDA-52"}); err != nil {
		t.Fatal(err)
	}
	if body := get(t, &Proxy{Registry: reg}, "/a/").Body.String(); !strings.Contains(body, "FUDA-52 · a") {
		t.Fatalf("stopped page lacks task: %q", body)
	}
}

func TestProxyListPage(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK) // answers /up/api/v1/health
	}))
	defer srv.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closedPort := backendPort(t, closed)
	closed.Close()
	for name, port := range map[string]int{"up": backendPort(t, srv), "down": closedPort} {
		task := ""
		if name == "up" {
			task = "FUDA-52"
		}
		if err := reg.Save(Entry{Name: name, Worktree: "/w/" + name, Port: port, PID: os.Getpid(), Task: task}); err != nil {
			t.Fatal(err)
		}
	}
	rec := get(t, &Proxy{Registry: reg}, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`href="/up/"`, `href="/down/"`, "running", "stopped", `<span class="task">FUDA-52</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q: %s", want, body)
		}
	}
}

// The list is opened from a phone most of the time. Without a viewport meta
// tag mobile browsers lay it out at desktop width and shrink it.
func TestProxyPagesFitPhones(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	for _, path := range []string{"/", "/nope/"} {
		body := get(t, &Proxy{Registry: reg}, path).Body.String()
		if !strings.Contains(body, `<meta name="viewport" content="width=device-width, initial-scale=1">`) {
			t.Errorf("%s: no viewport meta: %s", path, body)
		}
	}
}

// startListeningChild runs the test binary as the fake preview server so the
// entry passes Running(), which needs a live pid and an answering port.
func startListeningChild(t *testing.T, name string) (pid, port int) {
	t.Helper()
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "MILEPOST_PREVIEW_FAKE=1", "MILEPOST_DATA_DIR="+t.TempDir(),
		"MILEPOST_BASE_PATH=/"+name+"/", fmt.Sprintf("MILEPOST_LISTEN=127.0.0.1:%d", port))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	e := Entry{Name: name, PID: cmd.Process.Pid, Port: port}
	for i := 0; i < 100 && !e.Running(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !e.Running() {
		t.Fatal("fake server did not start")
	}
	return e.PID, port
}

// worktreeDir makes a directory that looks like a git worktree root, which is
// what the sweeper and Start treat as a live worktree.
func worktreeDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /elsewhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// ageEntry backdates preview.json past the sweep grace period, standing for an
// entry that has sat untouched on disk.
func ageEntry(t *testing.T, reg Registry, name string) {
	t.Helper()
	old := time.Now().Add(-2 * sweepGrace)
	if err := os.Chtimes(reg.entryPath(name), old, old); err != nil {
		t.Fatal(err)
	}
}

func TestSweepSparesRecentlyWrittenEntry(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	if err := reg.Save(Entry{Name: "fresh", Worktree: t.TempDir() + "/gone"}); err != nil {
		t.Fatal(err)
	}
	if removed := (&Proxy{Registry: reg}).Sweep(); len(removed) != 0 {
		t.Fatalf("removed = %v", removed)
	}
	ageEntry(t, reg, "fresh")
	if removed := (&Proxy{Registry: reg}).Sweep(); len(removed) != 1 {
		t.Fatalf("removed = %v after aging", removed)
	}
}

// An entry that Start rewrote between the sweep's List and its Remove is no
// longer the one the sweep judged gone.
func TestSweepSparesEntryReplacedAfterList(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	gone := t.TempDir() + "/gone"
	if err := reg.Save(Entry{Name: "swap", Worktree: gone}); err != nil {
		t.Fatal(err)
	}
	ageEntry(t, reg, "swap")
	stale, err := reg.Load("swap")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(Entry{Name: "swap", Worktree: worktreeDir(t)}); err != nil {
		t.Fatal(err)
	}
	if (&Proxy{Registry: reg}).sweepEntry(stale) {
		t.Fatal("replaced entry was removed")
	}
	if _, err := reg.Load("swap"); err != nil {
		t.Fatal(err)
	}
}

func TestSweepSparesProcessWithoutListener(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	gone := t.TempDir() + "/gone"
	// A live pid with a closed port stands for a recycled pid.
	pid := startSleep(t)
	if err := reg.Save(Entry{Name: "gone", Worktree: gone, Port: 1, PID: pid}); err != nil {
		t.Fatal(err)
	}
	ageEntry(t, reg, "gone")
	removed := (&Proxy{Registry: reg}).Sweep()
	if len(removed) != 1 {
		t.Fatalf("removed = %v", removed)
	}
	if _, err := os.Stat(reg.Dir("gone")); !os.IsNotExist(err) {
		t.Fatalf("registry dir still there: %v", err)
	}
	if !Alive(pid) {
		t.Fatal("unrelated process was stopped")
	}
}

func TestSweepRemovesDeletedWorktree(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	gone := t.TempDir() + "/gone"
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	pid, port := startListeningChild(t, "gone")
	if err := reg.Save(Entry{Name: "gone", Worktree: gone, Port: port, PID: pid}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(Entry{Name: "kept", Worktree: worktreeDir(t), Port: 1, PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}

	ageEntry(t, reg, "gone")
	removed := (&Proxy{Registry: reg}).Sweep()
	if len(removed) != 1 || removed[0] != "gone" {
		t.Fatalf("removed = %v", removed)
	}
	if _, err := os.Stat(reg.Dir("gone")); !os.IsNotExist(err) {
		t.Fatalf("registry dir still there: %v", err)
	}
	if Alive(pid) {
		t.Fatal("process still alive")
	}
	if _, err := reg.Load("kept"); err != nil {
		t.Fatalf("kept entry lost: %v", err)
	}
}

// Removing a worktree can leave its directory behind when a tool writes into
// it afterwards (a session-end hook logging under the old cwd, say). Without
// .git it is no longer a worktree, so its preview goes.
func TestSweepRemovesWorktreeLeftoverDirectory(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	left := t.TempDir()
	if err := os.MkdirAll(filepath.Join(left, ".remember", "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(Entry{Name: "left", Worktree: left, Port: 1, PID: 1}); err != nil {
		t.Fatal(err)
	}
	ageEntry(t, reg, "left")
	if removed := (&Proxy{Registry: reg}).Sweep(); len(removed) != 1 || removed[0] != "left" {
		t.Fatalf("removed = %v", removed)
	}
	if _, err := os.Stat(reg.Dir("left")); !os.IsNotExist(err) {
		t.Fatalf("registry dir still there: %v", err)
	}
}

// A listener that is not a milepost server under this name must not count as the
// preview, even when the pid is alive.
func TestSweepSparesForeignListener(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	gone := t.TempDir() + "/gone"
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	pid := startSleep(t)
	if err := reg.Save(Entry{Name: "gone", Worktree: gone, Port: backendPort(t, srv), PID: pid}); err != nil {
		t.Fatal(err)
	}
	ageEntry(t, reg, "gone")
	if removed := (&Proxy{Registry: reg}).Sweep(); len(removed) != 1 {
		t.Fatalf("removed = %v", removed)
	}
	if !Alive(pid) {
		t.Fatal("unrelated process was stopped")
	}
}

// preview.json is attacker-shaped input as far as the sweeper is concerned:
// its name must never steer a delete.
func TestSweepIgnoresEntryWithMismatchedName(t *testing.T) {
	root := t.TempDir()
	reg := Registry{Root: filepath.Join(root, "reg")}
	if err := reg.Save(Entry{Name: "ok", Worktree: worktreeDir(t), Port: 1, PID: 1}); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "x")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(root, "gone")
	for dir, name := range map[string]string{"empty": "", "trav": "../x", "other": "ok"} {
		d := filepath.Join(reg.Root, dir)
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(Entry{Name: name, Worktree: gone, Port: 1, PID: 1})
		if err := os.WriteFile(filepath.Join(d, "preview.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if removed := (&Proxy{Registry: reg}).Sweep(); len(removed) != 0 {
		t.Fatalf("removed = %v", removed)
	}
	for _, p := range []string{reg.Root, outside, reg.Dir("ok"), filepath.Join(reg.Root, "empty"), filepath.Join(reg.Root, "trav")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was deleted: %v", p, err)
		}
	}
}
