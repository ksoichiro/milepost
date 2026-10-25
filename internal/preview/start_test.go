package preview

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary double as a fake `fuda server run`, so Start
// can be exercised without building the real server.
func TestMain(m *testing.M) {
	if os.Getenv("FUDA_PREVIEW_FAKE") == "1" {
		runFakeServer()
		return
	}
	os.Exit(m.Run())
}

func runFakeServer() {
	_ = os.WriteFile(filepath.Join(os.Getenv("FUDA_DATA_DIR"), "env.txt"),
		[]byte(strings.Join(os.Environ(), "\n")+"\n"), 0o600)
	mux := http.NewServeMux()
	mux.HandleFunc(os.Getenv("FUDA_BASE_PATH")+"api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	_ = http.ListenAndServe(os.Getenv("FUDA_LISTEN"), mux)
	os.Exit(1)
}

type seedCall struct {
	url string
	env []string
}

func startFixture(t *testing.T) (Registry, string, *[]seedCall, StartOptions) {
	t.Helper()
	t.Setenv("FUDA_PREVIEW_FAKE", "1")
	t.Setenv("FUDA_TOKEN", "secret")
	reg := Registry{Root: t.TempDir()}
	wt := filepath.Join(t.TempDir(), "My-Tree")
	if err := os.Mkdir(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	calls := &[]seedCall{}
	o := StartOptions{
		Registry: reg,
		Worktree: wt,
		Binary:   os.Args[0],
		Commit:   "abc1234",
		Seed: func(_ context.Context, url string, env []string) error {
			*calls = append(*calls, seedCall{url, env})
			return nil
		},
	}
	return reg, "my-tree", calls, o
}

func stopAfter(t *testing.T, e Entry) {
	t.Cleanup(func() { _ = Stop(e.PID, time.Second) })
}

func TestStartRegistersAndSeeds(t *testing.T) {
	reg, name, calls, o := startFixture(t)
	e, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, e)
	if e.Name != name || !e.Running() || e.Commit != "abc1234" || e.Worktree != o.Worktree {
		t.Fatalf("entry = %+v", e)
	}
	saved, err := reg.Load(name)
	if err != nil || saved.PID != e.PID || saved.Port != e.Port {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
	if len(*calls) != 1 {
		t.Fatalf("seed calls = %d", len(*calls))
	}
	call := (*calls)[0]
	if want := "http://127.0.0.1:" + strconv.Itoa(e.Port) + "/" + name; call.url != want {
		t.Fatalf("seed url = %q, want %q", call.url, want)
	}
	if !contains(call.env, "XDG_CONFIG_HOME="+reg.ConfigDir(name)) {
		t.Fatalf("seed env lacks XDG_CONFIG_HOME: %v", call.env)
	}
	b, err := os.ReadFile(filepath.Join(reg.DataDir(name), "env.txt"))
	if err != nil {
		t.Fatal(err)
	}
	childEnv := strings.Split(strings.TrimSpace(string(b)), "\n")
	for _, want := range []string{
		"FUDA_BASE_PATH=/" + name + "/",
		"FUDA_INSTANCE_LABEL=" + name,
		"XDG_CONFIG_HOME=" + reg.ConfigDir(name),
		"FUDA_DATA_DIR=" + reg.DataDir(name),
	} {
		if !contains(childEnv, want) {
			t.Errorf("child env lacks %q", want)
		}
	}
	for _, kv := range childEnv {
		if strings.HasPrefix(kv, "FUDA_TOKEN=") {
			t.Errorf("child env leaks %q", kv)
		}
	}
}

func TestStartRestartKeepsData(t *testing.T) {
	reg, name, calls, o := startFixture(t)
	first, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, first)
	marker := filepath.Join(reg.DataDir(name), "marker")
	if err := os.WriteFile(marker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, second)
	if Alive(first.PID) {
		t.Fatal("first process still alive")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("marker lost: %v", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("seed calls = %d, want 1", len(*calls))
	}
	saved, _ := reg.Load(name)
	if saved.PID != second.PID {
		t.Fatalf("saved pid = %d, want %d", saved.PID, second.PID)
	}
}

func TestStartResetSeedsAgain(t *testing.T) {
	reg, name, calls, o := startFixture(t)
	first, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, first)
	marker := filepath.Join(reg.DataDir(name), "marker")
	if err := os.WriteFile(marker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	o.Reset = true
	second, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, second)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("marker should be gone, err = %v", err)
	}
	if len(*calls) != 2 {
		t.Fatalf("seed calls = %d, want 2", len(*calls))
	}
}

func TestStartRefusesNameHeldByOtherWorktree(t *testing.T) {
	reg, name, _, o := startFixture(t)
	other := t.TempDir()
	if err := reg.Save(Entry{Name: name, Worktree: other}); err != nil {
		t.Fatal(err)
	}
	_, err := Start(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), other) {
		t.Fatalf("err = %v, want mention of %s", err, other)
	}

	if err := reg.Save(Entry{Name: name, Worktree: filepath.Join(other, "gone")}); err != nil {
		t.Fatal(err)
	}
	e, err := Start(context.Background(), o)
	if err != nil {
		t.Fatalf("takeover failed: %v", err)
	}
	stopAfter(t, e)
	if e.Worktree != o.Worktree {
		t.Fatalf("worktree = %q", e.Worktree)
	}
}

func TestStopPreviewPurge(t *testing.T) {
	reg, name, _, o := startFixture(t)
	e, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, e)
	if err := StopPreview(reg, name, false); err != nil {
		t.Fatal(err)
	}
	if Alive(e.PID) {
		t.Fatal("process still alive")
	}
	if _, err := os.Stat(reg.Dir(name)); err != nil {
		t.Fatalf("dir should remain: %v", err)
	}
	if err := StopPreview(reg, name, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(reg.Dir(name)); !os.IsNotExist(err) {
		t.Fatalf("dir should be gone, err = %v", err)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestStartFailedFirstStartReseeds(t *testing.T) {
	reg, name, calls, o := startFixture(t)
	var failedURL string
	o.Seed = func(_ context.Context, url string, _ []string) error {
		failedURL = url
		return errors.New("seed boom")
	}
	if _, err := Start(context.Background(), o); err == nil {
		t.Fatal("want seed error")
	}
	if _, err := os.Stat(reg.DataDir(name)); !os.IsNotExist(err) {
		t.Fatalf("data dir should be removed, err = %v", err)
	}
	// The failed child must be gone, so its port stops answering.
	hostPort := strings.TrimPrefix(failedURL, "http://")
	hostPort, _, _ = strings.Cut(hostPort, "/")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", hostPort, 100*time.Millisecond)
		if err != nil {
			break
		}
		_ = c.Close()
		time.Sleep(50 * time.Millisecond)
	}
	if c, err := net.DialTimeout("tcp", hostPort, 100*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatal("failed child still serving")
	}

	o.Seed = func(_ context.Context, url string, env []string) error {
		*calls = append(*calls, seedCall{url, env})
		return nil
	}
	e, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, e)
	if len(*calls) != 1 {
		t.Fatalf("seed calls = %d, want 1", len(*calls))
	}
}

func TestStartBadBinaryLeavesNoDataDir(t *testing.T) {
	reg, name, calls, o := startFixture(t)
	good := o.Binary
	o.Binary = filepath.Join(t.TempDir(), "missing")
	if _, err := Start(context.Background(), o); err == nil {
		t.Fatal("want spawn error")
	}
	if _, err := os.Stat(reg.DataDir(name)); !os.IsNotExist(err) {
		t.Fatalf("data dir should be removed, err = %v", err)
	}
	o.Binary = good
	e, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, e)
	if len(*calls) != 1 {
		t.Fatalf("seed calls = %d, want 1", len(*calls))
	}
}
