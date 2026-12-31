package preview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	healthTimeout = 10 * time.Second
	// stopGrace matches the server's own graceful shutdown timeout.
	stopGrace = 5 * time.Second
)

// DefaultProxyListen is where the preview proxy listens unless told otherwise.
// Hosts reach a preview server through it, so a restart on a new port does not
// strand them.
const DefaultProxyListen = "127.0.0.1:3833"

// StartOptions configures Start.
type StartOptions struct {
	Registry Registry
	Worktree string
	// Binary is the milepost executable to run as `<Binary> server run`.
	Binary string
	Commit string
	// Task is the milepost task ID to show next to the name. nil keeps the
	// previous entry's task, so a rerun need not repeat it; "" clears it.
	Task *string
	// Reset wipes the preview's data directory before starting.
	Reset bool
	// ProxyListen is the proxy's address, used for the URL hosts connect to.
	// Empty means DefaultProxyListen.
	ProxyListen string
	// Seed fills a freshly created data directory. url is the preview's
	// loopback URL without a trailing slash, env is the environment the
	// milepost CLI must run with so it reads the preview's own config.
	Seed func(ctx context.Context, url string, env []string) error
}

// previewEnv builds the child environment from the caller's. Everything that
// could point the preview at production (token, listen address, data dir, ...)
// is dropped before the preview's own values are added. An agent session on a
// runner has MILEPOST_URL and MILEPOST_TOKEN_FILE set: the preview does not know
// that token, so the seed would fail with 401. MILEPOST_MCP_REMOTE is
// dropped too, so a preview never turns off its MCP DNS rebinding check,
// which still guards its loopback port against direct requests.
func previewEnv(base []string, extra ...string) []string {
	drop := []string{"MILEPOST_URL=", "MILEPOST_TOKEN=", "MILEPOST_TOKEN_FILE=", "MILEPOST_LISTEN=", "MILEPOST_DATA_DIR=", "MILEPOST_BASE_PATH=", "MILEPOST_INSTANCE_LABEL=", "MILEPOST_MCP_REMOTE=", "XDG_CONFIG_HOME=", "MILEPOST_AGENT_"}
	var out []string
outer:
	for _, kv := range base {
		for _, p := range drop {
			if strings.HasPrefix(kv, p) {
				continue outer
			}
		}
		out = append(out, kv)
	}
	return append(out, extra...)
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// Start runs a preview server for the worktree and registers it. A previous
// process for the same name is stopped first, its data is kept unless Reset is
// set, and demo data is seeded only into a newly created data directory.
func Start(ctx context.Context, o StartOptions) (Entry, error) {
	reg := o.Registry
	name, err := Name(o.Worktree)
	if err != nil {
		return Entry{}, err
	}
	if o.Task != nil && *o.Task != "" && !validTask(*o.Task) {
		return Entry{}, fmt.Errorf("invalid task ID %q (want a milepost ID such as ABC-12)", *o.Task)
	}
	task := ""
	if o.Task != nil {
		task = *o.Task
	}
	prev, err := reg.Load(name)
	hadPrev := err == nil
	switch {
	case err == nil:
		if o.Task == nil && prev.Worktree == o.Worktree {
			task = prev.Task
		}
		// A name is held by the worktree that created it, unless that
		// worktree is gone (deleted and recreated under the same name).
		if prev.Worktree != o.Worktree {
			if !worktreeGone(prev.Worktree) {
				return Entry{}, fmt.Errorf("preview name %q is held by worktree %s, stop it there or remove it first", name, prev.Worktree)
			}
		}
		if prev.Owned() {
			if err := Stop(prev.PID, stopGrace); err != nil {
				return Entry{}, fmt.Errorf("stop previous preview: %w", err)
			}
		}
	case !errors.Is(err, ErrNoPreview):
		return Entry{}, err
	}

	// Claim the name before the slow part. Until Save at the end, a taken-over
	// entry would still name the deleted worktree, and the sweeper would
	// delete the directory the new server is using. This also refreshes the
	// entry's mtime, which the sweeper honours.
	if err := reg.Save(Entry{Name: name, Worktree: o.Worktree, Commit: o.Commit, Task: task}); err != nil {
		return Entry{}, err
	}

	data := reg.DataDir(name)
	if o.Reset {
		if err := os.RemoveAll(data); err != nil {
			return Entry{}, err
		}
	}
	_, statErr := os.Stat(data)
	fresh := errors.Is(statErr, os.ErrNotExist)
	if err := os.MkdirAll(data, 0o700); err != nil {
		return Entry{}, err
	}
	// Every failure from here on must stop the child and drop a data dir this
	// call created, or the next start would treat it as existing and skip
	// seeding.
	started := false
	var killChild func()
	defer func() {
		if started {
			return
		}
		if killChild != nil {
			killChild()
		}
		// Undo the claim so a failed start leaves the registry as it was.
		if hadPrev {
			_ = reg.Save(prev)
		} else {
			_ = os.Remove(reg.entryPath(name))
		}
		if fresh {
			_ = os.RemoveAll(data)
		}
	}()
	if err := os.MkdirAll(reg.ConfigDir(name), 0o700); err != nil {
		return Entry{}, err
	}

	// Agent sessions in a preview run against the stub claude and need a
	// repository to branch from, so a fresh preview gets a scratch one.
	demoRepo := filepath.Join(data, "demo-repo")
	if fresh {
		if err := initDemoRepo(ctx, demoRepo); err != nil {
			return Entry{}, err
		}
	}

	e := Entry{Name: name, Worktree: o.Worktree, Commit: o.Commit, Task: task}
	port, err := freePort()
	if err != nil {
		return Entry{}, err
	}
	logf, err := os.OpenFile(reg.LogPath(name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return Entry{}, err
	}
	defer func() { _ = logf.Close() }()

	proxy := o.ProxyListen
	if proxy == "" {
		proxy = DefaultProxyListen
	}
	// The path is the base path without its trailing slash, as hostServerURL
	// builds it.
	hostURL := "http://" + proxy + "/" + name
	cmd := exec.Command(o.Binary, "server", "run")
	cmd.Dir = o.Worktree
	cmd.Env = previewEnv(os.Environ(),
		"MILEPOST_LISTEN="+net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		"MILEPOST_DATA_DIR="+data,
		"MILEPOST_BASE_PATH=/"+name+"/",
		"MILEPOST_INSTANCE_LABEL="+e.Label(),
		"XDG_CONFIG_HOME="+reg.ConfigDir(name),
		"MILEPOST_AGENT_STUB=1",
		"MILEPOST_AGENT_HOST_URL="+hostURL,
		"MILEPOST_AGENT_WORKTREE_DIR="+filepath.Join(data, "worktrees"),
		// Create repository in a preview must not write into the owner's
		// ~/.milepost/repos.
		"MILEPOST_REPOS_DIR="+filepath.Join(data, "repos"),
	)
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return Entry{}, fmt.Errorf("start %s: %w", o.Binary, err)
	}
	exited := make(chan struct{})
	go func() { // reap the child so a long-lived caller leaves no zombie
		_ = cmd.Wait()
		close(exited)
	}()

	killChild = func() {
		_ = cmd.Process.Kill()
		<-exited
	}

	base := fmt.Sprintf("http://127.0.0.1:%d/%s", port, name)
	if err := waitHealthy(ctx, base+"/api/v1/health", exited); err != nil {
		return Entry{}, fmt.Errorf("%w\n%s", err, logTail(reg.LogPath(name)))
	}

	if fresh && o.Seed != nil {
		env := previewEnv(os.Environ(), "XDG_CONFIG_HOME="+reg.ConfigDir(name), "DEMO_REPO_PATH="+demoRepo)
		if err := o.Seed(ctx, base, env); err != nil {
			return Entry{}, fmt.Errorf("seed: %w", err)
		}
	}

	e.Port = port
	e.PID = cmd.Process.Pid
	e.StartedAt = time.Now().UTC()
	if err := reg.Save(e); err != nil {
		return Entry{}, err
	}
	started = true
	return e, nil
}

// initDemoRepo creates a git repository with one commit.
func initDemoRepo(ctx context.Context, dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Demo repository\n"), 0o600); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "."},
		{"-c", "user.name=milepost", "-c", "user.email=milepost@example.invalid", "commit", "-q", "-m", "Initial commit"},
	} {
		c := exec.CommandContext(ctx, "git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("demo repo: git %s: %w\n%s", args[0], err, out)
		}
	}
	return nil
}

func waitHealthy(ctx context.Context, url string, exited <-chan struct{}) error {
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-exited:
			return errors.New("preview server exited before becoming healthy")
		case <-ctx.Done():
			return fmt.Errorf("preview server not healthy at %s: %w", url, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func logTail(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	return strings.Join(lines, "\n")
}

// StopPreview stops the named preview's process. The directory (data, config,
// log) is kept unless purge is set. A missing process is not an error.
func StopPreview(reg Registry, name string, purge bool) error {
	e, err := reg.Load(name)
	if err != nil {
		return err
	}
	if e.Owned() {
		if err := Stop(e.PID, stopGrace); err != nil {
			return err
		}
	}
	if purge {
		return reg.Remove(name)
	}
	return nil
}
