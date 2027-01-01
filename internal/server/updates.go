package server

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/updater"
	"github.com/ksoichiro/milepost/internal/updater/release"
)

// The service managers a server can run under.
const (
	ManagerLaunchd = "launchd"
	ManagerSystemd = "systemd"
)

// UpdaterOptions describes the running build and where newer ones come from.
type UpdaterOptions struct {
	// Dir is where the server and the updater exchange requests and status.
	Dir    string
	Source updater.Source
	// Commit, Clean and Sequence describe the running binary. Sequence is 0 when
	// the build does not know it.
	Commit         string
	Clean          bool
	Sequence       int
	ServiceManager string
	// ServiceFilesChanged reports whether the installed service files are not
	// those of this build. Optional.
	ServiceFilesChanged func() (bool, error)
}

const (
	// The page asks every few seconds or so, GitHub does not need to hear that.
	latestKept = 10 * time.Minute
	// A failure is kept too, or each request of the page would wait for it.
	latestRetry = time.Minute
	// The page must not hang when GitHub does not answer.
	latestTimeout = 5 * time.Second
)

// updates remembers the newest published build.
type updates struct {
	UpdaterOptions
	now func() time.Time

	mu sync.Mutex
	// latest is the last one that could be read, err the last attempt's result.
	latest  *release.Manifest
	err     error
	checked time.Time
	// subject is that of the running commit, and known that it was asked for.
	subject string
	known   bool
}

func newUpdates(o *UpdaterOptions) *updates {
	if o == nil {
		return nil
	}
	return &updates{UpdaterOptions: *o, now: time.Now}
}

// busy reports whether an update runs or waits.
func (u *updates) busy() bool {
	_, waiting := updater.ReadRequest(u.Dir)
	return waiting || !updater.ReadStatus(u.Dir).State.Final()
}

// published returns the newest build, nil when none could be read yet, and the
// error of the last attempt.
func (u *updates) published() (*release.Manifest, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	kept := latestKept
	if u.err != nil {
		kept = latestRetry
	}
	// While an update runs, the page asks every two seconds and needs its state
	// at once.
	if (!u.checked.IsZero() && u.now().Sub(u.checked) < kept) || u.busy() {
		return u.latest, u.err
	}
	// Not the context of the request: a page that goes away would leave a
	// failure for the next one.
	ctx, cancel := context.WithTimeout(context.Background(), latestTimeout)
	defer cancel()
	u.refreshLocked(ctx)
	return u.latest, u.err
}

// refresh asks for the newest build now.
func (u *updates) refresh(ctx context.Context) (*release.Manifest, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.refreshLocked(ctx)
	return u.latest, u.err
}

func (u *updates) refreshLocked(ctx context.Context) {
	m, err := u.Source.Latest(ctx)
	u.checked, u.err = u.now(), err
	if err != nil {
		slog.Warn("read the latest build", "err", err)
		return
	}
	u.latest = &m
	if u.known || !u.Clean {
		return
	}
	if m.Commit == u.Commit {
		u.subject, u.known = m.Subject, true
		return
	}
	// The running commit may have no build: a commit of documents, or one that
	// make deploy took before CI was done. Any other failure is asked again.
	run, err := u.Source.Manifest(ctx, u.Commit)
	u.subject = run.Subject
	u.known = err == nil || errors.Is(err, updater.ErrNoBuild)
}

// runningSubject is the title of the running commit, empty when it is not known.
func (u *updates) runningSubject() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.subject
}

// serviceFilesCommand is the command that installs the service files of this
// build, empty when they are installed.
func (u *updates) serviceFilesCommand() string {
	if u.ServiceFilesChanged == nil {
		return ""
	}
	changed, err := u.ServiceFilesChanged()
	if err != nil {
		slog.Warn("compare the service files", "err", err)
	}
	switch {
	case !changed:
		return ""
	case u.ServiceManager == ManagerLaunchd:
		return "make install-plists"
	}
	return "make install-vps-units"
}
