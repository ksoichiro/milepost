package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// machine is one computer of the end to end test: its own home, config and
// data, and only the programs it was given.
type machine struct {
	t    *testing.T
	bin  string
	home string
	env  []string
}

func newMachine(t *testing.T, bin, path string, env ...string) *machine {
	t.Helper()
	home := t.TempDir()
	return &machine{t: t, bin: bin, home: home, env: append([]string{
		"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "MILEPOST_DATA_DIR=" + filepath.Join(home, "data"),
		"TMPDIR=" + os.TempDir(), "PATH=" + path, "SHELL=/usr/bin/false"}, env...)}
}

func (m *machine) command(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...) //nolint:gosec // git or the binary this test built
	c.Env, c.Dir = m.env, m.home
	return c
}

func (m *machine) must(stdin string, args ...string) string {
	m.t.Helper()
	c := m.command(m.bin, args...)
	c.Stdin = strings.NewReader(stdin)
	out, err := c.CombinedOutput()
	if err != nil {
		m.t.Fatalf("milepost %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// serve runs a command until the test ends or stop is called, which returns how
// the command exited.
func (m *machine) serve(args ...string) (stop func() error) {
	m.t.Helper()
	log, err := os.CreateTemp(m.home, "log-*")
	if err != nil {
		m.t.Fatal(err)
	}
	c := m.command(m.bin, args...)
	c.Stdout, c.Stderr = log, log
	if err := c.Start(); err != nil {
		m.t.Fatal(err)
	}
	stopped := false
	var exit error
	stop = func() error {
		if stopped {
			return exit
		}
		stopped = true
		_ = c.Process.Signal(syscall.SIGTERM)
		kill := time.AfterFunc(20*time.Second, func() { _ = c.Process.Kill() })
		exit = c.Wait()
		kill.Stop()
		_ = log.Close()
		return exit
	}
	m.t.Cleanup(func() {
		_ = stop()
		if m.t.Failed() {
			hosts, _ := filepath.Glob(filepath.Join(m.home, "data", "runner", "agents", "*.log"))
			for _, name := range append(hosts, log.Name()) {
				b, _ := os.ReadFile(name)
				m.t.Logf("milepost %v, %s:\n%s", args, filepath.Base(name), b[max(0, len(b)-4000):])
			}
		}
	})
	return stop
}

// killHosts ends the hosts that a failed test left: they outlive the runner.
func (m *machine) killHosts() {
	files, _ := filepath.Glob(filepath.Join(m.home, "data", "runner", "hosts", "*.json"))
	for _, name := range files {
		var h struct{ PID int }
		b, _ := os.ReadFile(name) //nolint:gosec // a file below the test's directory
		if json.Unmarshal(b, &h) == nil && h.PID > 1 {
			_ = syscall.Kill(h.PID, syscall.SIGTERM)
		}
	}
}

// claudeStub answers the question for the version and the AI job refine.
const claudeStub = `#!/bin/sh
case "$*" in *--version*) echo '2.0.0 (Claude Code)'; exit ;; esac
cat >/dev/null
echo '{"type":"result","subtype":"success","is_error":false,"result":"{}","structured_output":{"title":"A clear title","body":"What to do."}}'
`

// api calls the server as the web UI does.
type api struct {
	t   *testing.T
	url string
}

func (a api) call(method, path string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, a.url+"/api/v1"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("X-Milepost-Actor", "owner")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err = io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

func (a api) must(method, path string, in, out any) {
	a.t.Helper()
	if err := a.call(method, path, in, out); err != nil {
		a.t.Fatal(err)
	}
}

func freeAddress(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

func buildMilepost(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "milepost")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "github.com/ksoichiro/milepost/cmd/milepost").CombinedOutput(); err != nil { //nolint:gosec // fixed arguments
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// openTerminal opens a shell in the worktree of a session and returns what types
// a command there and waits for its output. A runner that is too old has none,
// and the reason says so.
func openTerminal(a api, s model.AgentSession, protocol int) func(command, want string) {
	a.t.Helper()
	var term model.Terminal
	err := a.call(http.MethodPost, "/terminals", model.TerminalOpen{SessionID: s.ID, Cols: 200, Rows: 20}, &term)
	if protocol < model.RunnerJobKinds[model.RunnerJobTerminalOpen].MinProtocol {
		if err == nil || !strings.Contains(err.Error(), "503") {
			a.t.Errorf("a terminal on a runner with protocol %d: %v", protocol, err)
		}
		return nil
	}
	if err != nil {
		a.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url+"/api/v1/terminals/"+term.ID+"/stream", nil)
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { _ = resp.Body.Close() })
	var mu sync.Mutex
	var printed []byte
	go func() {
		for dec := bufio.NewScanner(resp.Body); dec.Scan(); {
			var out struct{ Data []byte }
			if line, ok := bytes.CutPrefix(dec.Bytes(), []byte("data: ")); ok && json.Unmarshal(line, &out) == nil {
				mu.Lock()
				printed = append(printed, out.Data...)
				mu.Unlock()
			}
		}
	}()
	run := func(command, want string) {
		a.t.Helper()
		a.must(http.MethodPost, "/terminals/"+term.ID+"/input", map[string]any{"data": []byte(command + "\r")}, nil)
		waitFor(a.t, want+" in the terminal", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return bytes.Contains(printed, []byte(want))
		})
	}
	run(`echo "$((40+2)) $(pwd -P | sed 's/.*worktrees//') [$MILEPOST_TERMINAL_TOKEN$MILEPOST_TOKEN]"`, filepath.Base(s.WorktreePath)+" []")
	return run
}

func TestSessionOnARunnerEndToEnd(t *testing.T) {
	// A runner tells its hosts apart by the start time ps prints.
	if err := exec.Command("ps", "-p", "1").Run(); err != nil {
		t.Skipf("this environment does not allow ps: %v", err)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	bin := buildMilepost(t)
	testRunner(t, bin, bin)
}

// Published builds as runners of today's server. `make skew` downloads them and
// sets the variable. Nothing that is missing is skipped here, because the job in
// CI would then pass without a test.
func TestPublishedRunnersEndToEnd(t *testing.T) {
	dir := os.Getenv("MILEPOST_SKEW_DIR")
	if dir == "" {
		t.Skip("MILEPOST_SKEW_DIR is not set, see `make skew`")
	}
	runners, err := filepath.Glob(filepath.Join(dir, "protocol-*", "milepost-"+runtime.GOOS+"-"+runtime.GOARCH))
	if err != nil || len(runners) == 0 {
		t.Fatalf("no published build for this platform in %s: %v", dir, err)
	}
	server := buildMilepost(t)
	for _, runner := range runners {
		t.Run(filepath.Base(filepath.Dir(runner)), func(t *testing.T) { testRunner(t, server, runner) })
	}
}

// testRunner runs a server that has neither claude nor git nor gh, and one
// runner that has them, both as real processes of the given binaries. The
// runner registers, does an AI job, and takes a session from start to finish.
func testRunner(t *testing.T, serverBin, runnerBin string) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	addr := freeAddress(t)
	a := api{t, "http://" + addr}
	server := newMachine(t, serverBin, t.TempDir(), "MILEPOST_LISTEN="+addr, "MILEPOST_URL="+a.url, "MILEPOST_TOKEN=secret",
		"MILEPOST_REFINE_CLAUDE_PATH=/nonexistent/claude")
	// The runner says that it has claude because of this file, and AI jobs run it.
	// Its sessions use the stub.
	claude := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(claude, []byte(claudeStub), 0o700); err != nil { //nolint:gosec // it has to be executable
		t.Fatal(err)
	}
	studio := newMachine(t, runnerBin, filepath.Dir(git)+":/usr/bin:/bin", "MILEPOST_URL="+a.url, "MILEPOST_AGENT_STUB=1",
		// Or a published build would replace itself by that of the server's commit.
		"MILEPOST_RUNNER_AUTO_UPDATE=0",
		"MILEPOST_REFINE_CLAUDE_PATH="+claude, "SHELL=/bin/sh")

	t.Cleanup(studio.killHosts)
	repo := filepath.Join(studio.home, "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "old.txt"), []byte("old line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main", repo}, {"-C", repo, "add", "."},
		{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "x"}} {
		if out, err := studio.command(git, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	stopServer := server.serve("server", "run")
	var runners []model.Runner
	waitFor(t, "answer of the server", func() bool { return a.call(http.MethodGet, "/runners", nil, &runners) == nil })
	var status struct {
		Available bool
		Reason    string
	}
	a.must(http.MethodGet, "/agent-sessions/status", nil, &status)
	if status.Available || !strings.Contains(status.Reason, "/nonexistent/claude") {
		t.Fatalf("a server without tools: %+v", status)
	}

	var enr model.RunnerEnrollment
	if err := json.Unmarshal([]byte(server.must("", "runner", "add", "studio", "--json")), &enr); err != nil {
		t.Fatal(err)
	}
	studio.must(enr.Code+"\n", "runner", "register")
	server.must("", "project", "create", "ABC", "--name", "Name")
	server.must("", "project", "update", "ABC", "--runner", "studio="+repo)
	server.must("", "task", "create", "-p", "ABC", "work")
	server.must("", "task", "create", "-p", "ABC", "vague")
	a.must(http.MethodGet, "/agent-sessions/status", nil, &status)
	if !status.Available {
		t.Fatalf("with a listed runner: %+v", status)
	}

	stop := studio.serve("runner", "run")
	waitFor(t, "runner", func() bool {
		a.must(http.MethodGet, "/runners", nil, &runners)
		return slices.ContainsFunc(runners, func(r model.Runner) bool { return r.Name == "studio" && r.Status == model.RunnerOnline })
	})
	// The runner is the binary it should be.
	var version struct {
		Version  string
		Protocol int
	}
	if err := json.Unmarshal([]byte(studio.must("", "version", "--json")), &version); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(runners, func(r model.Runner) bool { return r.Name == "studio" })
	if r := runners[i]; r.Version != version.Version || r.Protocol != version.Protocol {
		t.Fatalf("the runner has version %q and protocol %d, want %+v", r.Version, r.Protocol, version)
	}
	t.Logf("runner: version %s, protocol %d. Server: protocol %d", version.Version, version.Protocol, model.RunnerProtocol)

	a.must(http.MethodPost, "/tasks/ABC-2/refinements", map[string]any{}, nil)
	var refined model.TaskDetail
	waitFor(t, "end of the AI job", func() bool {
		a.must(http.MethodGet, "/tasks/ABC-2", nil, &refined)
		return len(refined.Refinements) == 1 && refined.Refinements[0].FinishedAt != nil
	})
	if r := refined.Refinements[0]; r.State != model.RefinementSucceeded || r.ProposedTitle == nil || *r.ProposedTitle != "A clear title" {
		t.Fatalf("refinement = %+v", r)
	}

	a.must(http.MethodPost, "/tasks/ABC-1/agent-sessions", map[string]any{"prompt": "STUB-ASK please"}, nil)
	task := func() (*model.TaskDetail, model.AgentSession) {
		t.Helper()
		var d model.TaskDetail
		a.must(http.MethodGet, "/tasks/ABC-1", nil, &d)
		if len(d.AgentSessions) != 1 {
			t.Fatalf("sessions = %+v", d.AgentSessions)
		}
		return &d, d.AgentSessions[0]
	}
	t.Cleanup(func() {
		if t.Failed() {
			_, s := task()
			t.Logf("session = %+v", s)
		}
	})
	state := func(want model.AgentState) func() bool {
		return func() bool { _, s := task(); return s.State == want }
	}
	waitFor(t, "question", state(model.AgentRequiresAction))
	_, s := task()
	if !strings.Contains(s.WorktreePath, filepath.Base(studio.home)) || s.RunnerID != enr.Runner.ID {
		t.Errorf("the session is not on the runner: %+v", s)
	}

	path := "/agent-sessions/" + s.ID
	events := func() []model.AgentEvent {
		t.Helper()
		var out struct{ Events []model.AgentEvent }
		a.must(http.MethodGet, path+"/events", nil, &out)
		return out.Events
	}
	var question struct {
		RequestID string `json:"request_id"`
		Request   struct {
			Input map[string]any `json:"input"`
		} `json:"request"`
	}
	// The state can arrive in an earlier upload than the question itself.
	waitFor(t, "question event", func() bool {
		evs := events()
		i := slices.IndexFunc(evs, func(e model.AgentEvent) bool { return e.Type == "control_request/can_use_tool" })
		if i < 0 {
			return false
		}
		if err := json.Unmarshal(evs[i].Payload, &question); err != nil {
			t.Fatal(err)
		}
		return true
	})
	if question.RequestID == "" {
		t.Fatalf("no request ID in %+v", events())
	}
	question.Request.Input["answers"] = map[string]string{"Which color?": "Blue"}
	a.must(http.MethodPost, path+"/answers",
		map[string]any{"request_id": question.RequestID, "behavior": "allow", "updated_input": question.Request.Input}, nil)
	waitFor(t, "reply to the answer", func() bool {
		return slices.ContainsFunc(events(), func(e model.AgentEvent) bool { return strings.Contains(string(e.Payload), "Chosen: Blue") })
	})
	waitFor(t, "end of the turn", state(model.AgentIdle))
	testChangesOnARunner(t, a, path, s.WorktreePath, serverBin == runnerBin, version.Protocol)

	// The agent and a terminal outlive the runner, but finishing waits for it.
	term := openTerminal(a, s, version.Protocol)
	_ = stop()
	if term != nil {
		term("echo again-$((40+3))", "again-43")
	}
	a.must(http.MethodPost, "/tasks/ABC-1/finish", map[string]any{"merge": []string{}}, nil)
	waitFor(t, "waiting job", func() bool {
		var jobs []model.RunnerJob
		a.must(http.MethodGet, "/runner-jobs", nil, &jobs)
		return slices.ContainsFunc(jobs, func(j model.RunnerJob) bool {
			return j.State == model.RunnerJobWaiting && j.PinnedRunner == "studio"
		})
	})
	if _, s := task(); s.State == model.AgentFinished {
		t.Fatal("finished without the runner")
	}
	if _, err := os.Stat(s.WorktreePath); err != nil {
		t.Fatal(err)
	}

	studio.serve("runner", "run")
	waitFor(t, "finished session", state(model.AgentFinished))
	waitFor(t, "done task", func() bool { d, _ := task(); return d.StatusCategory == model.CategoryDone })
	waitFor(t, "cleanup", func() bool { _, err := os.Stat(s.WorktreePath); return os.IsNotExist(err) })

	// The server stops at once while the runner waits for work and a proxy holds
	// a connection it has not used yet.
	dial(t, addr)
	time.Sleep(100 * time.Millisecond) // the server cannot say that it has accepted
	start := time.Now()
	if err := stopServer(); err != nil {
		t.Errorf("the server ended with %v", err)
	}
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("the server took %v to stop", took)
	}
}

// testChangesOnARunner reads what the files changed screen shows of a session on
// a runner: an added file and a deleted one. An older runner sends no counts.
func testChangesOnARunner(t *testing.T, a api, session, worktree string, counts bool, protocol int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(worktree, "new.txt"), []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(worktree, "old.txt")); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Changes []struct {
			Path, Status, Digest string
			Additions, Deletions *int
		}
	}
	a.must(http.MethodGet, session+"/changes", nil, &out)
	changes := out.Changes
	status := map[string]string{}
	for _, c := range changes {
		status[c.Path] = c.Status
		if counts && (c.Digest == "" || c.Additions == nil || c.Deletions == nil || *c.Additions+*c.Deletions == 0) {
			t.Errorf("no counts or digest: %+v", c)
		}
	}
	if len(changes) != 2 || status["new.txt"] != "?" || status["old.txt"] != "D" {
		t.Errorf("changes = %+v", changes)
	}
	type content struct{ Kind, Content, Change, Diff string }
	var added, deleted content
	a.must(http.MethodGet, session+"/file?path=new.txt", nil, &added)
	if added.Content != "one\ntwo\n" || added.Change != "?" {
		t.Errorf("added file = %+v", added)
	}
	a.must(http.MethodGet, session+"/file?path=old.txt", nil, &deleted)
	if deleted.Kind != "text" || deleted.Content != "" || deleted.Change != "D" || !strings.Contains(deleted.Diff, "-old line") {
		t.Errorf("deleted file = %+v", deleted)
	}
	// The list of every file came with protocol 5. An older runner says so.
	var all struct{ Files []string }
	err := a.call(http.MethodGet, session+"/files", nil, &all)
	if protocol >= model.RunnerJobKinds[model.RunnerJobGitReadTree].MinProtocol {
		if err != nil || !slices.Contains(all.Files, "new.txt") || slices.Contains(all.Files, "old.txt") {
			t.Errorf("files = %q, %v", all.Files, err)
		}
	} else if err == nil || !strings.Contains(err.Error(), ": 503 ") || !strings.Contains(err.Error(), "needs a newer milepost") {
		t.Errorf("files of an older runner = %q, %v", all.Files, err)
	}
	// The runner keeps a worktree with changes, and the caller waits for the cleanup.
	if err := os.Remove(filepath.Join(worktree, "new.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, "old.txt"), []byte("old line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
