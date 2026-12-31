package preview

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary double as a fake `milepost server run`, so Start
// can be exercised without building the real server.
func TestMain(m *testing.M) {
	if os.Getenv("MILEPOST_PREVIEW_FAKE") == "1" {
		runFakeServer()
		return
	}
	os.Exit(m.Run())
}

func runFakeServer() {
	if os.Getenv("MILEPOST_PREVIEW_FAKE_HANG") == "1" {
		_ = os.WriteFile(os.Getenv("MILEPOST_PREVIEW_PIDFILE"), []byte(strconv.Itoa(os.Getpid())), 0o600)
		select {} // never becomes healthy
	}
	_ = os.WriteFile(filepath.Join(os.Getenv("MILEPOST_DATA_DIR"), "env.txt"),
		[]byte(strings.Join(os.Environ(), "\n")+"\n"), 0o600)
	mux := http.NewServeMux()
	mux.HandleFunc(os.Getenv("MILEPOST_BASE_PATH")+"api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	_ = http.ListenAndServe(os.Getenv("MILEPOST_LISTEN"), mux)
	os.Exit(1)
}

type seedCall struct {
	url string
	env []string
}

func startFixture(t *testing.T) (Registry, string, *[]seedCall, StartOptions) {
	t.Helper()
	t.Setenv("MILEPOST_PREVIEW_FAKE", "1")
	t.Setenv("MILEPOST_TOKEN", "secret")
	t.Setenv("MILEPOST_MCP_REMOTE", "1")
	// What an agent session on a runner has in its environment.
	t.Setenv("MILEPOST_TOKEN_FILE", "/nonexistent/session-token")
	t.Setenv("MILEPOST_URL", "https://production.invalid")
	t.Setenv("MILEPOST_AGENT_ID", "session")
	reg := Registry{Root: t.TempDir()}
	wt := filepath.Join(t.TempDir(), "My-Tree")
	if err := os.Mkdir(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: /elsewhere\n"), 0o600); err != nil {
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
		"MILEPOST_BASE_PATH=/" + name + "/",
		"MILEPOST_INSTANCE_LABEL=" + name,
		"XDG_CONFIG_HOME=" + reg.ConfigDir(name),
		"MILEPOST_DATA_DIR=" + reg.DataDir(name),
	} {
		if !contains(childEnv, want) {
			t.Errorf("child env lacks %q", want)
		}
	}
	for who, env := range map[string][]string{"child": childEnv, "seed": call.env} {
		for _, kv := range env {
			switch k, _, _ := strings.Cut(kv, "="); k {
			case "MILEPOST_TOKEN", "MILEPOST_TOKEN_FILE", "MILEPOST_URL", "MILEPOST_AGENT_ID", "MILEPOST_MCP_REMOTE":
				t.Errorf("%s env leaks %q", who, kv)
			}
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
	other := worktreeDir(t)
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

	// A directory left behind by a removed worktree does not hold the name.
	left := t.TempDir()
	if err := reg.Save(Entry{Name: name, Worktree: left}); err != nil {
		t.Fatal(err)
	}
	e, err = Start(context.Background(), o)
	if err != nil {
		t.Fatalf("takeover from leftover directory failed: %v", err)
	}
	stopAfter(t, e)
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

func TestStopPreviewRejectsInvalidName(t *testing.T) {
	root := t.TempDir()
	reg := Registry{Root: filepath.Join(root, "reg")}
	if err := os.MkdirAll(filepath.Join(root, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "../x"} {
		if err := StopPreview(reg, name, true); err == nil || errors.Is(err, ErrNoPreview) {
			t.Errorf("StopPreview(%q) err = %v, want invalid-name error", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "x")); err != nil {
		t.Fatalf("directory outside the registry was touched: %v", err)
	}
}

// A cancelled context (Ctrl-C in milepost-preview) during the health wait must run
// the cleanup: no live child and no fresh data dir left behind.
func TestStartCancelledDuringHealthWaitCleansUp(t *testing.T) {
	reg, name, _, o := startFixture(t)
	t.Setenv("MILEPOST_PREVIEW_FAKE_HANG", "1")
	pidfile := filepath.Join(t.TempDir(), "pid")
	t.Setenv("MILEPOST_PREVIEW_PIDFILE", pidfile)
	ctx, cancel := context.WithCancel(context.Background())
	// Cancel only once the child has written its pid file. Before that Start may
	// still be running the demo repo's git commands (slow with commit signing
	// or under -race), and cancelling then means no child is ever started.
	go func() {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(pidfile); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	if _, err := Start(ctx, o); err == nil {
		t.Fatal("want cancellation error")
	}
	if _, err := os.Stat(reg.DataDir(name)); !os.IsNotExist(err) {
		t.Fatalf("fresh data dir should be removed, err = %v", err)
	}
	if _, err := reg.Load(name); !errors.Is(err, ErrNoPreview) {
		t.Fatalf("entry should not be saved, err = %v", err)
	}
	b, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatalf("hanging child never started: %v", err)
	}
	pid, _ := strconv.Atoi(string(b))
	if pid <= 0 {
		t.Fatalf("bad pid %q", b)
	}
	deadline := time.Now().Add(2 * time.Second)
	for Alive(pid) && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if Alive(pid) {
		_ = Stop(pid, time.Second)
		t.Fatal("child still alive after cancelled Start")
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

func childEnv(t *testing.T, reg Registry, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(reg.DataDir(name), "env.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestStartTaskLabelsAndSticks(t *testing.T) {
	reg, name, _, o := startFixture(t)
	task := "FUDA-52"
	o.Task = &task
	first, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, first)
	if first.Task != task {
		t.Fatalf("task = %q", first.Task)
	}
	if want := "MILEPOST_INSTANCE_LABEL=FUDA-52 · " + name; !contains(childEnv(t, reg, name), want) {
		t.Fatalf("child env lacks %q", want)
	}

	// A rerun without a task keeps the previous one.
	o.Task = nil
	second, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, second)
	if saved, _ := reg.Load(name); saved.Task != task {
		t.Fatalf("saved task = %q, want %q", saved.Task, task)
	}

	empty := ""
	o.Task = &empty
	third, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, third)
	if third.Task != "" {
		t.Fatalf("task = %q, want cleared", third.Task)
	}
	if want := "MILEPOST_INSTANCE_LABEL=" + name; !contains(childEnv(t, reg, name), want) {
		t.Fatalf("child env lacks %q", want)
	}
}

func TestStartRejectsInvalidTask(t *testing.T) {
	reg, name, _, o := startFixture(t)
	for _, task := range []string{"fuda-52", "FUDA", "FUDA-", "FUDA-1x", "A-1", "FUDA-52 x"} {
		o.Task = &task
		if _, err := Start(context.Background(), o); err == nil {
			t.Errorf("task %q: want error", task)
		}
	}
	if _, err := reg.Load(name); !errors.Is(err, ErrNoPreview) {
		t.Fatalf("entry should not be saved, err = %v", err)
	}
}

func TestEntryLabel(t *testing.T) {
	if got := (Entry{Name: "a"}).Label(); got != "a" {
		t.Errorf("label = %q", got)
	}
	if got := (Entry{Name: "a", Task: "FUDA-1"}).Label(); got != "FUDA-1 · a" {
		t.Errorf("label = %q", got)
	}
}

func TestPreviewEnvSetsAgentStub(t *testing.T) {
	t.Setenv("MILEPOST_PREVIEW_FAKE", "1")
	t.Setenv("MILEPOST_AGENT_STUB", "0")
	t.Setenv("MILEPOST_AGENT_WORKTREE_DIR", "/prod/worktrees")
	t.Setenv("MILEPOST_AGENT_IDLE_TIMEOUT", "1h")
	t.Setenv("MILEPOST_REPOS_DIR", "/prod/repos")
	reg, name, _, o := startFixture(t)
	e, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, e)
	b, err := os.ReadFile(filepath.Join(reg.DataDir(name), "env.txt"))
	if err != nil {
		t.Fatal(err)
	}
	childEnv := strings.Split(strings.TrimSpace(string(b)), "\n")
	wantDir := "MILEPOST_AGENT_WORKTREE_DIR=" + filepath.Join(reg.DataDir(name), "worktrees")
	wantHost := "MILEPOST_AGENT_HOST_URL=http://127.0.0.1:3833/" + name
	wantRepos := "MILEPOST_REPOS_DIR=" + filepath.Join(reg.DataDir(name), "repos")
	for _, want := range []string{"MILEPOST_AGENT_STUB=1", wantDir, wantHost, wantRepos} {
		if !contains(childEnv, want) {
			t.Errorf("child env lacks %q", want)
		}
	}
	for _, kv := range childEnv {
		if strings.HasPrefix(kv, "MILEPOST_AGENT_") && kv != "MILEPOST_AGENT_STUB=1" && kv != wantDir && kv != wantHost {
			t.Errorf("child env leaks %q", kv)
		}
		if strings.HasPrefix(kv, "MILEPOST_REPOS_DIR=") && kv != wantRepos {
			t.Errorf("child env leaks %q", kv)
		}
	}
}

func TestFreshPreviewCreatesDemoRepo(t *testing.T) {
	reg, name, calls, o := startFixture(t)
	e, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, e)
	repo := filepath.Join(reg.DataDir(name), "demo-repo")
	call := (*calls)[0]
	if !contains(call.env, "DEMO_REPO_PATH="+repo) {
		t.Fatalf("seed env lacks DEMO_REPO_PATH: %v", call.env)
	}
	out, err := exec.Command("git", "-C", repo, "rev-list", "--count", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(out)) != "1" {
		t.Fatalf("demo repo commits = %q, %v", out, err)
	}
}

// A sweep that runs while Start is still taking over a name (health wait and
// seed take seconds) must not delete the directory the new server is using.
func TestStartTakeoverSurvivesSweepBeforeSave(t *testing.T) {
	reg, name, _, o := startFixture(t)
	if err := reg.Save(Entry{Name: name, Worktree: filepath.Join(t.TempDir(), "gone")}); err != nil {
		t.Fatal(err)
	}
	ageEntry(t, reg, name)
	marker := filepath.Join(reg.DataDir(name), "marker")
	var removed []string
	o.Seed = func(context.Context, string, []string) error {
		if err := os.WriteFile(marker, []byte("x"), 0o600); err != nil {
			return err
		}
		removed = (&Proxy{Registry: reg}).Sweep()
		return nil
	}
	e, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	stopAfter(t, e)
	if len(removed) != 0 {
		t.Fatalf("sweep removed %v during takeover", removed)
	}
	for _, p := range []string{marker, reg.LogPath(name)} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s lost: %v", p, err)
		}
	}
}
