package selfupdate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner/worker"
	"github.com/ksoichiro/milepost/internal/updater"
	"github.com/ksoichiro/milepost/internal/updater/release"
)

const (
	platform = "test-arch"
	tick     = 5 * time.Millisecond
	limit    = 20 * time.Second
)

var oldCommit, newCommit, thirdCommit = strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)

// machine is a runner's computer: what is on its disk, the published builds and
// the worker that runs there.
type machine struct {
	t      *testing.T
	dir    string
	binary string
	srv    *httptest.Server
	signer ed25519.PrivateKey
	pub    ed25519.PublicKey

	mu    sync.Mutex
	files map[string][]byte
	gets  map[string]int

	// The worker's side.
	told    []model.RunnerUpdate
	drains  int
	resumes int
	drain   func(ctx context.Context) error
	now     *Updater
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	pub, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	m := &machine{t: t, dir: t.TempDir(), signer: signer, pub: pub, files: map[string][]byte{}, gets: map[string]int{}}
	m.binary = filepath.Join(t.TempDir(), "milepost")
	m.write(m.binary, oldCommit)
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		m.mu.Lock()
		content, ok := m.files[name]
		m.gets[name]++
		m.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(content)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *machine) write(path, content string) {
	m.t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil { //nolint:gosec // stands for a binary
		m.t.Fatal(err)
	}
}

// read returns a file of the machine and an empty string when it is missing.
func (m *machine) read(path string) string {
	b, err := os.ReadFile(path) //nolint:gosec // a test file
	if err != nil {
		return ""
	}
	return string(b)
}

// publish adds the build of a commit. Its binary contains the commit.
func (m *machine) publish(commit string) release.Manifest {
	m.t.Helper()
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write([]byte(commit))
	if err := w.Close(); err != nil {
		m.t.Fatal(err)
	}
	sum := sha256.Sum256(gz.Bytes())
	name := release.BinaryName(commit, platform)
	man := release.Manifest{
		Format: release.Format, Commit: commit, Sequence: 1, Version: "v", Protocol: model.RunnerProtocol,
		Files: map[string]release.File{platform: {Name: name, SHA256: hex.EncodeToString(sum[:]), Size: int64(gz.Len())}},
	}
	m.put(name, gz.Bytes())
	m.sign(commit, man, m.signer)
	return man
}

func (m *machine) sign(name string, man release.Manifest, signer ed25519.PrivateKey) {
	m.t.Helper()
	j, err := json.Marshal(man)
	if err != nil {
		m.t.Fatal(err)
	}
	m.put(release.ManifestName(name), j)
	m.put(release.SignatureName(name), release.Sign(j, signer))
}

func (m *machine) put(name string, content []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[name] = content
}

func (m *machine) got(name string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gets[name]
}

// start is a start of the process from the binary that is there now.
func (m *machine) start(change ...func(*Config)) (u *Updater, ended bool) {
	m.t.Helper()
	c := Config{
		Dir: m.dir, Binary: m.binary, Commit: m.read(m.binary), Enabled: true, Platform: platform,
		Source:     updater.Source{URL: m.srv.URL, Keys: []ed25519.PublicKey{m.pub}},
		Check:      func(context.Context, string) error { return nil },
		BuildEvery: tick, TryPause: tick / 5,
	}
	for _, f := range change {
		f(&c)
	}
	u = New(c)
	m.mu.Lock()
	m.now, m.told = u, nil
	m.mu.Unlock()
	return u, u.Start()
}

// Tell, Drain and Resume implement worker.Host.
func (m *machine) Tell(context.Context) {
	r := m.now.Report()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.told = append(m.told, r)
}

func (m *machine) Drain(ctx context.Context) error {
	m.Tell(ctx)
	m.mu.Lock()
	m.drains++
	drain := m.drain
	m.mu.Unlock()
	if drain != nil {
		return drain(ctx)
	}
	return ctx.Err()
}

func (m *machine) Resume() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resumes++
}

func (m *machine) count(n *int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return *n
}

func (m *machine) states() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var s []string
	for _, r := range m.told {
		s = append(s, r.State)
	}
	return strings.Join(s, " ")
}

// run runs the updater until it asks for a restart or stop is called.
func (m *machine) run(u *Updater) (restarted <-chan bool, stop func()) {
	ctx, cancel := context.WithCancel(m.t.Context())
	out := make(chan bool, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		out <- u.Run(ctx, m)
	}()
	// Run still writes next to the binary for a moment after cancel, which would
	// fail the removal of the temporary directory. The test may have taken the
	// value of out, so the end has its own channel.
	m.t.Cleanup(func() {
		cancel()
		<-ended
	})
	return out, cancel
}

func (m *machine) until(what string, ok func() bool) {
	m.t.Helper()
	for end := time.Now().Add(limit); !ok(); time.Sleep(tick) {
		if time.Now().After(end) {
			m.t.Fatalf("no %s, states: %s, report: %+v", what, m.states(), m.now.Report())
		}
	}
}

func (m *machine) untilState(state string) model.RunnerUpdate {
	m.t.Helper()
	m.until(state, func() bool { return m.now.Report().State == state })
	return m.now.Report()
}

func restarts(t *testing.T, c <-chan bool) {
	t.Helper()
	select {
	case ok := <-c:
		if !ok {
			t.Fatal("ended without a restart")
		}
	case <-time.After(limit):
		t.Fatal("no restart")
	}
}

func reply(commit string, retry int) model.RunnerHeartbeatReply {
	return model.RunnerHeartbeatReply{ServerCommit: commit, AcceptsUpdate: true, Retry: retry}
}

// update runs the machine up to the swap.
func (m *machine) update(to string, retry int) {
	m.t.Helper()
	u, ended := m.start()
	if ended {
		m.t.Fatal("the start ended the process")
	}
	u.Answered(reply(to, retry))
	restarted, _ := m.run(u)
	restarts(m.t, restarted)
	if got := m.read(m.binary); got != to {
		m.t.Fatalf("the binary is %q", got)
	}
}

func TestFollowsTheServer(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.publish(newCommit)
	m.publish(oldCommit)
	m.update(newCommit, 0)
	if got, want := m.states(), "downloading draining restarting"; got != want {
		t.Errorf("states = %s, want %s", got, want)
	}
	if got := m.read(m.binary + ".prev"); got != oldCommit {
		t.Errorf("previous binary = %q", got)
	}
	u, ended := m.start()
	if ended {
		t.Fatal("the trial ended at the first start")
	}
	u.Answered(reply(newCommit, 0))
	_, stop := m.run(u)
	if r := m.untilState(model.RunnerUpdateCurrent); r.Commit != newCommit {
		t.Errorf("report = %+v", r)
	}
	stop()
	// The trial is over: no number of starts brings the old one back.
	for range maxStarts + 1 {
		if _, ended := m.start(); ended {
			t.Fatal("rolled back after an accepted heartbeat")
		}
	}

	// A rollback of the server: this runner is newer and goes back with it.
	m.update(oldCommit, 0)
	files, err := os.ReadDir(filepath.Dir(m.binary))
	if err != nil || len(files) != 2 {
		t.Errorf("files next to the binary = %v, %v", files, err)
	}
}

func TestWaitsForTheBuild(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	u, _ := m.start()
	u.Answered(reply(newCommit, 0))
	restarted, _ := m.run(u)
	m.untilState(model.RunnerUpdateWaiting)
	// More often than another error would be tried.
	m.until("repeated look", func() bool { return m.got(release.ManifestName(newCommit)) > maxTries+2 })
	if m.count(&m.drains) != 0 {
		t.Error("took no jobs while there was nothing to install")
	}
	m.publish(newCommit)
	restarts(t, restarted)
	if got, want := m.states(), "downloading waiting_for_build downloading draining restarting"; got != want {
		t.Errorf("states = %s, want %s", got, want)
	}
}

// full is a disk without space for the download.
type full struct{ Source }

func (full) Download(context.Context, release.Manifest, string, string) error {
	return fmt.Errorf("download: %w", &os.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC})
}

// A download that is not the signed build of the commit changes nothing, takes
// no job away and is not tried again until the owner asks.
func TestKeepsTheOldVersionWhenTheDownloadIsWrong(t *testing.T) {
	t.Parallel()
	_, other, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	binary := release.BinaryName(newCommit, platform)
	for name, tt := range map[string]struct {
		spoil  func(m *machine, man release.Manifest)
		change func(*Config)
		why    string
	}{
		"wrong signature": {spoil: func(m *machine, man release.Manifest) { m.sign(newCommit, man, other) }, why: release.ErrSignature.Error()},
		"signed manifest of another commit": {spoil: func(m *machine, _ release.Manifest) {
			m.sign(newCommit, m.publish(thirdCommit), m.signer)
		}, why: release.ErrCommit.Error()},
		"wrong checksum": {spoil: func(m *machine, _ release.Manifest) {
			b := bytes.Clone(m.files[binary])
			b[len(b)-1] ^= 1
			m.put(binary, b)
		}, why: release.ErrChecksum.Error()},
		"cut download":  {spoil: func(m *machine, _ release.Manifest) { m.put(binary, m.files[binary][:10]) }, why: release.ErrSize.Error()},
		"no disk space": {change: func(c *Config) { c.Source = full{c.Source} }, why: "no space left on the disk"},
		"check fails": {change: func(c *Config) {
			c.Check = func(context.Context, string) error { return errors.New("bad config") }
		}, why: "check failed: bad config"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t)
			man := m.publish(newCommit)
			if tt.spoil != nil {
				tt.spoil(m, man)
			}
			var change []func(*Config)
			if tt.change != nil {
				change = append(change, tt.change)
			}
			u, _ := m.start(change...)
			u.Answered(reply(newCommit, 0))
			restarted, stop := m.run(u)
			if r := m.untilState(model.RunnerUpdateFailed); !strings.Contains(r.Message, tt.why) || r.Commit != oldCommit {
				t.Fatalf("report = %+v, want %q", r, tt.why)
			}
			if m.read(m.binary) != oldCommit || m.count(&m.drains) != 0 {
				t.Errorf("binary = %q, drains = %d", m.read(m.binary), m.count(&m.drains))
			}
			if files, _ := os.ReadDir(filepath.Dir(m.binary)); len(files) != 1 {
				t.Errorf("left behind: %v", files)
			}
			before := m.got(release.ManifestName(newCommit))
			u.Answered(reply(newCommit, 0))
			time.Sleep(10 * tick)
			if got := m.got(release.ManifestName(newCommit)); got != before {
				t.Errorf("tried again by itself")
			}
			stop()
			<-restarted

			// The failure outlives the process, and "Retry" ends it.
			m.publish(newCommit)
			u, _ = m.start()
			u.Answered(reply(newCommit, 0))
			restarted, _ = m.run(u)
			m.untilState(model.RunnerUpdateFailed)
			u.Answered(reply(newCommit, 1))
			restarts(t, restarted)
		})
	}
}

func TestTriesAnotherCommitAfterAFailure(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.publish(newCommit)
	m.put(release.SignatureName(newCommit), []byte("x"))
	m.publish(thirdCommit)
	u, _ := m.start()
	u.Answered(reply(newCommit, 0))
	restarted, _ := m.run(u)
	m.untilState(model.RunnerUpdateFailed)
	u.Answered(reply(thirdCommit, 0))
	restarts(t, restarted)
	if got := m.read(m.binary); got != thirdCommit {
		t.Errorf("binary = %q", got)
	}
}

func TestCrashOnTrialBringsTheOldVersionBack(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.publish(newCommit)
	// The owner has pressed "Retry" before, so the counter is not zero.
	m.update(newCommit, 2)
	for i := 1; i < maxStarts; i++ {
		if _, ended := m.start(); ended {
			t.Fatalf("gave up at start %d", i)
		}
	}
	if _, ended := m.start(); !ended || m.read(m.binary) != oldCommit {
		t.Fatalf("ended = %v, binary = %q", ended, m.read(m.binary))
	}
	u, ended := m.start()
	if ended {
		t.Fatal("the old version ended too")
	}
	u.Answered(reply(newCommit, 2))
	restarted, _ := m.run(u)
	if r := m.untilState(model.RunnerUpdateFailed); r.Message != "did not start" || r.Commit != oldCommit {
		t.Errorf("report = %+v", r)
	}
	u.Answered(reply(newCommit, 3))
	restarts(t, restarted)
}

func TestRefusedHeartbeatOnTrialBringsTheOldVersionBack(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.publish(newCommit)
	m.update(newCommit, 0)
	u, _ := m.start()
	u.Refused(worker.ErrRefused)
	if got := m.read(m.binary); got != oldCommit {
		t.Fatalf("binary = %q", got)
	}
	u, _ = m.start()
	// Without a trial there is nothing to go back to.
	u.Refused(worker.ErrRefused)
	u.Answered(reply(newCommit, 0))
	m.run(u)
	if r := m.untilState(model.RunnerUpdateFailed); !strings.Contains(r.Message, "the server refused it") {
		t.Errorf("report = %+v", r)
	}
}

func TestServerDownDuringTheTrialIsNoFailure(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.publish(newCommit)
	m.update(newCommit, 0)
	for range 3 * maxStarts {
		u, ended := m.start()
		if ended {
			t.Fatal("rolled back while the server was down")
		}
		u.Unreachable()
		u.Unreachable() // one start is taken back once
	}
	u, _ := m.start()
	u.Answered(reply(newCommit, 0))
	m.run(u)
	m.untilState(model.RunnerUpdateCurrent)
}

func TestServerDownDuringTheCheckIsNoFailure(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.publish(newCommit)
	checks := 0
	u, _ := m.start(func(c *Config) {
		c.Check = func(_ context.Context, path string) error {
			if got := m.read(path); got != newCommit {
				t.Errorf("checked %q", got)
			}
			if checks++; checks < 2*maxTries {
				return ErrUnreachable
			}
			return nil
		}
	})
	u.Answered(reply(newCommit, 0))
	restarted, _ := m.run(u)
	restarts(t, restarted)
}

func TestCheckThatAloneFindsNoServerIsAFailure(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.publish(newCommit)
	var u *Updater
	u, _ = m.start(func(c *Config) {
		c.Check = func(context.Context, string) error {
			u.Answered(reply(newCommit, 0)) // the running version has no trouble
			return ErrUnreachable
		}
	})
	u.Answered(reply(newCommit, 0))
	m.run(u)
	if r := m.untilState(model.RunnerUpdateFailed); r.Message != "check failed: the server does not answer" {
		t.Errorf("report = %+v", r)
	}
}

// The Mac can restart between any two steps of the swap and of the rollback.
func TestRestartOfTheMacInTheMiddle(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		binary, prev string
		st           state
		ended        bool
		after        string
		want         string
	}{
		// Nothing is published here, so a runner that tries again waits.
		"download half done":         {binary: oldCommit, after: oldCommit, want: model.RunnerUpdateWaiting},
		"trial written, not swapped": {binary: oldCommit, prev: oldCommit, st: state{Trial: &trial{Commit: newCommit}}, after: oldCommit, want: model.RunnerUpdateWaiting},
		"swapped":                    {binary: newCommit, prev: oldCommit, st: state{Trial: &trial{Commit: newCommit}}, after: newCommit, want: model.RunnerUpdateCurrent},
		"rollback written, not done": {binary: newCommit, prev: oldCommit, st: state{Failed: &failure{Commit: newCommit, Restoring: true}}, ended: true, after: oldCommit, want: model.RunnerUpdateFailed},
		"rollback done":              {binary: oldCommit, st: state{Failed: &failure{Commit: newCommit, Restoring: true}}, after: oldCommit, want: model.RunnerUpdateFailed},
		"installed by hand":          {binary: newCommit, st: state{Failed: &failure{Commit: newCommit}}, after: newCommit, want: model.RunnerUpdateCurrent},
		"previous version is gone":   {binary: newCommit, st: state{Trial: &trial{Commit: newCommit, Starts: maxStarts - 1}}, after: newCommit, want: model.RunnerUpdateCurrent},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t)
			m.write(m.binary, tt.binary)
			if tt.prev != "" {
				m.write(m.binary+".prev", tt.prev)
			}
			m.write(m.binary+".new", "half")
			m.write(m.binary+".new.gz", "half")
			if err := tt.st.save(m.dir); err != nil {
				t.Fatal(err)
			}
			if _, ended := m.start(); ended != tt.ended {
				t.Fatalf("ended = %v", ended)
			}
			if got := m.read(m.binary); got != tt.after {
				t.Fatalf("binary = %q", got)
			}
			u, ended := m.start()
			if ended {
				t.Fatal("ended again")
			}
			u.Answered(reply(newCommit, 0))
			m.run(u)
			m.untilState(tt.want)
			if m.read(m.binary+".new")+m.read(m.binary+".new.gz") != "" {
				t.Error("the half download is still there")
			}
		})
	}
}

func TestBrokenStateFileDoesNotStopTheRunner(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.write(statePath(m.dir), "{")
	if _, ended := m.start(); ended {
		t.Error("ended")
	}
}

func TestFollowsACommitThatChangesWhileDraining(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.publish(newCommit)
	m.publish(thirdCommit)
	m.drain = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	u, _ := m.start()
	u.Answered(reply(newCommit, 0))
	restarted, _ := m.run(u)
	m.until("drain", func() bool { return m.count(&m.drains) == 1 })
	m.mu.Lock()
	m.drain = nil
	m.mu.Unlock()
	u.Answered(reply(thirdCommit, 0))
	restarts(t, restarted)
	if got := m.read(m.binary); got != thirdCommit || m.count(&m.resumes) == 0 {
		t.Errorf("binary = %q, resumes = %d", got, m.count(&m.resumes))
	}
}

func TestServerComesBackWhileDraining(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.publish(newCommit)
	m.drain = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	u, _ := m.start()
	u.Answered(reply(newCommit, 0))
	m.run(u)
	m.untilState(model.RunnerUpdateDraining)
	u.Answered(reply(oldCommit, 0))
	m.untilState(model.RunnerUpdateCurrent)
	m.until("jobs again", func() bool { return m.count(&m.resumes) > 0 })
}

func TestStopWhileDrainingChangesNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.publish(newCommit)
	m.drain = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	u, _ := m.start()
	u.Answered(reply(newCommit, 0))
	restarted, stop := m.run(u)
	m.untilState(model.RunnerUpdateDraining)
	stop()
	if <-restarted || m.read(m.binary) != oldCommit {
		t.Errorf("binary = %q", m.read(m.binary))
	}
	if s := loadState(m.dir); s.Failed != nil || s.Trial != nil {
		t.Errorf("state = %+v", s)
	}
}

func TestSaysWhyItDoesNotFollow(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		server string
		change func(*Config)
		want   string
	}{
		"local build":         {newCommit, func(c *Config) { c.Commit = "" }, "local build"},
		"turned off":          {newCommit, func(c *Config) { c.Enabled = false }, "auto_update is false in config.toml"},
		"not writable":        {newCommit, func(c *Config) { c.Binary = filepath.Join(c.Dir, "no", "milepost") }, "cannot write "},
		"server has no build": {"", func(*Config) {}, "the server does not say which commit it runs"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t)
			m.publish(newCommit)
			u, _ := m.start(tt.change)
			m.run(u)
			time.Sleep(5 * tick)
			if got := u.Report().State; got != "" {
				t.Errorf("state before the first answer = %q", got)
			}
			u.Answered(reply(tt.server, 0))
			if r := m.untilState(model.RunnerUpdateOff); !strings.HasPrefix(r.Message, tt.want) {
				t.Errorf("message = %q", r.Message)
			}
			if m.got(release.ManifestName(newCommit)) != 0 {
				t.Error("looked for a build")
			}
		})
	}
}

func TestRunCheck(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ script, want string }{
		"good":        {`test "$1 $2" = "runner check"`, ""},
		"unreachable": {"echo no answer >&2; exit 3", ErrUnreachable.Error()},
		"bad":         {"echo first; echo 'Error: bad config' >&2; exit 1", "Error: bad config"},
		"silent":      {"exit 2", "exit status 2"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "milepost")
			if err := os.WriteFile(path, []byte("#!/bin/sh\n"+tt.script+"\n"), 0o755); err != nil { //nolint:gosec // has to run
				t.Fatal(err)
			}
			got := ""
			if err := RunCheck(t.Context(), path); err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Errorf("RunCheck() = %q, want %q", got, tt.want)
			}
		})
	}
	if err := RunCheck(t.Context(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a missing binary passed")
	}
}
