package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/ksoichiro/milepost/internal/updater/release"
)

// Runner runs one external command. Output goes to out, so a caller can
// capture it (the version, the backup path) as well as log it.
type Runner interface {
	Run(ctx context.Context, dir string, out io.Writer, env []string, name string, args ...string) error
}

// ExecRunner runs commands with os/exec.
type ExecRunner struct{}

// Run implements Runner.
func (ExecRunner) Run(ctx context.Context, dir string, out io.Writer, env []string, name string, args ...string) error {
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = dir
	c.Env = append(os.Environ(), env...)
	c.Stdout = out
	c.Stderr = out
	return c.Run()
}

// Config holds everything one update needs. The functions are fields so tests
// can replace the parts that need a service manager, a real server or a network.
type Config struct {
	// StateDir is <DataDir>/updater. WorkDir (downloads) defaults to
	// <StateDir>/work and is emptied by every update.
	StateDir string
	WorkDir  string
	// DBPath is the production database. Only its size is read here.
	DBPath string
	// BinaryPath is the installed milepost, replaced by the update. The previous
	// one stays next to it with .prev at the end.
	BinaryPath string
	// PreUpdateDB is the copy of the database from before the last update, and
	// LockPath the lock. scripts/vps-remote.sh uses the same two files.
	PreUpdateDB string
	LockPath    string
	Source      Source
	// Platform is the build to fetch, as GOOS-GOARCH.
	Platform string
	Service  Service
	// Health returns the version the production server reports.
	Health func(ctx context.Context) (version string, err error)
	// MigrationPID returns the ID of the production server's process while it
	// applies migrations, and 0 otherwise. That time does not count towards
	// HealthTimeout.
	MigrationPID func() int
	// SmokeStart starts binary on a throwaway data dir and returns its version.
	SmokeStart func(ctx context.Context, binary string) (version string, err error)
	// FreeSpace returns the free bytes of the file system that holds dir.
	FreeSpace     func(dir string) (uint64, error)
	Runner        Runner
	Now           func() time.Time
	HealthTimeout time.Duration
	PollInterval  time.Duration
	// PATH is set for every command: launchd's own PATH is almost empty.
	PATH string
}

// Updater runs updates.
type Updater struct{ cfg Config }

// New fills in the defaults.
func New(cfg Config) *Updater {
	if cfg.WorkDir == "" {
		cfg.WorkDir = filepath.Join(cfg.StateDir, "work")
	}
	if cfg.Platform == "" {
		cfg.Platform = runtime.GOOS + "-" + runtime.GOARCH
	}
	if cfg.PATH == "" {
		cfg.PATH = os.Getenv("PATH")
	}
	if cfg.Runner == nil {
		cfg.Runner = ExecRunner{}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.MigrationPID == nil {
		cfg.MigrationPID = func() int { return 0 }
	}
	if cfg.FreeSpace == nil {
		cfg.FreeSpace = freeSpace
	}
	if cfg.HealthTimeout == 0 {
		cfg.HealthTimeout = 60 * time.Second
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = time.Second
	}
	return &Updater{cfg: cfg}
}

type run struct {
	sh    Shell
	u     *Updater
	req   Request
	st    Status
	stage string
}

// Run performs one update. It returns nil only when the new version is
// serving. The status file tells the Web UI how it went, except when ctx ends
// first: the status then stays as it is and the next start marks it.
func (u *Updater) Run(ctx context.Context, req Request) error {
	c := u.cfg
	started := c.Now().UTC()
	stamp := started.Format("20060102-150405")
	if err := os.MkdirAll(LogDir(c.StateDir), 0o755); err != nil {
		return err
	}
	logf, err := os.Create(filepath.Join(LogDir(c.StateDir), stamp+".log"))
	if err != nil {
		return err
	}
	defer func() { _ = logf.Close() }()

	r := &run{
		sh: u.shell(logf), u: u, req: req, stage: filepath.Join(c.WorkDir, "stage-"+stamp),
		st: Status{SHA: req.SHA, StartedAt: &started},
	}
	if v, err := c.Health(ctx); err == nil {
		r.st.FromVersion = v
	}
	if err := r.setState(StateDownloading); err != nil {
		return err
	}
	// What an interrupted update left behind would pile up.
	_ = os.RemoveAll(c.WorkDir)
	if err := os.MkdirAll(r.stage, 0o755); err != nil {
		return r.fail(ctx, err)
	}
	defer func() { _ = os.RemoveAll(c.WorkDir) }()

	m, err := r.download(ctx)
	if err != nil {
		return r.fail(ctx, err)
	}
	if err := r.check(ctx, m); err != nil {
		return r.fail(ctx, err)
	}
	if err := r.takeBackup(ctx); err != nil {
		return r.fail(ctx, err)
	}
	if swapped, err := r.swapAndVerify(ctx, m.Version); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return r.rollBack(ctx, err, swapped)
	}
	if err := r.finish(StateSucceeded, "now running "+m.Version); err != nil {
		return err
	}
	// Last: this may kill this very process, so nothing may follow.
	c.Service.RestartUpdater(ctx, r.sh)
	return nil
}

func (u *Updater) shell(log io.Writer) Shell {
	return Shell{Runner: u.cfg.Runner, Env: []string{"PATH=" + u.cfg.PATH}, Log: log}
}

func (r *run) logf(format string, args ...any) { _, _ = fmt.Fprintf(r.sh.Log, format+"\n", args...) }

func (r *run) setState(s State) error {
	r.st.State = s
	return WriteStatus(r.u.cfg.StateDir, r.st)
}

func (r *run) finish(s State, msg string) error {
	t := r.u.cfg.Now().UTC()
	r.st.FinishedAt = &t
	r.st.Message = msg
	r.logf("%s: %s", s, msg)
	return r.setState(s)
}

// fail ends the update as failed and returns the cause.
func (r *run) fail(ctx context.Context, cause error) error {
	if ctx.Err() == nil {
		_ = r.finish(StateFailed, cause.Error())
	}
	return cause
}

func (r *run) staged() string { return filepath.Join(r.stage, "milepost") }

// installed is what `milepost version --json` says about the installed binary.
// An older one has fewer fields.
type installed struct {
	Commit   string `json:"commit"`
	Clean    bool   `json:"clean"`
	Sequence int    `json:"sequence"`
}

// download fetches the build of the requested commit. Production is untouched.
func (r *run) download(ctx context.Context) (release.Manifest, error) {
	c := r.u.cfg
	r.logf("reading the manifest of %s", r.req.SHA)
	m, err := c.Source.Manifest(ctx, r.req.SHA)
	if err != nil {
		return m, err
	}
	r.st.ToVersion = m.Version
	var out bytes.Buffer
	var now installed
	if err := r.sh.Run(ctx, &out, c.BinaryPath, "version", "--json"); err == nil {
		_ = json.Unmarshal(out.Bytes(), &now)
	}
	if err := Allowed(m, now.Commit, now.Clean, now.Sequence); err != nil {
		return m, err
	}
	if err := r.checkSpace(m); err != nil {
		return m, err
	}
	r.logf("downloading %s", release.BinaryName(m.Commit, c.Platform))
	return m, c.Source.Download(ctx, m, c.Platform, r.staged())
}

// Allowed refuses a build that would not be an update of the running binary.
// commit, clean and sequence describe that one. Sequence is 0 when it is not
// known, and a build with local changes may be replaced by its own commit.
func Allowed(m release.Manifest, commit string, clean bool, sequence int) error {
	if clean && m.Commit == commit {
		return fmt.Errorf("%s is running already", m.Version)
	}
	if m.Sequence < sequence {
		return fmt.Errorf("%s is older than the running build. To go back use make rollback-vps, or make deploy on a Mac", m.Version)
	}
	return nil
}

// checkSpace keeps an update from filling the disk, which would also stop the
// running server from writing.
func (r *run) checkSpace(m release.Manifest) error {
	c := r.u.cfg
	// The compressed file, the binary unpacked and its copy at the final place. A
	// Go binary compresses to about a third.
	need := uint64(m.Files[c.Platform].Size) * 8
	if fi, err := os.Stat(c.DBPath); err == nil {
		// The backup, its copy, and the room a migration needs.
		need += uint64(fi.Size()) * 3
	}
	free, err := c.FreeSpace(c.StateDir)
	if err != nil {
		r.logf("free space unknown: %v", err)
		return nil
	}
	if free < need {
		return fmt.Errorf("not enough disk space: %d MB free, the update needs %d MB", free>>20, need>>20+1)
	}
	return nil
}

func freeSpace(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	// The types of the fields differ between macOS and Linux.
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// check runs the new binary next to the production server.
func (r *run) check(ctx context.Context, m release.Manifest) error {
	if err := r.setState(StateChecking); err != nil {
		return err
	}
	var out bytes.Buffer
	if err := r.sh.Run(ctx, &out, r.staged(), "version"); err != nil {
		return fmt.Errorf("the new binary does not run here: %w", err)
	}
	if got := strings.TrimPrefix(lastLine(out.String()), "milepost "); got != m.Version {
		return fmt.Errorf("the new binary reports %q, want %q", got, m.Version)
	}
	// The smoke test reads a throwaway config, so the production file is
	// checked here, with the build about to replace the running one.
	out.Reset()
	if err := r.sh.Run(ctx, &out, r.staged(), "config", "check"); err != nil {
		// The reason (which key) is the command's last line, not the exit status.
		return fmt.Errorf("config check failed: %s: %w", lastLine(out.String()), err)
	}
	r.logf("starting the new binary on an empty database")
	got, err := r.u.cfg.SmokeStart(ctx, r.staged())
	if err != nil {
		return fmt.Errorf("smoke test failed: %w", err)
	}
	if got != m.Version {
		return fmt.Errorf("smoke test: the staged build reports %q, want %q", got, m.Version)
	}
	return nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// takeBackup also keeps a copy of its own, because the retention may delete the
// one in backups/ the same night.
func (r *run) takeBackup(ctx context.Context) error {
	c := r.u.cfg
	if err := r.setState(StateBackingUp); err != nil {
		return err
	}
	var out bytes.Buffer
	if err := r.sh.Run(ctx, &out, c.BinaryPath, "data", "backup"); err != nil {
		return fmt.Errorf("backup failed: %w", err)
	}
	path := lastLine(out.String())
	if path == "" {
		return errors.New("backup printed no path")
	}
	if err := os.MkdirAll(filepath.Dir(c.PreUpdateDB), 0o700); err != nil {
		return fmt.Errorf("keep the backup: %w", err)
	}
	if err := replaceWithCopy(path, c.PreUpdateDB, 0o600); err != nil {
		return fmt.Errorf("keep the backup: %w", err)
	}
	return nil
}

// replaceWithCopy copies next to the target first, so the target is always
// either the old file or the whole new one.
func replaceWithCopy(from, to string, mode os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp := to + ".tmp"
	if err := writeFile(tmp, mode, in); err != nil {
		return err
	}
	if err := os.Rename(tmp, to); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// replaceWithLink makes to a second name of from, without a moment in which to
// is missing.
func replaceWithLink(from, to string) error {
	tmp := to + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Link(from, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, to)
}

func (r *run) prev() string { return r.u.cfg.BinaryPath + ".prev" }

// swapAndVerify reports whether the new binary was put in place. The installed
// path always has a binary: a machine that restarts in the middle must find one.
func (r *run) swapAndVerify(ctx context.Context, version string) (swapped bool, err error) {
	c := r.u.cfg
	if err := r.setState(StateSwapping); err != nil {
		return false, err
	}
	// The download may be on another file system, where a rename is not possible.
	next := c.BinaryPath + ".update"
	if err := replaceWithCopy(r.staged(), next, 0o755); err != nil {
		return false, fmt.Errorf("install the new binary: %w", err)
	}
	defer func() { _ = os.Remove(next) }()
	if err := c.Service.Stop(ctx, r.sh); err != nil {
		return false, fmt.Errorf("stop the server: %w", err)
	}
	if err := replaceWithLink(c.BinaryPath, r.prev()); err != nil {
		return false, fmt.Errorf("keep the previous binary: %w", err)
	}
	if err := os.Rename(next, c.BinaryPath); err != nil {
		return false, fmt.Errorf("install the new binary: %w", err)
	}
	if err := c.Service.Start(ctx, r.sh); err != nil {
		return true, fmt.Errorf("start the new server: %w", err)
	}
	if err := r.setState(StateVerifying); err != nil {
		return true, err
	}
	if err := r.waitHealth(ctx, func(v string) bool { return v == version }); err != nil {
		return true, fmt.Errorf("the new server did not become healthy: %w", err)
	}
	return true, nil
}

func (r *run) waitHealth(ctx context.Context, ok func(string) bool) error {
	c := r.u.cfg
	deadline := time.Now().Add(c.HealthTimeout)
	var last error
	first, known := c.Service.PID(ctx, r.sh)
	migrating := 0
	for {
		v, err := c.Health(ctx)
		if err == nil && ok(v) {
			return nil
		}
		if err != nil {
			last = err
		} else {
			last = fmt.Errorf("server reports %q", v)
		}
		if pid := c.MigrationPID(); pid != 0 {
			// The service manager starts a server that died again, and that one
			// migrates again, so a new process ID means the migration does not work.
			if migrating != 0 && pid != migrating {
				r.logf("the last health check: %v", last)
				return errors.New("the server stopped during a migration, the log has its last lines")
			}
			if migrating == 0 {
				r.logf("the server is migrating the database, waiting for it to finish")
			}
			migrating = pid
			deadline = time.Now().Add(c.HealthTimeout)
		}
		if known {
			if pid, ok := c.Service.PID(ctx, r.sh); ok && (pid == 0 || pid != first) {
				r.logf("the last health check: %v", last)
				return errors.New("the server stopped while it was starting, the log has its last lines")
			}
		}
		if time.Now().After(deadline) {
			return last
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.PollInterval):
		}
	}
}

// rollBack goes back to the previous binary and the pre-update database. A
// failed second health check ends the update as failed and stops: the backup
// and both binaries stay for a manual recovery, so it never loops.
func (r *run) rollBack(ctx context.Context, cause error, swapped bool) error {
	c := r.u.cfg
	r.st.Message = cause.Error()
	_ = r.setState(StateRollingBack)
	r.logf("rolling back: %v", cause)
	note := ""
	if swapped {
		c.Service.LogTail(ctx, r.sh)
		if err := c.Service.Stop(ctx, r.sh); err != nil {
			_ = r.fail(ctx, fmt.Errorf("%w; stop the new server: %v (backup %s, previous binary %s)", cause, err, c.PreUpdateDB, r.prev()))
			return cause
		}
		if err := r.restore(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// A server with the old binary may still work with this database, and
			// the health check shows whether it does.
			note = fmt.Sprintf("; the database could not be restored from %s and stays as the new version left it: %v", c.PreUpdateDB, err)
		}
		if err := replaceWithLink(c.BinaryPath, c.BinaryPath+".failed"); err != nil {
			r.logf("keep the failed binary: %v", err)
		}
		if err := os.Rename(r.prev(), c.BinaryPath); err != nil {
			_ = r.fail(ctx, fmt.Errorf("%w; put the previous binary back: %v%s", cause, err, note))
			return cause
		}
	}
	if err := c.Service.Start(ctx, r.sh); err != nil {
		_ = r.fail(ctx, fmt.Errorf("%w; start the previous server: %v%s", cause, err, note))
		return cause
	}
	from := r.st.FromVersion
	if err := r.waitHealth(ctx, func(v string) bool { return from == "" || v == from }); err != nil {
		_ = r.fail(ctx, fmt.Errorf("%w; the previous server did not become healthy: %v%s", cause, err, note))
		return cause
	}
	_ = r.finish(StateRolledBack, cause.Error()+note)
	return cause
}

// restore tries the new binary first, because the previous one may be from
// before the command existed, and the previous one when the new one does not
// run at all.
func (r *run) restore(ctx context.Context) error {
	db := r.u.cfg.PreUpdateDB
	if r.sh.Run(ctx, nil, r.staged(), "data", "restore", db) == nil {
		return nil
	}
	return r.sh.Run(ctx, nil, r.prev(), "data", "restore", db)
}
