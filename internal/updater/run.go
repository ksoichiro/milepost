package updater

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Runner runs one external command. Output goes to out, so a caller can
// capture it (git describe, the backup path) as well as log it.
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
// can replace the parts that need launchd, a real server or a network.
type Config struct {
	// StateDir is <DataDir>/updater. WorkDir (worktrees, staged builds)
	// defaults to <StateDir>/work.
	StateDir string
	WorkDir  string
	RepoPath string
	// BinaryPath is the installed milepost, replaced by the update.
	BinaryPath string
	// Plist and Label identify the production launchd agent; UpdaterLabel is
	// this agent, restarted last so the next update runs the new code.
	Plist        string
	Label        string
	UpdaterLabel string
	UID          int
	// Health returns the version the production server reports.
	Health func(ctx context.Context) (version string, err error)
	// MigrationPID returns the ID of the production server's process while it
	// applies migrations, and 0 otherwise. That time does not count towards
	// HealthTimeout.
	MigrationPID func() int
	// SmokeStart starts binary on a throwaway data dir and returns its version.
	SmokeStart    func(ctx context.Context, binary string) (version string, err error)
	Runner        Runner
	Now           func() time.Time
	HealthTimeout time.Duration
	// UnloadTimeout bounds the wait for a booted-out agent to leave launchd.
	UnloadTimeout time.Duration
	PollInterval  time.Duration
	// PATH is set for every command: launchd's own PATH has no go or pnpm.
	PATH string
}

// Updater runs updates.
type Updater struct{ cfg Config }

// New fills in the defaults.
func New(cfg Config) *Updater {
	if cfg.WorkDir == "" {
		cfg.WorkDir = filepath.Join(cfg.StateDir, "work")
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
	if cfg.HealthTimeout == 0 {
		cfg.HealthTimeout = 60 * time.Second
	}
	if cfg.UnloadTimeout == 0 {
		// The server's graceful shutdown alone takes up to 5 seconds.
		cfg.UnloadTimeout = 30 * time.Second
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = time.Second
	}
	return &Updater{cfg: cfg}
}

type run struct {
	u      *Updater
	req    Request
	log    io.Writer
	st     Status
	stage  string
	backup string
}

// Run performs one update. It returns nil only when the new version is
// serving. The status file tells the Web UI how it went.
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

	r := &run{u: u, req: req, log: logf, stage: filepath.Join(c.WorkDir, "stage-"+stamp)}
	r.st = Status{State: StateTesting, SHA: req.SHA, StartedAt: &started}
	if v, err := c.Health(ctx); err == nil {
		r.st.FromVersion = v
	}
	if err := os.MkdirAll(r.stage, 0o755); err != nil {
		return r.fail(err)
	}
	defer func() { _ = os.RemoveAll(r.stage) }()
	if err := r.setState(StateTesting); err != nil {
		return err
	}

	worktree := filepath.Join(c.WorkDir, "tree-"+stamp)
	version, err := r.prepare(ctx, worktree)
	defer r.removeWorktree(worktree)
	if err != nil {
		return r.fail(err)
	}
	r.st.ToVersion = version

	if err := r.build(ctx, worktree, version); err != nil {
		return r.fail(err)
	}
	if err := r.takeBackup(ctx); err != nil {
		return r.fail(err)
	}
	if err := r.swapAndVerify(ctx, version); err != nil {
		return r.rollBack(ctx, err)
	}
	if err := r.finish(StateSucceeded, "now running "+version); err != nil {
		return err
	}
	// Last: this kills this very process, so nothing may follow.
	_ = r.sh(ctx, "", nil, "launchctl", "kickstart", "-k", r.target(c.UpdaterLabel))
	return nil
}

func (r *run) env() []string { return []string{"PATH=" + r.u.cfg.PATH} }

// sh logs the command line and its output, and also copies the output to out
// when out is not nil.
func (r *run) sh(ctx context.Context, dir string, out io.Writer, name string, args ...string) error {
	return r.shEnv(ctx, dir, out, nil, name, args...)
}

func (r *run) shEnv(ctx context.Context, dir string, out io.Writer, extra []string, name string, args ...string) error {
	_, _ = fmt.Fprintf(r.log, "$ %s %s\n", name, strings.Join(args, " "))
	w := r.log
	if out != nil {
		w = io.MultiWriter(out, r.log)
	}
	err := r.u.cfg.Runner.Run(ctx, dir, w, append(r.env(), extra...), name, args...)
	if err != nil {
		_, _ = fmt.Fprintf(r.log, "-> %v\n", err)
	}
	return err
}

func (r *run) target(label string) string {
	return fmt.Sprintf("gui/%d/%s", r.u.cfg.UID, label)
}

func (r *run) domain() string { return fmt.Sprintf("gui/%d", r.u.cfg.UID) }

func (r *run) setState(s State) error {
	r.st.State = s
	return WriteStatus(r.u.cfg.StateDir, r.st)
}

func (r *run) finish(s State, msg string) error {
	t := r.u.cfg.Now().UTC()
	r.st.FinishedAt = &t
	r.st.Message = msg
	return r.setState(s)
}

// fail ends the update as failed and returns the cause.
func (r *run) fail(cause error) error {
	_ = r.finish(StateFailed, cause.Error())
	return cause
}

// prepare checks the SHA, adds the worktree, reads the version and runs the
// migration test. Production is untouched.
func (r *run) prepare(ctx context.Context, worktree string) (string, error) {
	c := r.u.cfg
	on, err := OnMain(ctx, c.RepoPath, r.req.SHA)
	if err != nil {
		return "", err
	}
	if !on {
		return "", fmt.Errorf("%s is not a commit on main", r.req.SHA)
	}
	if err := r.sh(ctx, c.RepoPath, nil, "git", "worktree", "add", "--detach", worktree, r.req.SHA); err != nil {
		return "", err
	}
	var desc bytes.Buffer
	if err := r.sh(ctx, worktree, &desc, "git", "describe", "--tags", "--match", "v*", "--always"); err != nil {
		return "", err
	}
	version := strings.TrimSpace(desc.String())
	if version != "" && version == r.st.FromVersion {
		return "", fmt.Errorf("already running %s", version)
	}
	if err := r.sh(ctx, worktree, nil, "go", "test", "-count=1", "-run", "TestMigrationsApplyToFreshDatabase", "./internal/store/"); err != nil {
		return "", fmt.Errorf("migration test failed: %w", err)
	}
	return version, nil
}

func (r *run) removeWorktree(worktree string) {
	_ = r.sh(context.WithoutCancel(context.Background()), r.u.cfg.RepoPath, nil, "git", "worktree", "remove", "--force", worktree)
}

// build installs into the stage directory and starts the result once.
func (r *run) build(ctx context.Context, worktree, version string) error {
	if err := r.setState(StateBuilding); err != nil {
		return err
	}
	if err := r.shEnv(ctx, worktree, nil, []string{"VERSION=" + version}, "make", "install", "INSTALL_DIR="+r.stage); err != nil {
		return fmt.Errorf("build failed: %w", err)
	}
	// The smoke test reads a throwaway config, so the production file is
	// checked here, with the build about to replace the running one.
	var chk bytes.Buffer
	if err := r.sh(ctx, "", &chk, filepath.Join(r.stage, "milepost"), "config", "check"); err != nil {
		// The reason (which key) is the command's last line, not the exit status.
		lines := strings.Split(strings.TrimSpace(chk.String()), "\n")
		return fmt.Errorf("config check failed: %s: %w", lines[len(lines)-1], err)
	}
	got, err := r.u.cfg.SmokeStart(ctx, filepath.Join(r.stage, "milepost"))
	if err != nil {
		return fmt.Errorf("smoke test failed: %w", err)
	}
	if got != version {
		return fmt.Errorf("smoke test: the staged build reports %q, want %q", got, version)
	}
	return nil
}

func (r *run) takeBackup(ctx context.Context) error {
	if err := r.setState(StateBackingUp); err != nil {
		return err
	}
	var out bytes.Buffer
	if err := r.sh(ctx, "", &out, r.u.cfg.BinaryPath, "data", "backup"); err != nil {
		return fmt.Errorf("backup failed: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	r.backup = strings.TrimSpace(lines[len(lines)-1])
	if r.backup == "" {
		return errors.New("backup printed no path")
	}
	return nil
}

func (r *run) prev() string { return r.u.cfg.BinaryPath + ".prev" }

func (r *run) swapAndVerify(ctx context.Context, version string) error {
	c := r.u.cfg
	if err := r.setState(StateSwapping); err != nil {
		return err
	}
	r.stopServer(ctx)
	if err := os.Rename(c.BinaryPath, r.prev()); err != nil {
		return fmt.Errorf("keep the previous binary: %w", err)
	}
	if err := os.Rename(filepath.Join(r.stage, "milepost"), c.BinaryPath); err != nil {
		return fmt.Errorf("install the new binary: %w", err)
	}
	if err := r.sh(ctx, "", nil, "launchctl", "bootstrap", r.domain(), c.Plist); err != nil {
		return fmt.Errorf("start the new server: %w", err)
	}
	if err := r.setState(StateVerifying); err != nil {
		return err
	}
	if err := r.waitHealth(ctx, func(v string) bool { return v == version }); err != nil {
		return fmt.Errorf("the new server did not become healthy: %w", err)
	}
	return nil
}

// stopServer boots the production agent out and waits until launchd has
// dropped it. bootout returns while the old process is still shutting down,
// and a bootstrap of the same label in that window fails with "Input/output
// error", which used to roll back the first attempt of an update. A timeout
// is only logged: the bootstrap that follows reports the real failure.
func (r *run) stopServer(ctx context.Context) {
	c := r.u.cfg
	target := r.target(c.Label)
	// The agent may already be stopped; bootout then fails and that is fine.
	_ = r.sh(ctx, "", nil, "launchctl", "bootout", target)
	deadline := time.Now().Add(c.UnloadTimeout)
	for {
		// print fails once the label is gone. Run it directly so the polling
		// does not fill the update log.
		if err := c.Runner.Run(ctx, "", io.Discard, r.env(), "launchctl", "print", target); err != nil {
			return
		}
		if time.Now().After(deadline) {
			_, _ = fmt.Fprintf(r.log, "%s still loaded after %s\n", target, c.UnloadTimeout)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.PollInterval):
		}
	}
}

func (r *run) waitHealth(ctx context.Context, ok func(string) bool) error {
	c := r.u.cfg
	deadline := time.Now().Add(c.HealthTimeout)
	var last error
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
			// launchd starts a server that died again, and that one migrates
			// again, so a new process ID means the migration does not work.
			if migrating != 0 && pid != migrating {
				return fmt.Errorf("the server stopped during a migration: %w", last)
			}
			if migrating == 0 {
				_, _ = fmt.Fprintln(r.log, "the server is migrating the database, waiting for it to finish")
			}
			migrating = pid
			deadline = time.Now().Add(c.HealthTimeout)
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
func (r *run) rollBack(ctx context.Context, cause error) error {
	c := r.u.cfg
	r.st.Message = cause.Error()
	_ = r.setState(StateRollingBack)
	_, _ = fmt.Fprintf(r.log, "rolling back: %v\n", cause)
	r.stopServer(ctx)
	// The staged binary restores the database, not the previous release,
	// which may not have the command yet. Once the swap moved it into place
	// the installed binary is the same file.
	restorer := filepath.Join(r.stage, "milepost")
	if _, err := os.Stat(restorer); err != nil {
		restorer = c.BinaryPath
	}
	if err := r.sh(ctx, "", nil, restorer, "data", "restore", r.backup); err != nil {
		_ = r.fail(fmt.Errorf("%v; restore failed: %w (backup %s, previous binary %s)", cause, err, r.backup, r.prev()))
		return cause
	}
	// Without a .prev the swap never started, so the installed binary is the old one.
	if _, err := os.Stat(r.prev()); err == nil {
		if err := os.Rename(r.prev(), c.BinaryPath); err != nil {
			_ = r.fail(fmt.Errorf("%v; put the previous binary back: %w", cause, err))
			return cause
		}
	}
	if err := r.sh(ctx, "", nil, "launchctl", "bootstrap", r.domain(), c.Plist); err != nil {
		_ = r.fail(fmt.Errorf("%v; start the previous server: %w", cause, err))
		return cause
	}
	from := r.st.FromVersion
	if err := r.waitHealth(ctx, func(v string) bool { return from == "" || v == from }); err != nil {
		_ = r.fail(fmt.Errorf("%v; the previous server did not become healthy: %w", cause, err))
		return cause
	}
	_ = r.finish(StateRolledBack, cause.Error())
	return cause
}
