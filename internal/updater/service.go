package updater

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// Shell runs the commands of one update.
type Shell struct {
	Runner Runner
	Env    []string
	Log    io.Writer
}

// Run logs the command line and its output, and also copies the output to out
// when out is not nil.
func (s Shell) Run(ctx context.Context, out io.Writer, name string, args ...string) error {
	_, _ = fmt.Fprintf(s.Log, "$ %s %s\n", name, strings.Join(args, " "))
	w := s.Log
	if out != nil {
		w = io.MultiWriter(out, s.Log)
	}
	err := s.Runner.Run(ctx, "", w, s.Env, name, args...)
	if err != nil {
		_, _ = fmt.Fprintf(s.Log, "-> %v\n", err)
	}
	return err
}

// Quiet is Run without the log, for commands that are repeated.
func (s Shell) Quiet(ctx context.Context, out io.Writer, name string, args ...string) error {
	return s.Runner.Run(ctx, "", out, s.Env, name, args...)
}

// Service controls the process of the production server.
type Service interface {
	// Stop returns once the server has ended.
	Stop(ctx context.Context, sh Shell) error
	Start(ctx context.Context, sh Shell) error
	// PID returns the process ID of the server, 0 when none runs, and false when
	// the service manager is not asked for it.
	PID(ctx context.Context, sh Shell) (int, bool)
	// LogTail writes the last log lines of the server to the update log.
	LogTail(ctx context.Context, sh Shell)
	// RestartUpdater makes an updater that stays running use the new binary. It
	// may end this very process.
	RestartUpdater(ctx context.Context, sh Shell)
}

// Launchd is the server as a launchd agent.
type Launchd struct {
	// Plist and Label identify the production agent. UpdaterLabel is the agent
	// of the updater.
	Plist        string
	Label        string
	UpdaterLabel string
	UID          int
	// LogFile is where the agent's plist sends the server's output.
	LogFile string
	// UnloadTimeout bounds the wait for a booted-out agent to leave launchd.
	UnloadTimeout time.Duration
	PollInterval  time.Duration
}

func (l Launchd) target(label string) string { return fmt.Sprintf("gui/%d/%s", l.UID, label) }

// Stop boots the production agent out and waits until launchd has dropped it.
// bootout returns while the old process is still shutting down, and a bootstrap
// of the same label in that window fails with "Input/output error", which used
// to roll back the first attempt of an update. A timeout is only logged: the
// bootstrap that follows reports the real failure.
func (l Launchd) Stop(ctx context.Context, sh Shell) error {
	timeout, poll := l.UnloadTimeout, l.PollInterval
	if timeout == 0 {
		// The server's graceful shutdown alone takes up to 5 seconds.
		timeout = 30 * time.Second
	}
	if poll == 0 {
		poll = time.Second
	}
	target := l.target(l.Label)
	// The agent may already be stopped; bootout then fails and that is fine.
	_ = sh.Run(ctx, nil, "launchctl", "bootout", target)
	deadline := time.Now().Add(timeout)
	for {
		// print fails once the label is gone.
		if err := sh.Quiet(ctx, io.Discard, "launchctl", "print", target); err != nil {
			return nil
		}
		if time.Now().After(deadline) {
			_, _ = fmt.Fprintf(sh.Log, "%s still loaded after %s\n", target, timeout)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// Start implements Service.
func (l Launchd) Start(ctx context.Context, sh Shell) error {
	return sh.Run(ctx, nil, "launchctl", "bootstrap", fmt.Sprintf("gui/%d", l.UID), l.Plist)
}

// PID implements Service. The output of `launchctl print` is not a stable
// format, so launchd is not asked.
func (l Launchd) PID(context.Context, Shell) (int, bool) { return 0, false }

// LogTail implements Service.
func (l Launchd) LogTail(_ context.Context, sh Shell) {
	f, err := os.Open(l.LogFile)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	const most = 8 << 10
	if fi, err := f.Stat(); err == nil && fi.Size() > most {
		_, _ = f.Seek(-most, io.SeekEnd)
	}
	b, _ := io.ReadAll(io.LimitReader(f, most))
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	_, _ = fmt.Fprintf(sh.Log, "the last lines of %s:\n%s\n", l.LogFile, strings.Join(lines[max(0, len(lines)-20):], "\n"))
}

// RestartUpdater implements Service.
func (l Launchd) RestartUpdater(ctx context.Context, sh Shell) {
	_ = sh.Run(ctx, nil, "launchctl", "kickstart", "-k", l.target(l.UpdaterLabel))
}

// Systemd is the server as a user unit of systemd.
type Systemd struct{ Unit string }

// Stop implements Service.
func (s Systemd) Stop(ctx context.Context, sh Shell) error {
	return sh.Run(ctx, nil, "systemctl", "--user", "stop", s.Unit)
}

// Start implements Service.
func (s Systemd) Start(ctx context.Context, sh Shell) error {
	return sh.Run(ctx, nil, "systemctl", "--user", "start", s.Unit)
}

// PID implements Service.
func (s Systemd) PID(ctx context.Context, sh Shell) (int, bool) {
	var out bytes.Buffer
	if err := sh.Quiet(ctx, &out, "systemctl", "--user", "show", s.Unit, "--property=MainPID", "--value"); err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out.String()))
	return pid, err == nil
}

// LogTail implements Service.
func (s Systemd) LogTail(ctx context.Context, sh Shell) {
	_ = sh.Run(ctx, nil, "journalctl", "--user", "-u", s.Unit, "-n", "20", "--no-pager")
}

// RestartUpdater implements Service. The path unit starts a new process for
// each request, so there is nothing to restart.
func (s Systemd) RestartUpdater(context.Context, Shell) {}
