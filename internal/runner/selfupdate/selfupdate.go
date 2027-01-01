// Package selfupdate keeps the binary of a runner at the commit its server runs,
// newer or older (design: milepost-web-update, section 5). It fetches a signed
// build, lets the running jobs end, swaps the file and ends the process, which
// launchd starts again. A new binary that does not reach the server is replaced
// by the previous one.
package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner/worker"
	"github.com/ksoichiro/milepost/internal/updater"
	"github.com/ksoichiro/milepost/internal/updater/release"
)

const (
	// maxStarts is the start on trial that gives up.
	maxStarts = 3
	// maxTries and the doubling pause between them span some minutes, so that a
	// short loss of the connection needs nobody to press "Retry".
	maxTries     = 5
	tryPause     = 30 * time.Second
	buildEvery   = 5 * time.Minute
	checkTimeout = time.Minute

	// ExitUnreachable is the exit code of `milepost runner check` when only the
	// server's answer is missing, which says nothing about the binary.
	ExitUnreachable = 3
)

// ErrUnreachable is returned by Config.Check when the server did not answer.
var ErrUnreachable = errors.New("the server does not answer")

// Source is where builds come from. updater.Source is the real one.
type Source interface {
	Manifest(ctx context.Context, commit string) (release.Manifest, error)
	Download(ctx context.Context, m release.Manifest, platform, path string) error
}

// Config describes this runner.
type Config struct {
	// Dir holds the state file.
	Dir string
	// Binary is the file that runs, without symbolic links.
	Binary string
	// Commit is the full commit of this build, empty for a local build.
	Commit string
	// Enabled is auto_update in config.toml.
	Enabled  bool
	Source   Source
	Platform string
	// Check runs the new binary's own check. Nil means RunCheck.
	Check func(ctx context.Context, binary string) error
	// BuildEvery and TryPause are for tests. Zero means the defaults.
	BuildEvery, TryPause time.Duration
}

// Updater implements worker.Updater.
type Updater struct {
	c Config

	mu sync.Mutex
	st state
	// counted means that this start is in st.Trial.Starts.
	counted bool
	report  model.RunnerUpdate
	// answered is set by the first accepted heartbeat. server and retry are from
	// the last one, answers counts them, and changed is closed when they change.
	answered bool
	answers  int
	server   string
	retry    int
	changed  chan struct{}
}

// New returns the updater of this runner. Call Start before the worker runs.
func New(c Config) *Updater {
	if c.Check == nil {
		c.Check = RunCheck
	}
	if c.BuildEvery == 0 {
		c.BuildEvery = buildEvery
	}
	if c.TryPause == 0 {
		c.TryPause = tryPause
	}
	return &Updater{c: c, changed: make(chan struct{})}
}

func (u *Updater) prev() string { return u.c.Binary + ".prev" }
func (u *Updater) next() string { return u.c.Binary + ".new" }

// Start finds out how the last update went. It returns true when the previous
// binary is back in place and this process has to end for it.
func (u *Updater) Start() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.st = loadState(u.c.Dir)
	if f := u.st.Failed; f != nil && f.Restoring {
		if f.Commit == u.c.Commit && u.restore() {
			return true
		}
		f.Restoring = false
		u.save()
	}
	if f := u.st.Failed; f != nil && f.Commit == u.c.Commit {
		// It runs after all, installed by hand.
		u.st.Failed = nil
		u.save()
	}
	if t := u.st.Trial; t != nil {
		if t.Commit != u.c.Commit {
			// The process ended between writing the trial and the swap, or the owner
			// installed another binary.
			u.st.Trial = nil
			u.save()
			return false
		}
		t.Starts++
		u.counted = true
		u.save()
		if t.Starts >= maxStarts {
			return u.rollback("did not start")
		}
		slog.Info("runner update: this version is on trial", "commit", t.Commit, "start", t.Starts)
	}
	return false
}

// save logs a failure. What the caller does goes on without the file.
func (u *Updater) save() {
	if err := u.st.save(u.c.Dir); err != nil {
		slog.Error("runner update: cannot write the state file", "err", err)
	}
}

// rollback puts the previous binary back and remembers why. It returns false
// when that is not possible, and the new binary goes on.
func (u *Updater) rollback(why string) bool {
	t := u.st.Trial
	u.st.Trial, u.counted = nil, false
	u.st.Failed = &failure{Commit: t.Commit, Message: why, Retry: t.Retry, Restoring: true}
	u.save()
	if u.restore() {
		return true
	}
	u.st.Failed = nil
	u.save()
	return false
}

func (u *Updater) restore() bool {
	if err := os.Rename(u.prev(), u.c.Binary); err != nil {
		slog.Error("runner update: cannot put the previous version back", "err", err)
		return false
	}
	slog.Warn("runner update: the previous version is back", "failed", u.st.Failed.Commit, "reason", u.st.Failed.Message)
	return true
}

// Report implements worker.Updater.
func (u *Updater) Report() model.RunnerUpdate {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.report
}

// Unreachable implements worker.Updater. A start that found no server says
// nothing about the binary, so it is not counted.
func (u *Updater) Unreachable() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.st.Trial == nil || !u.counted {
		return
	}
	u.counted = false
	u.st.Trial.Starts--
	u.save()
}

// Refused implements worker.Updater. The process ends after it either way.
func (u *Updater) Refused(err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.st.Trial != nil {
		u.rollback(fmt.Sprintf("the server refused it (%v)", err))
	}
}

// Answered implements worker.Updater.
func (u *Updater) Answered(r model.RunnerHeartbeatReply) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.st.Trial != nil {
		slog.Info("runner update: the server accepted this version", "commit", u.st.Trial.Commit)
		u.st.Trial, u.counted = nil, false
		u.save()
	}
	u.answers++
	if u.answered && u.server == r.ServerCommit && u.retry == r.Retry {
		return
	}
	u.answered, u.server, u.retry = true, r.ServerCommit, r.Retry
	close(u.changed)
	u.changed = make(chan struct{})
}

// plan returns the commit to move to, or the report of a runner that stays. An
// empty state means that the server has not answered yet.
func (u *Updater) plan() (target string, stay model.RunnerUpdate, changed <-chan struct{}) {
	u.mu.Lock()
	defer u.mu.Unlock()
	changed = u.changed
	stay = model.RunnerUpdate{Commit: u.c.Commit}
	if !u.answered {
		return "", stay, changed
	}
	if f := u.st.Failed; f != nil && u.server != "" && (f.Commit != u.server || f.Retry != u.retry) {
		u.st.Failed = nil
		u.save()
	}
	stay.State = model.RunnerUpdateOff
	switch {
	case u.c.Commit == "":
		stay.Message = "local build"
	case u.server == "":
		stay.Message = "the server does not say which commit it runs"
	case u.server == u.c.Commit:
		stay.State = model.RunnerUpdateCurrent
	case !u.c.Enabled:
		stay.Message = "auto_update is false in config.toml"
	case u.st.Failed != nil:
		stay.State, stay.Message = model.RunnerUpdateFailed, u.st.Failed.Message
	default:
		if err := writable(filepath.Dir(u.c.Binary)); err != nil {
			stay.Message = "cannot write " + u.c.Binary
			break
		}
		return u.server, stay, changed
	}
	return "", stay, changed
}

// writable tries what the swap needs, which permission bits alone do not tell.
func writable(dir string) error {
	f, err := os.CreateTemp(dir, ".milepost-write-*")
	if err != nil {
		return err
	}
	_ = f.Close()
	return os.Remove(f.Name())
}

// set changes the report and tells the server when it is another one.
func (u *Updater) set(ctx context.Context, h worker.Host, r model.RunnerUpdate) {
	if u.change(r) {
		h.Tell(ctx)
	}
}

func (u *Updater) change(r model.RunnerUpdate) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.report == r {
		return false
	}
	u.report = r
	slog.Info("runner update", "state", r.State, "message", r.Message)
	return true
}

func (u *Updater) step(state string) model.RunnerUpdate {
	return model.RunnerUpdate{State: state, Commit: u.c.Commit}
}

// Run implements worker.Updater.
func (u *Updater) Run(ctx context.Context, h worker.Host) bool {
	u.clean()
	for ctx.Err() == nil {
		target, stay, changed := u.plan()
		if target != "" {
			if u.follow(ctx, h, target) {
				return true
			}
			continue
		}
		if stay.State != "" {
			u.set(ctx, h, stay)
		}
		select {
		case <-ctx.Done():
		case <-changed:
		case <-time.After(u.c.BuildEvery):
			// The binary may have become writable.
		}
	}
	return false
}

// clean removes what a process that was killed left behind.
func (u *Updater) clean() {
	for _, p := range []string{u.next(), u.next() + ".gz"} {
		_ = os.Remove(p)
	}
}

// follow moves to a commit. It returns false when it failed or when the server
// moved to yet another commit meanwhile.
func (u *Updater) follow(ctx context.Context, h worker.Host, target string) bool {
	actx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for {
			u.mu.Lock()
			same, changed := u.server == target, u.changed
			u.mu.Unlock()
			if !same {
				cancel()
				return
			}
			select {
			case <-actx.Done():
				return
			case <-changed:
			}
		}
	}()
	err := u.attempt(actx, h, target)
	u.clean()
	if err == nil {
		return true
	}
	if actx.Err() == nil {
		u.mu.Lock()
		u.st.Failed = &failure{Commit: target, Message: reason(err), Retry: u.retry}
		u.save()
		u.mu.Unlock()
		slog.Error("runner update failed", "commit", target, "err", err)
	}
	// Told first: until the server knows, it gives no jobs anyway.
	if _, stay, _ := u.plan(); stay.State != "" && ctx.Err() == nil {
		u.set(ctx, h, stay)
	}
	h.Resume()
	return false
}

// reason is what the owner reads about a failure.
func reason(err error) string {
	if errors.Is(err, syscall.ENOSPC) {
		return "no space left on the disk"
	}
	return err.Error()
}

func (u *Updater) attempt(ctx context.Context, h worker.Host, target string) error {
	if err := u.fetch(ctx, h, target); err != nil {
		return err
	}
	if err := u.check(ctx); err != nil {
		return err
	}
	u.change(u.step(model.RunnerUpdateDraining))
	if err := h.Drain(ctx); err != nil {
		return err
	}
	u.set(ctx, h, u.step(model.RunnerUpdateRestarting))
	if err := ctx.Err(); err != nil {
		return err
	}
	return u.swap(target)
}

// check lets the new binary check itself. It waits for a server that is down,
// but not for one that answers only this version.
func (u *Updater) check(ctx context.Context) error {
	for alone := 0; ; {
		before := u.heard()
		err := u.c.Check(ctx, u.next())
		if err == nil || ctx.Err() != nil {
			return ctx.Err()
		}
		if !errors.Is(err, ErrUnreachable) || alone >= maxTries {
			return fmt.Errorf("check failed: %w", err)
		}
		if err := sleep(ctx, u.c.TryPause); err != nil {
			return err
		}
		if u.heard() != before {
			alone++
		}
	}
}

func (u *Updater) heard() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.answers
}

// fetch puts the checked build of a commit next to the binary.
func (u *Updater) fetch(ctx context.Context, h worker.Host, target string) error {
	pause := u.c.TryPause
	// A missing build is looked for without a limit and keeps its own state.
	u.set(ctx, h, u.step(model.RunnerUpdateDownloading))
	for try := 1; ; {
		m, err := u.c.Source.Manifest(ctx, target)
		if err == nil {
			u.set(ctx, h, u.step(model.RunnerUpdateDownloading))
			err = u.c.Source.Download(ctx, m, u.c.Platform, u.next())
		}
		wait := pause
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, updater.ErrNoBuild):
			u.set(ctx, h, u.step(model.RunnerUpdateWaiting))
			wait = u.c.BuildEvery
		case final(err) || try >= maxTries:
			return err
		default:
			slog.Warn("runner update: trying the download again", "err", err)
			try++
			pause *= 2
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// final reports whether the same download would fail the same way. A file that
// came in full but is not the signed one is not fetched over and over, while a
// cut one shows as a size or read error and is tried again.
func final(err error) bool {
	for _, e := range []error{release.ErrSignature, release.ErrCommit, release.ErrChecksum, syscall.ENOSPC} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// swap puts the new file in place of the binary, which always exists under its
// name. The running process keeps the old file open.
func (u *Updater) swap(target string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	link := u.prev() + ".tmp"
	_ = os.Remove(link)
	if err := os.Link(u.c.Binary, link); err != nil {
		return fmt.Errorf("keep the previous version: %w", err)
	}
	if err := os.Rename(link, u.prev()); err != nil {
		return fmt.Errorf("keep the previous version: %w", err)
	}
	u.st = state{Trial: &trial{Commit: target, Retry: u.retry}}
	err := u.st.save(u.c.Dir)
	if err == nil {
		err = os.Rename(u.next(), u.c.Binary)
	}
	if err != nil {
		u.st.Trial = nil
		u.save()
		return fmt.Errorf("replace the binary: %w", err)
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// RunCheck runs `milepost runner check` of a binary.
func RunCheck(ctx context.Context, binary string) error {
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, binary, "runner", "check") //nolint:gosec // the verified download
	// A child that keeps the pipe open must not hold the update.
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if cctx.Err() != nil && ctx.Err() == nil {
		return fmt.Errorf("no result after %s", checkTimeout)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == ExitUnreachable {
		return ErrUnreachable
	}
	if line := lastLine(string(out)); line != "" {
		return errors.New(line)
	}
	return err
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return strings.TrimSpace(s[strings.LastIndexByte(s, '\n')+1:])
}
