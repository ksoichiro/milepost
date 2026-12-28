package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/updater"
)

func updaterRepo(t *testing.T) (repo, mainSHA, sideSHA string) {
	t.Helper()
	repo = t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "first")
	mainSHA = git("rev-parse", "HEAD")
	git("checkout", "-q", "-b", "side")
	git("commit", "-q", "--allow-empty", "-m", "side only")
	sideSHA = git("rev-parse", "HEAD")
	git("checkout", "-q", "main")
	return repo, mainSHA, sideSHA
}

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
	repo, mainSHA, _ := updaterRepo(t)
	dir := t.TempDir()
	ts, _ := newTestServer(t, func(o *server.Options) { o.UpdaterDir, o.UpdaterRepo = dir, repo })
	cases := map[string]map[string]string{
		"no actor":        {},
		"agent":           {"X-Milepost-Actor": "agent"},
		"claude-code":     {"X-Milepost-Actor": "claude-code"},
		"codex":           {"X-Milepost-Actor": "codex"},
		"agent session":   {"X-Milepost-Actor": "ksoichiro", "X-Milepost-Agent": "01ABC"},
		"unknown literal": {"X-Milepost-Actor": "unknown"},
	}
	for name, h := range cases {
		if got := postUpdate(t, ts.URL, mainSHA, h); got != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", name, got)
		}
	}
	if _, ok := updater.ReadRequest(dir); ok {
		t.Error("a refused request was written")
	}
}

func TestUpdaterRequestHumanActorAccepted(t *testing.T) {
	t.Parallel()
	repo, mainSHA, sideSHA := updaterRepo(t)
	dir := t.TempDir()
	ts, _ := newTestServer(t, func(o *server.Options) { o.UpdaterDir, o.UpdaterRepo = dir, repo })
	human := map[string]string{"X-Milepost-Actor": "ksoichiro"}
	if got := postUpdate(t, ts.URL, sideSHA, human); got != http.StatusUnprocessableEntity {
		t.Errorf("SHA off main: status = %d, want 422", got)
	}
	if got := postUpdate(t, ts.URL, mainSHA, human); got != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", got)
	}
	if req, ok := updater.ReadRequest(dir); !ok || req.SHA != mainSHA || req.RequestedBy != "ksoichiro" {
		t.Errorf("request = %+v, %v", req, ok)
	}
	if got := postUpdate(t, ts.URL, mainSHA, human); got != http.StatusConflict {
		t.Errorf("second request: status = %d, want 409", got)
	}
}

func TestUpdaterBusyStatusIs409(t *testing.T) {
	t.Parallel()
	repo, mainSHA, _ := updaterRepo(t)
	dir := t.TempDir()
	if err := updater.WriteStatus(dir, updater.Status{State: updater.StateBuilding}); err != nil {
		t.Fatal(err)
	}
	ts, _ := newTestServer(t, func(o *server.Options) { o.UpdaterDir, o.UpdaterRepo = dir, repo })
	if got := postUpdate(t, ts.URL, mainSHA, map[string]string{"X-Milepost-Actor": "ksoichiro"}); got != http.StatusConflict {
		t.Errorf("status = %d, want 409", got)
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
	if got := postUpdate(t, ts.URL, "abcdef0", map[string]string{"X-Milepost-Actor": "ksoichiro"}); got != http.StatusServiceUnavailable {
		t.Errorf("POST status = %d, want 503", got)
	}
}

func TestUpdaterInfoAndLogs(t *testing.T) {
	t.Parallel()
	repo, mainSHA, _ := updaterRepo(t)
	dir := t.TempDir()
	if err := os.MkdirAll(updater.LogDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(updater.LogDir(dir)+"/20261109-120000.log", []byte("built"), 0o600); err != nil {
		t.Fatal(err)
	}
	ts, _ := newTestServer(t, func(o *server.Options) { o.UpdaterDir, o.UpdaterRepo = dir, repo })
	resp, err := testHTTPClient(t).Get(ts.URL + "/api/v1/updater")
	if err != nil {
		t.Fatal(err)
	}
	var info server.UpdaterInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !info.Configured || info.Main == nil || info.Main.SHA != mainSHA || info.Main.Subject != "first" ||
		info.Version != "test" || len(info.Logs) != 1 || info.RunningWork == nil {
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

func TestUpdaterCheckFetchesAndAdvancesMain(t *testing.T) {
	t.Parallel()
	origin, clone := t.TempDir(), t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(origin, "init", "-q", "--bare", "-b", "main")
	if out, err := exec.Command("git", "clone", "-q", origin, clone).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	git(clone, "checkout", "-q", "-b", "main")
	git(clone, "commit", "-q", "--allow-empty", "-m", "first")
	git(clone, "push", "-q", "origin", "main")
	other := t.TempDir()
	if out, err := exec.Command("git", "clone", "-q", origin, other).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	git(other, "commit", "-q", "--allow-empty", "-m", "second")
	git(other, "push", "-q", "origin", "main")
	want := git(other, "rev-parse", "HEAD")

	ts, _ := newTestServer(t, func(o *server.Options) { o.UpdaterDir, o.UpdaterRepo = t.TempDir(), clone })
	if code, _ := postCheck(t, ts.URL, map[string]string{"X-Milepost-Actor": "agent"}); code != http.StatusForbidden {
		t.Errorf("agent actor: status = %d, want 403", code)
	}
	code, out := postCheck(t, ts.URL, map[string]string{"X-Milepost-Actor": "ksoichiro"})
	if code != http.StatusOK || !out.Advanced || out.SHA != want || out.Subject != "second" {
		t.Errorf("check = %d %+v, want advanced to %s", code, out, want)
	}
}

func TestUpdaterCheckFetchFailureIs502(t *testing.T) {
	t.Parallel()
	repo, _, _ := updaterRepo(t) // has no origin remote
	ts, _ := newTestServer(t, func(o *server.Options) { o.UpdaterDir, o.UpdaterRepo = t.TempDir(), repo })
	if code, _ := postCheck(t, ts.URL, map[string]string{"X-Milepost-Actor": "ksoichiro"}); code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", code)
	}
}

// Between the request and the updater picking it up the status still says
// idle, so the page needs the request itself to show that an update is queued.
func TestUpdaterInfoShowsQueuedRequest(t *testing.T) {
	t.Parallel()
	repo, mainSHA, _ := updaterRepo(t)
	dir := t.TempDir()
	ts, _ := newTestServer(t, func(o *server.Options) { o.UpdaterDir, o.UpdaterRepo = dir, repo })
	get := func() server.UpdaterInfo {
		resp, err := testHTTPClient(t).Get(ts.URL + "/api/v1/updater")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var info server.UpdaterInfo
		if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
			t.Fatal(err)
		}
		return info
	}
	if get().Requested != nil {
		t.Error("requested is set before any request")
	}
	if got := postUpdate(t, ts.URL, mainSHA, map[string]string{"X-Milepost-Actor": "ksoichiro"}); got != http.StatusAccepted {
		t.Fatalf("status = %d", got)
	}
	info := get()
	if info.Requested == nil || info.Requested.SHA != mainSHA || info.Requested.RequestedBy != "ksoichiro" || info.Status.State != "idle" {
		t.Errorf("info = %+v, want a queued request with the status still idle", info)
	}
}
