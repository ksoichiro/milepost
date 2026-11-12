// Package binaries detects the claude and codex executables the server
// drives, and keeps the latest result so Refine, agent sessions and the
// Preferences screen all see the same paths.
package binaries

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	Claude = "claude"
	Codex  = "codex"

	maxVersionLen = 200
)

// versionTimeout bounds `--version` so a hung CLI cannot stall detection. It is
// a variable only so a test can lengthen it: under heavy machine load, starting
// even a trivial script can exceed 5 seconds and kill it.
var versionTimeout = 5 * time.Second

// Info is the detection result of one CLI.
type Info struct {
	Name      string
	Available bool
	// Path is the resolved binary, empty when it was not found.
	Path string
	// Version is the first line of `--version`, empty when it was not found or
	// could not be read. VersionError then says why.
	Version      string
	VersionError string
	// Reason says why the binary was not found, empty when it was.
	Reason     string
	DetectedAt time.Time
}

// ResolveFunc finds one binary by name. It is called on every detection, so it
// must not cache a PATH that can change between calls.
type ResolveFunc func(name string) (string, error)

// VersionFunc reads the version of the binary at path.
type VersionFunc func(ctx context.Context, path string) (string, error)

// Detector holds the latest detection. Detect replaces it as a whole.
type Detector struct {
	resolve ResolveFunc
	version VersionFunc
	now     func() time.Time

	mu    sync.RWMutex
	infos []Info
	subs  []func([]Info)
}

// New returns a Detector with no result yet; call Detect.
func New(resolve ResolveFunc, version VersionFunc) *Detector {
	return &Detector{resolve: resolve, version: version, now: time.Now}
}

// OnChange registers fn to run after every Detect with the new result. Call it
// before the first Detect that fn must see.
func (d *Detector) OnChange(fn func([]Info)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.subs = append(d.subs, fn)
}

// Detect resolves claude and codex again, stores the result and tells the
// subscribers. Concurrent calls each finish with a consistent snapshot.
func (d *Detector) Detect(ctx context.Context) []Info {
	infos := make([]Info, 0, 2)
	for _, name := range []string{Claude, Codex} {
		infos = append(infos, d.detectOne(ctx, name))
	}
	d.mu.Lock()
	d.infos = infos
	subs := append([]func([]Info){}, d.subs...)
	d.mu.Unlock()
	for _, fn := range subs {
		fn(copyInfos(infos))
	}
	return copyInfos(infos)
}

func (d *Detector) detectOne(ctx context.Context, name string) Info {
	info := Info{Name: name, DetectedAt: d.now()}
	path, err := d.resolve(name)
	if err != nil {
		info.Reason = err.Error()
		return info
	}
	info.Available, info.Path = true, path
	v, err := d.version(ctx, path)
	if err != nil {
		info.VersionError = err.Error()
		return info
	}
	info.Version = v
	return info
}

// Snapshot returns the latest result, empty before the first Detect.
func (d *Detector) Snapshot() []Info {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return copyInfos(d.infos)
}

func (d *Detector) find(name string) (Info, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, i := range d.infos {
		if i.Name == name {
			return i, true
		}
	}
	return Info{}, false
}

// Path is the resolved path of name, empty when it was not found.
func (d *Detector) Path(name string) string {
	i, _ := d.find(name)
	return i.Path
}

// Reason is why name was not found, empty when it was.
func (d *Detector) Reason(name string) string {
	i, _ := d.find(name)
	return i.Reason
}

func copyInfos(in []Info) []Info {
	return append([]Info{}, in...)
}

// ExecVersion runs `path --version` and returns its first non-empty line.
func ExecVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output() //nolint:gosec // path is a resolved claude or codex binary
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line[:min(len(line), maxVersionLen)], nil
		}
	}
	return "", nil
}
