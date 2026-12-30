package updater

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRunner records every command. The binary's content stands for its
// version: the fake health check reads it back, so a swap or a rollback is
// visible without launching anything.
type fakeRunner struct {
	mu      sync.Mutex
	calls   []string
	failOn  string // substring of the command line that fails
	newBin  string // content of the staged binary
	binPath string
	// stopLag is how many `launchctl print` calls still find the label after a
	// bootout. While it is above zero, bootstrap fails like launchd's
	// "Input/output error" for a label whose old process is still exiting.
	stopLag int
	lag     int
}

func (f *fakeRunner) Run(_ context.Context, _ string, out io.Writer, _ []string, name string, args ...string) error {
	line := name + " " + strings.Join(args, " ")
	launchctl := ""
	if name == "launchctl" && len(args) > 0 {
		launchctl = args[0]
	}
	f.mu.Lock()
	f.calls = append(f.calls, line)
	loaded := f.lag > 0
	switch {
	case launchctl == "bootout":
		f.lag = f.stopLag
	case launchctl == "print" && loaded:
		f.lag--
	}
	f.mu.Unlock()
	if launchctl == "print" && !loaded {
		return errors.New("could not find service")
	}
	if launchctl == "bootstrap" && loaded {
		return errors.New("Bootstrap failed: 5: Input/output error")
	}
	if f.failOn != "" && strings.Contains(line, f.failOn) {
		return errors.New("fake failure")
	}
	switch {
	case name == "git" && len(args) > 0 && args[0] == "describe":
		_, _ = io.WriteString(out, "v2\n")
	case name == "make":
		for _, a := range args {
			if dir, ok := strings.CutPrefix(a, "INSTALL_DIR="); ok {
				return os.WriteFile(filepath.Join(dir, "milepost"), []byte(f.newBin), 0o755)
			}
		}
	case len(args) >= 2 && args[0] == "data" && args[1] == "backup":
		_, _ = io.WriteString(out, "/data/backups/snapshot-1.db\n")
	}
	return nil
}

func (f *fakeRunner) has(sub string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, c := range f.calls {
		if strings.Contains(c, sub) {
			return i
		}
	}
	return -1
}

func newUpdater(t *testing.T, f *fakeRunner, smoke string) (*Updater, Config, string) {
	t.Helper()
	repo, mainSHA, _ := gitRepo(t)
	bin := filepath.Join(t.TempDir(), "fuda")
	if err := os.WriteFile(bin, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.binPath = bin
	cfg := Config{
		StateDir: t.TempDir(), RepoPath: repo, BinaryPath: bin,
		Plist: "/p/fuda.plist", Label: "com.example.fuda", UpdaterLabel: "com.example.updater", UID: 501,
		Health: func(context.Context) (string, error) {
			b, err := os.ReadFile(bin)
			if err != nil || string(b) == "bad" {
				return "", errors.New("connection refused")
			}
			return string(b), nil
		},
		SmokeStart: func(context.Context, string) (string, error) { return smoke, nil },
		Runner:     f, HealthTimeout: 50 * time.Millisecond, PollInterval: 5 * time.Millisecond,
	}
	return New(cfg), cfg, mainSHA
}

func TestRunSuccessOrder(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{newBin: "v2"}
	u, cfg, sha := newUpdater(t, f, "v2")
	if err := u.Run(t.Context(), Request{SHA: sha}); err != nil {
		t.Fatal(err)
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateSucceeded || st.ToVersion != "v2" || st.FromVersion != "v1" {
		t.Errorf("status = %+v", st)
	}
	order := []string{"worktree add", "go test", "make install", "config check", "data backup", "launchctl bootout", "launchctl bootstrap", "launchctl kickstart -k gui/501/com.example.updater"}
	last := -1
	for _, sub := range order {
		i := f.has(sub)
		if i <= last {
			t.Errorf("%q at %d, want after %d (calls: %v)", sub, i, last, f.calls)
		}
		last = i
	}
	if b, _ := os.ReadFile(cfg.BinaryPath); string(b) != "v2" {
		t.Errorf("installed binary = %q", b)
	}
	if len(ListLogs(cfg.StateDir)) != 1 {
		t.Errorf("logs = %v", ListLogs(cfg.StateDir))
	}
}

func TestRunFailureBeforeBackupLeavesProductionUntouched(t *testing.T) {
	t.Parallel()
	for _, failOn := range []string{"TestMigrationsApplyToFreshDatabase", "make install", "config check"} {
		f := &fakeRunner{newBin: "v2", failOn: failOn}
		u, cfg, sha := newUpdater(t, f, "v2")
		if err := u.Run(t.Context(), Request{SHA: sha}); err == nil {
			t.Fatalf("%s: Run succeeded", failOn)
		}
		if st := ReadStatus(cfg.StateDir); st.State != StateFailed {
			t.Errorf("%s: state = %s", failOn, st.State)
		}
		for _, sub := range []string{"data backup", "launchctl"} {
			if f.has(sub) >= 0 {
				t.Errorf("%s: %q ran before the gate passed", failOn, sub)
			}
		}
		if b, _ := os.ReadFile(cfg.BinaryPath); string(b) != "v1" {
			t.Errorf("%s: installed binary = %q", failOn, b)
		}
	}
}

func TestRunSmokeVersionMismatch(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{newBin: "v2"}
	u, cfg, sha := newUpdater(t, f, "v9")
	if err := u.Run(t.Context(), Request{SHA: sha}); err == nil {
		t.Fatal("Run succeeded")
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateFailed || !strings.Contains(st.Message, "smoke") {
		t.Errorf("status = %+v", st)
	}
	if f.has("data backup") >= 0 {
		t.Error("backup ran after a failed smoke test")
	}
}

func TestRunRejectsShaNotOnMain(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{newBin: "v2"}
	u, cfg, _ := newUpdater(t, f, "v2")
	_, _, side := gitRepoSide(t, cfg.RepoPath)
	if err := u.Run(t.Context(), Request{SHA: side}); err == nil {
		t.Fatal("Run accepted a SHA that is not on main")
	}
	if f.has("worktree add") >= 0 {
		t.Error("a worktree was created for a rejected SHA")
	}
}

func TestRunRollbackOnHealthFailure(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{newBin: "bad"}
	u, cfg, sha := newUpdater(t, f, "v2")
	if err := u.Run(t.Context(), Request{SHA: sha}); err == nil {
		t.Fatal("Run succeeded")
	}
	st := ReadStatus(cfg.StateDir)
	if st.State != StateRolledBack {
		t.Fatalf("status = %+v", st)
	}
	if i := f.has("data restore /data/backups/snapshot-1.db"); i < 0 || i < f.has("launchctl bootout") {
		t.Errorf("restore missing or before bootout: %v", f.calls)
	}
	if b, _ := os.ReadFile(cfg.BinaryPath); string(b) != "v1" {
		t.Errorf("previous binary not back: %q", b)
	}
	if f.has("launchctl kickstart") >= 0 {
		t.Error("the updater restarted itself after a rollback")
	}
}

// A bootstrap right after bootout fails while the old server is still shutting
// down. The update must wait for the label to leave launchd instead of rolling
// back, which is what made the first attempt fail and the retry succeed.
func TestRunWaitsForOldServerToUnloadBeforeBootstrap(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{newBin: "v2", stopLag: 3}
	u, cfg, sha := newUpdater(t, f, "v2")
	if err := u.Run(t.Context(), Request{SHA: sha}); err != nil {
		t.Fatal(err)
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateSucceeded {
		t.Errorf("status = %+v", st)
	}
	if f.has("data restore") >= 0 {
		t.Error("rolled back although the old server only needed time to exit")
	}
}

// A migration of a large database takes longer than HealthTimeout.
func TestRunWaitsForALongMigration(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{newBin: "v2"}
	u, cfg, sha := newUpdater(t, f, "v2")
	var until time.Time
	migrating := func() bool {
		if b, _ := os.ReadFile(cfg.BinaryPath); string(b) != "v2" {
			return false
		}
		if until.IsZero() {
			until = time.Now().Add(4 * cfg.HealthTimeout)
		}
		return time.Now().Before(until)
	}
	health := cfg.Health
	u.cfg.Health = func(ctx context.Context) (string, error) {
		if migrating() {
			return "", errors.New("connection refused")
		}
		return health(ctx)
	}
	u.cfg.MigrationPID = func() int {
		if migrating() {
			return 100
		}
		return 0
	}
	if err := u.Run(t.Context(), Request{SHA: sha}); err != nil {
		t.Fatal(err)
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateSucceeded {
		t.Errorf("status = %+v", st)
	}
}

// launchd starts a crashed server again, and each start migrates again. Waiting
// for as long as some server migrates would never end.
func TestRunRollsBackWhenTheServerDiesInAMigration(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{newBin: "bad"}
	u, cfg, sha := newUpdater(t, f, "v2")
	u.cfg.HealthTimeout = time.Hour
	pid := 100
	u.cfg.MigrationPID = func() int { pid++; return pid }
	if err := u.Run(t.Context(), Request{SHA: sha}); err == nil {
		t.Fatal("Run succeeded")
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateRolledBack || !strings.Contains(st.Message, "stopped during a migration") {
		t.Errorf("status = %+v", st)
	}
}

func TestRunSecondHealthFailureIsFailedAndKeepsFiles(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{newBin: "bad"}
	u, cfg, sha := newUpdater(t, f, "v2")
	// The previous binary is broken too, so the second check cannot pass.
	if err := os.WriteFile(cfg.BinaryPath, []byte("bad"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := u.Run(t.Context(), Request{SHA: sha}); err == nil {
		t.Fatal("Run succeeded")
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateFailed {
		t.Errorf("status = %+v", st)
	}
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c, "launchctl bootstrap") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("bootstrap ran %d times, want 2 (swap, rollback) and no loop", n)
	}
}

// The updater replaces its own binary by rename, so the running copy must keep
// reading its old inode.
func TestRenameKeepsRunningInode(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	old, next := filepath.Join(dir, "fuda"), filepath.Join(dir, "next")
	if err := os.WriteFile(old, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(next, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(old)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := os.Rename(next, old); err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	if string(b) != "old" {
		t.Errorf("open file reads %q after the rename, want old", b)
	}
}
