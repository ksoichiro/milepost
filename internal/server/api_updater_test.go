package server_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/updater"
	"github.com/ksoichiro/milepost/internal/updater/release"
)

var (
	runningSHA = strings.Repeat("a", 40)
	latestSHA  = strings.Repeat("b", 40)
	olderSHA   = strings.Repeat("c", 40)
)

// fakeBuilds is the folder of the published builds.
type fakeBuilds struct {
	t    *testing.T
	priv ed25519.PrivateKey

	mu    sync.Mutex
	files map[string][]byte
	// gets counts the reads of each file. down makes each one fail.
	gets map[string]int
	down bool

	opts server.UpdaterOptions
}

// newFakeBuilds has a running build, an older one and a newer one, the latest.
func newFakeBuilds(t *testing.T) *fakeBuilds {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := &fakeBuilds{t: t, priv: priv, files: map[string][]byte{}, gets: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		name := path.Base(r.URL.Path)
		b.gets[name]++
		body, ok := b.files[name]
		switch {
		case b.down:
			w.WriteHeader(http.StatusServiceUnavailable)
		case !ok:
			w.WriteHeader(http.StatusNotFound)
		default:
			_, _ = w.Write(body)
		}
	}))
	t.Cleanup(srv.Close)
	b.opts = server.UpdaterOptions{Dir: t.TempDir(), Commit: runningSHA, Clean: true, Sequence: 10, ServiceManager: server.ManagerSystemd,
		Source: updater.Source{URL: srv.URL, Keys: []ed25519.PublicKey{pub}, Client: srv.Client()}}
	b.publish(olderSHA, "older", 9, model.RunnerProtocol)
	b.publish(runningSHA, "running", 10, model.RunnerProtocol)
	b.publish(latestSHA, "latest", 13, model.RunnerProtocol)
	return b
}

// publish adds a build and makes it the latest.
func (b *fakeBuilds) publish(commit, subject string, sequence, protocol int) {
	b.t.Helper()
	m, err := json.Marshal(release.Manifest{Format: release.Format, Commit: commit, Sequence: sequence,
		Version: "v-" + subject, Subject: subject, Protocol: protocol})
	if err != nil {
		b.t.Fatal(err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, name := range []string{commit, release.Latest} {
		b.files[release.ManifestName(name)] = m
		b.files[release.SignatureName(name)] = release.Sign(m, b.priv)
	}
}

func (b *fakeBuilds) setDown(down bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.down = down
}

func (b *fakeBuilds) latestReads() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.gets[release.ManifestName(release.Latest)]
}

func (b *fakeBuilds) option(o *server.Options) { o.Updater = &b.opts }

func getUpdater(t *testing.T, url string) server.UpdaterInfo {
	t.Helper()
	resp, err := testHTTPClient(t).Get(url + "/api/v1/updater")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var info server.UpdaterInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET = %d, %v", resp.StatusCode, err)
	}
	return info
}

var human = map[string]string{"X-Milepost-Actor": "ksoichiro"}

func postUpdate(t *testing.T, url, sha string, headers map[string]string) int {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"sha": sha})
	req, err := http.NewRequest(http.MethodPost, url+"/api/v1/updater/requests", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := testHTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestUpdaterRequestRejectsAgents(t *testing.T) {
	t.Parallel()
	b := newFakeBuilds(t)
	dir := b.opts.Dir
	ts, _ := newTestServer(t, b.option)
	cases := map[string]map[string]string{
		"no actor":        {},
		"agent":           {"X-Milepost-Actor": "agent"},
		"claude-code":     {"X-Milepost-Actor": "claude-code"},
		"codex":           {"X-Milepost-Actor": "codex"},
		"agent session":   {"X-Milepost-Actor": "ksoichiro", "X-Milepost-Agent": "01ABC"},
		"unknown literal": {"X-Milepost-Actor": "unknown"},
	}
	for name, h := range cases {
		if got := postUpdate(t, ts.URL, latestSHA, h); got != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", name, got)
		}
	}
	if _, ok := updater.ReadRequest(dir); ok {
		t.Error("a refused request was written")
	}
}

func TestUpdaterRequestHumanActorAccepted(t *testing.T) {
	t.Parallel()
	b := newFakeBuilds(t)
	ts, _ := newTestServer(t, b.option)
	for name, sha := range map[string]string{
		"no build":    strings.Repeat("d", 40),
		"older build": olderSHA,
		"short SHA":   latestSHA[:12],
		"a name":      "latest",
	} {
		if got := postUpdate(t, ts.URL, sha, human); got != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", name, got)
		}
	}
	b.setDown(true)
	if got := postUpdate(t, ts.URL, latestSHA, human); got != http.StatusBadGateway {
		t.Errorf("builds not readable: status = %d, want 502", got)
	}
	b.setDown(false)
	if _, ok := updater.ReadRequest(b.opts.Dir); ok {
		t.Fatal("a refused request was written")
	}
	if got := postUpdate(t, ts.URL, latestSHA, human); got != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", got)
	}
	if req, ok := updater.ReadRequest(b.opts.Dir); !ok || req.SHA != latestSHA || req.RequestedBy != "ksoichiro" {
		t.Errorf("request = %+v, %v", req, ok)
	}
	if got := postUpdate(t, ts.URL, latestSHA, human); got != http.StatusConflict {
		t.Errorf("second request: status = %d, want 409", got)
	}
}

func TestUpdaterBusyStatusIs409(t *testing.T) {
	t.Parallel()
	b := newFakeBuilds(t)
	if err := updater.WriteStatus(b.opts.Dir, updater.Status{State: updater.StateDownloading}); err != nil {
		t.Fatal(err)
	}
	ts, _ := newTestServer(t, b.option)
	if got := postUpdate(t, ts.URL, latestSHA, human); got != http.StatusConflict {
		t.Errorf("status = %d, want 409", got)
	}
	// The page reads the state every two seconds then, and must not wait for GitHub.
	if info := getUpdater(t, ts.URL); info.Status.State != "downloading" || b.latestReads() != 0 {
		t.Errorf("state = %q after %d reads of the builds, want none", info.Status.State, b.latestReads())
	}
}

func TestUpdaterNotConfigured(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t)
	resp, err := testHTTPClient(t).Get(ts.URL + "/api/v1/updater")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var info server.UpdaterInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil || resp.StatusCode != http.StatusOK || info.Configured {
		t.Errorf("GET = %d %+v %v, want 200 configured=false", resp.StatusCode, info, err)
	}
	if got := postUpdate(t, ts.URL, latestSHA, human); got != http.StatusServiceUnavailable {
		t.Errorf("POST status = %d, want 503", got)
	}
}

func TestUpdaterInfoAndLogs(t *testing.T) {
	t.Parallel()
	b := newFakeBuilds(t)
	dir := b.opts.Dir
	if err := os.MkdirAll(updater.LogDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(updater.LogDir(dir)+"/20261109-120000.log", []byte("built"), 0o600); err != nil {
		t.Fatal(err)
	}
	ts, _ := newTestServer(t, b.option)
	info := getUpdater(t, ts.URL)
	want := server.UpdaterBuild{SHA: latestSHA, Subject: "latest", Version: "v-latest", Available: true, Newer: 3,
		CompareURL: "https://github.com/ksoichiro/milepost/compare/" + runningSHA + "..." + latestSHA}
	if info.Latest == nil || *info.Latest != want {
		t.Errorf("latest = %+v, want %+v", info.Latest, want)
	}
	if !info.Configured || info.ServiceManager != "systemd" || info.SHA != runningSHA || info.Subject != "running" ||
		info.Version != "test" || len(info.Logs) != 1 || info.RunningWork == nil || info.LatestError != "" ||
		info.ServiceFilesCommand != "" || len(info.WaitingRunners) != 0 || len(info.RestartSessions) != 0 {
		t.Errorf("info = %+v", info)
	}
	for _, name := range []string{"..%2F..%2Fetc%2Fpasswd", "%2Fetc%2Fpasswd", "missing"} {
		r, err := testHTTPClient(t).Get(ts.URL + "/api/v1/updater/logs/" + name)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Errorf("log %q: status = %d, want 404", name, r.StatusCode)
		}
	}
	r, err := testHTTPClient(t).Get(ts.URL + "/api/v1/updater/logs/20261109-120000")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	if r.StatusCode != http.StatusOK {
		t.Errorf("log status = %d", r.StatusCode)
	}
}

func postCheck(t *testing.T, url string, headers map[string]string) (int, server.UpdaterCheck) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+"/api/v1/updater/check", nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := testHTTPClient(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out server.UpdaterCheck
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// The latest build is kept for a while, a failed look keeps it on the page with
// the reason, and the button always looks.
func TestUpdaterKeepsTheLatestBuild(t *testing.T) {
	t.Parallel()
	b := newFakeBuilds(t)
	ts, _ := newTestServer(t, b.option)
	getUpdater(t, ts.URL)
	getUpdater(t, ts.URL)
	if n := b.latestReads(); n != 1 {
		t.Errorf("two reads of the page looked %d times, want once", n)
	}
	if code, _ := postCheck(t, ts.URL, map[string]string{"X-Milepost-Actor": "agent"}); code != http.StatusForbidden {
		t.Errorf("agent actor: status = %d, want 403", code)
	}
	if code, out := postCheck(t, ts.URL, human); code != http.StatusOK || out.Changed || out.SHA != latestSHA {
		t.Errorf("check = %d %+v, want no change", code, out)
	}
	next := strings.Repeat("e", 40)
	b.publish(next, "next", 14, model.RunnerProtocol)
	if code, out := postCheck(t, ts.URL, human); code != http.StatusOK || !out.Changed || out.SHA != next || out.Subject != "next" {
		t.Errorf("check = %d %+v, want changed to %s", code, out, next)
	}
	b.setDown(true)
	if code, _ := postCheck(t, ts.URL, human); code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", code)
	}
	if info := getUpdater(t, ts.URL); info.Latest == nil || info.Latest.SHA != next || info.LatestError == "" {
		t.Errorf("latest = %+v, error %q, want the last one and why", info.Latest, info.LatestError)
	}
	if _, ok := updater.ReadRequest(b.opts.Dir); ok {
		t.Error("a check asked for an update")
	}
}

func TestUpdaterWithoutReadableBuilds(t *testing.T) {
	t.Parallel()
	b := newFakeBuilds(t)
	b.opts.Source.Keys = nil
	ts, _ := newTestServer(t, b.option)
	if info := getUpdater(t, ts.URL); !info.Configured || info.Latest != nil || info.LatestError == "" {
		t.Errorf("info = %+v, want no latest build and why", info)
	}
}

// make deploy of a branch gives a build that no published one can be compared
// with by its commit alone.
func TestUpdaterAvailable(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change    func(*server.UpdaterOptions)
		available bool
		newer     int
		compare   bool
	}{
		"up to date":     {func(o *server.UpdaterOptions) { o.Commit, o.Sequence = latestSHA, 13 }, false, 0, false},
		"running newer":  {func(o *server.UpdaterOptions) { o.Sequence = 15 }, false, -2, true},
		"unknown commit": {func(o *server.UpdaterOptions) { o.Commit, o.Clean, o.Sequence = "", false, 0 }, true, 0, false},
	} {
		b := newFakeBuilds(t)
		tc.change(&b.opts)
		ts, _ := newTestServer(t, b.option)
		got := getUpdater(t, ts.URL).Latest
		if got == nil || got.Available != tc.available || got.Newer != tc.newer || (got.CompareURL != "") != tc.compare {
			t.Errorf("%s: latest = %+v", name, got)
		}
	}
}

func TestUpdaterServiceFiles(t *testing.T) {
	t.Parallel()
	for manager, want := range map[string]string{
		server.ManagerSystemd: "make install-vps-units", server.ManagerLaunchd: "make install-plists",
	} {
		for _, changed := range []bool{true, false} {
			b := newFakeBuilds(t)
			b.opts.ServiceManager = manager
			b.opts.ServiceFilesChanged = func() (bool, error) { return changed, nil }
			ts, _ := newTestServer(t, b.option)
			if got := getUpdater(t, ts.URL).ServiceFilesCommand; (changed && got != want) || (!changed && got != "") {
				t.Errorf("%s, changed %v: command = %q", manager, changed, got)
			}
		}
	}
	b := newFakeBuilds(t)
	b.opts.ServiceFilesChanged = func() (bool, error) { return false, fmt.Errorf("no such folder") }
	ts, _ := newTestServer(t, b.option)
	if got := getUpdater(t, ts.URL).ServiceFilesCommand; got != "" {
		t.Errorf("command after a failed comparison = %q, want none", got)
	}
}

// Between the request and the updater picking it up the status still says
// idle, so the page needs the request itself to show that an update is queued.
func TestUpdaterInfoShowsQueuedRequest(t *testing.T) {
	t.Parallel()
	b := newFakeBuilds(t)
	ts, _ := newTestServer(t, b.option)
	if getUpdater(t, ts.URL).Requested != nil {
		t.Error("requested is set before any request")
	}
	if got := postUpdate(t, ts.URL, latestSHA, human); got != http.StatusAccepted {
		t.Fatalf("status = %d", got)
	}
	info := getUpdater(t, ts.URL)
	if info.Requested == nil || info.Requested.SHA != latestSHA || info.Requested.RequestedBy != "ksoichiro" || info.Status.State != "idle" {
		t.Errorf("info = %+v, want a queued request with the status still idle", info)
	}
}
