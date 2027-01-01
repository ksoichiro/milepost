package updater

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/updater/release"
)

// fakeRunner records every command. The first word of a binary's content is its
// version and "bad" after it makes the server fail, so a swap or a rollback is
// visible without launching anything.
type fakeRunner struct {
	mu     sync.Mutex
	calls  []string
	failOn string // substring of the command line that fails
	backup string // path that `data backup` prints
	// installed is what `version --json` prints.
	installed string
	// stopLag is how many `launchctl print` calls still find the label after a
	// bootout. While it is above zero, bootstrap fails like launchd's
	// "Input/output error" for a label whose old process is still exiting.
	stopLag int
	lag     int
	// pids are the answers for systemd's MainPID. The last one repeats.
	pids []string
}

func (f *fakeRunner) Run(_ context.Context, _ string, out io.Writer, _ []string, name string, args ...string) error {
	line := name + " " + strings.Join(args, " ")
	launchctl := ""
	if name == "launchctl" && len(args) > 0 {
		launchctl = args[0]
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, line)
	loaded := f.lag > 0
	switch {
	case launchctl == "bootout":
		f.lag = f.stopLag
	case launchctl == "print" && loaded:
		f.lag--
	}
	if launchctl == "print" && !loaded {
		return errors.New("could not find service")
	}
	if launchctl == "bootstrap" && loaded {
		return errors.New("Bootstrap failed: 5: Input/output error")
	}
	if f.failOn != "" && strings.Contains(line, f.failOn) {
		_, _ = io.WriteString(out, "reason of the failure\n")
		return errors.New("fake failure")
	}
	switch {
	case slices.Equal(args, []string{"version", "--json"}):
		_, _ = io.WriteString(out, f.installed)
	case slices.Equal(args, []string{"version"}):
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		version, _, _ := strings.Cut(string(b), " ")
		_, _ = io.WriteString(out, "milepost "+version+"\n")
	case len(args) >= 2 && args[0] == "data" && args[1] == "backup":
		_, _ = io.WriteString(out, f.backup+"\n")
	case name == "systemctl" && slices.Contains(args, "show"):
		if len(f.pids) == 0 {
			return errors.New("no answer")
		}
		_, _ = io.WriteString(out, f.pids[0]+"\n")
		if len(f.pids) > 1 {
			f.pids = f.pids[1:]
		}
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

var target = sha("a")

// newUpdater returns an updater of an installed v1, with a published build of
// target whose binary has the content newBin.
func newUpdater(t *testing.T, f *fakeRunner, newBin string) (*Updater, Config, *builds) {
	t.Helper()
	home := t.TempDir()
	bin := filepath.Join(home, "bin", "fuda")
	f.backup = filepath.Join(home, "snapshot-1.db")
	if err := os.Mkdir(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.backup, []byte("the backup"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newBuilds(t)
	b.publish(t, target, "v2", newBin, 20)
	cfg := Config{
		StateDir: filepath.Join(home, "data", "updater"), BinaryPath: bin, DBPath: filepath.Join(home, "data", "fuda.db"),
		PreUpdateDB: filepath.Join(home, "state", "pre-update.db"), LockPath: filepath.Join(home, "state", "update.lock"),
		Source: b.src, Platform: testPlatform,
		Service: Launchd{
			Plist: "/p/fuda.plist", Label: "com.example.fuda", UpdaterLabel: "com.example.updater", UID: 501,
			LogFile: filepath.Join(home, "fuda.log"), PollInterval: 5 * time.Millisecond,
		},
		Health: func(context.Context) (string, error) {
			b, err := os.ReadFile(bin)
			version, bad, _ := strings.Cut(string(b), " ")
			if err != nil || bad != "" {
				return "", errors.New("connection refused")
			}
			return version, nil
		},
		SmokeStart: func(context.Context, string) (string, error) { return "v2", nil },
		Runner:     f, HealthTimeout: 50 * time.Millisecond, PollInterval: 5 * time.Millisecond,
	}
	return New(cfg), cfg, b
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Error(err)
	}
	return string(b)
}

func TestRunSuccessOrder(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{}
	u, cfg, _ := newUpdater(t, f, "v2")
	if err := u.Run(t.Context(), Request{SHA: target}); err != nil {
		t.Fatal(err)
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateSucceeded || st.ToVersion != "v2" || st.FromVersion != "v1" {
		t.Errorf("status = %+v", st)
	}
	order := []string{"/milepost version", "config check", "data backup", "launchctl bootout", "launchctl bootstrap", "launchctl kickstart -k gui/501/com.example.updater"}
	last := -1
	for _, sub := range order {
		i := f.has(sub)
		if i <= last {
			t.Errorf("%q at %d, want after %d (calls: %v)", sub, i, last, f.calls)
		}
		last = i
	}
	if got := content(t, cfg.BinaryPath); got != "v2" {
		t.Errorf("installed binary = %q", got)
	}
	// make rollback-vps and make rollback-vps-db read these two.
	if got := content(t, cfg.BinaryPath+".prev"); got != "v1" {
		t.Errorf("previous binary = %q", got)
	}
	if got := content(t, cfg.PreUpdateDB); got != "the backup" {
		t.Errorf("pre-update database = %q", got)
	}
	if fi, err := os.Stat(cfg.PreUpdateDB); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("pre-update database: %v, %v", fi, err)
	}
	if len(ListLogs(cfg.StateDir)) != 1 {
		t.Errorf("logs = %v", ListLogs(cfg.StateDir))
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(cfg.BinaryPath), "*")); len(left) != 2 {
		t.Errorf("left next to the binary: %v", left)
	}
	if _, err := os.Stat(filepath.Join(cfg.StateDir, "work")); err == nil {
		t.Error("the download was kept")
	}
}

// Nothing of production may change before the new binary passed every check.
func TestRunFailureBeforeBackupLeavesProductionUntouched(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		prepare func(f *fakeRunner, u *Updater, b *builds)
		message string
	}{
		"missing build":   {func(_ *fakeRunner, _ *Updater, b *builds) { clear(b.files) }, "no published build"},
		"wrong signature": {func(_ *fakeRunner, _ *Updater, b *builds) { b.files[release.SignatureName(target)] = nil }, "signature"},
		"wrong checksum": {func(_ *fakeRunner, _ *Updater, b *builds) {
			n := release.BinaryName(target, testPlatform)
			b.files[n] = bytes.Repeat([]byte("x"), len(b.files[n]))
		}, "SHA-256"},
		"older build": {func(f *fakeRunner, _ *Updater, _ *builds) { f.installed = `{"sequence":21}` }, "older"},
		"same build": {func(f *fakeRunner, _ *Updater, _ *builds) {
			f.installed = `{"commit":"` + target + `","clean":true,"sequence":20}`
		}, "running already"},
		"full disk": {func(_ *fakeRunner, u *Updater, _ *builds) {
			u.cfg.FreeSpace = func(string) (uint64, error) { return 10, nil }
		}, "disk space"},
		"does not run": {func(f *fakeRunner, _ *Updater, _ *builds) { f.failOn = "/milepost version" }, "does not run here"},
		"config check": {func(f *fakeRunner, _ *Updater, _ *builds) { f.failOn = "config check" }, "reason of the failure"},
		"smoke test": {func(_ *fakeRunner, u *Updater, _ *builds) {
			u.cfg.SmokeStart = func(context.Context, string) (string, error) { return "", errors.New("exited") }
		}, "smoke test failed: exited"},
		"smoke version": {func(_ *fakeRunner, u *Updater, _ *builds) {
			u.cfg.SmokeStart = func(context.Context, string) (string, error) { return "v9", nil }
		}, `smoke test: the staged build reports "v9"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &fakeRunner{}
			u, cfg, b := newUpdater(t, f, "v2")
			tc.prepare(f, u, b)
			if err := u.Run(t.Context(), Request{SHA: target}); err == nil {
				t.Fatal("Run succeeded")
			}
			if st := ReadStatus(cfg.StateDir); st.State != StateFailed || !strings.Contains(st.Message, tc.message) {
				t.Errorf("status = %+v", st)
			}
			for _, sub := range []string{"data backup", "launchctl"} {
				if f.has(sub) >= 0 {
					t.Errorf("%q ran before the gate passed", sub)
				}
			}
			if got := content(t, cfg.BinaryPath); got != "v1" {
				t.Errorf("installed binary = %q", got)
			}
		})
	}
}

// A build with local changes may be replaced by the published one of its commit.
func TestAllowedReplacesALocalBuild(t *testing.T) {
	t.Parallel()
	m := release.Manifest{Commit: target, Sequence: 20}
	for _, tc := range []struct {
		commit   string
		clean    bool
		sequence int
		ok       bool
	}{{target, false, 20, true}, {target, true, 20, false}, {"", false, 0, true}, {sha("b"), true, 19, true}, {sha("b"), true, 21, false}} {
		if err := Allowed(m, tc.commit, tc.clean, tc.sequence); (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

func TestRunRollbackOnHealthFailure(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{}
	u, cfg, _ := newUpdater(t, f, "v2 bad")
	if err := os.WriteFile(cfg.Service.(Launchd).LogFile, []byte("panic: no such table\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := u.Run(t.Context(), Request{SHA: target}); err == nil {
		t.Fatal("Run succeeded")
	}
	st := ReadStatus(cfg.StateDir)
	if st.State != StateRolledBack || !strings.Contains(st.Message, "did not become healthy") {
		t.Fatalf("status = %+v", st)
	}
	if i := f.has("data restore " + cfg.PreUpdateDB); i < 0 || i < f.has("launchctl bootout") {
		t.Errorf("restore missing or before bootout: %v", f.calls)
	}
	if got := content(t, cfg.BinaryPath); got != "v1" {
		t.Errorf("previous binary not back: %q", got)
	}
	if got := content(t, cfg.BinaryPath+".failed"); got != "v2 bad" {
		t.Errorf("failed binary = %q", got)
	}
	if f.has("launchctl kickstart") >= 0 {
		t.Error("the updater restarted itself after a rollback")
	}
	if log, _ := ReadLog(cfg.StateDir, ListLogs(cfg.StateDir)[0]); !strings.Contains(log, "no such table") {
		t.Errorf("the log does not have the reason:\n%s", log)
	}
}

// The old server is better than none, and the message must say what state the
// database is in.
func TestRunRollbackWithoutTheDatabase(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{failOn: "data restore"}
	u, cfg, _ := newUpdater(t, f, "v2 bad")
	if err := u.Run(t.Context(), Request{SHA: target}); err == nil {
		t.Fatal("Run succeeded")
	}
	st := ReadStatus(cfg.StateDir)
	if st.State != StateRolledBack || !strings.Contains(st.Message, "could not be restored from "+cfg.PreUpdateDB) {
		t.Errorf("status = %+v", st)
	}
	if f.has(cfg.BinaryPath+".prev data restore") < 0 {
		t.Errorf("the previous binary did not try: %v", f.calls)
	}
}

func TestRunOnSystemd(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{pids: []string{"10"}}
	u, cfg, _ := newUpdater(t, f, "v2")
	u.cfg.Service = Systemd{Unit: "milepost.service"}
	if err := u.Run(t.Context(), Request{SHA: target}); err != nil {
		t.Fatal(err)
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateSucceeded {
		t.Errorf("status = %+v", st)
	}
	stop, start := f.has("systemctl --user stop milepost.service"), f.has("systemctl --user start milepost.service")
	if stop < 0 || start < stop {
		t.Errorf("calls = %v", f.calls)
	}
}

// systemd starts a server that died again, so the process ID tells. Waiting for
// the whole time would only keep the old version away for longer.
func TestRunRollsBackAtOnceWhenTheServerDies(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{pids: []string{"10", "0", "12"}}
	u, cfg, _ := newUpdater(t, f, "v2 bad")
	u.cfg.Service = Systemd{Unit: "milepost.service"}
	u.cfg.HealthTimeout = time.Hour
	if err := u.Run(t.Context(), Request{SHA: target}); err == nil {
		t.Fatal("Run succeeded")
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateRolledBack || !strings.Contains(st.Message, "stopped while it was starting") {
		t.Errorf("status = %+v", st)
	} else if strings.Contains(st.Message, "connection refused") {
		// The health check only failed because the server had stopped. In the
		// message it would hide the sentence that says what happened.
		t.Errorf("the message has the health check in it: %q", st.Message)
	}
	if f.has("journalctl --user -u milepost.service") < 0 {
		t.Error("the server's log lines are missing")
	}
}

// The server was not stopped, so neither its binary nor its database changed.
func TestRunKeepsTheServerThatCannotBeStopped(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{pids: []string{"10"}, failOn: "systemctl --user stop"}
	u, cfg, _ := newUpdater(t, f, "v2")
	u.cfg.Service = Systemd{Unit: "milepost.service"}
	if err := u.Run(t.Context(), Request{SHA: target}); err == nil {
		t.Fatal("Run succeeded")
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateRolledBack {
		t.Errorf("status = %+v", st)
	}
	if got := content(t, cfg.BinaryPath); got != "v1" || f.has("data restore") >= 0 {
		t.Errorf("binary %q, calls %v", got, f.calls)
	}
}

// A machine that shuts down ends the updater. Going on would put the old binary
// next to a database that nobody restored.
func TestRunLeavesEverythingWhenItIsEnded(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{}
	u, cfg, _ := newUpdater(t, f, "v2 bad")
	u.cfg.HealthTimeout = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	health := cfg.Health
	u.cfg.Health = func(c context.Context) (string, error) {
		if ReadStatus(cfg.StateDir).State == StateVerifying {
			cancel()
		}
		return health(c)
	}
	if err := u.Run(ctx, Request{SHA: target}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateVerifying {
		t.Errorf("status = %+v", st)
	}
	if got := content(t, cfg.BinaryPath); got != "v2 bad" || f.has("data restore") >= 0 {
		t.Errorf("binary %q, calls %v", got, f.calls)
	}
	// The next start of the updater says so and lets the next request in.
	Once(t.Context(), u)
	st := ReadStatus(cfg.StateDir)
	if st.State != StateFailed || !strings.Contains(st.Message, "interrupted") || !strings.Contains(st.Message, cfg.PreUpdateDB) {
		t.Errorf("status = %+v", st)
	}
	if n := countCalls(f, "launchctl bootstrap"); n != 2 {
		t.Errorf("the server was started %d times, want 2", n)
	}
}

// A bootstrap right after bootout fails while the old server is still shutting
// down. The update must wait for the label to leave launchd instead of rolling
// back, which is what made the first attempt fail and the retry succeed.
func TestRunWaitsForOldServerToUnloadBeforeBootstrap(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{stopLag: 3}
	u, cfg, _ := newUpdater(t, f, "v2")
	if err := u.Run(t.Context(), Request{SHA: target}); err != nil {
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
	f := &fakeRunner{}
	u, cfg, _ := newUpdater(t, f, "v2")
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
	if err := u.Run(t.Context(), Request{SHA: target}); err != nil {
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
	f := &fakeRunner{}
	u, cfg, _ := newUpdater(t, f, "v2 bad")
	u.cfg.HealthTimeout = time.Hour
	pid := 100
	u.cfg.MigrationPID = func() int { pid++; return pid }
	if err := u.Run(t.Context(), Request{SHA: target}); err == nil {
		t.Fatal("Run succeeded")
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateRolledBack || !strings.Contains(st.Message, "stopped during a migration") {
		t.Errorf("status = %+v", st)
	}
}

func TestRunSecondHealthFailureIsFailedAndKeepsFiles(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{}
	u, cfg, _ := newUpdater(t, f, "v2 bad")
	// The previous binary is broken too, so the second check cannot pass.
	if err := os.WriteFile(cfg.BinaryPath, []byte("v1 bad"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := u.Run(t.Context(), Request{SHA: target}); err == nil {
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
