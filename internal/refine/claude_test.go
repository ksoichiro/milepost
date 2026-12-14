package refine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ksoichiro/milepost/internal/model"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestArgvPinned(t *testing.T) {
	want := []string{
		"-p", "--output-format", "json",
		"--json-schema", `{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"},"objection":{"type":"object","properties":{"kind":{"type":"string"},"reason":{"type":"string"}}},"label":{"type":"string"}},"required":["title","body"]}`,
		"--restricted", "--safe-mode",
		"--tools", "Read,Grep,Glob",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
	}
	got := (ClaudeRunner{}).argv("")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("argv =\n%q\nwant\n%q", got, want)
	}
	for _, a := range got {
		if strings.Contains(a, "crash on start") {
			t.Errorf("argv carries task text: %q", a)
		}
	}
}

func TestArgvWithModel(t *testing.T) {
	base := (ClaudeRunner{}).argv("")
	want := append(append([]string{}, base...), "--model", "opus")
	if got := (ClaudeRunner{}).argv("opus"); !reflect.DeepEqual(got, want) {
		t.Errorf("argv =\n%q\nwant\n%q", got, want)
	}
}

func TestProbeArgv(t *testing.T) {
	want := []string{
		"-p", "--output-format", "json",
		"--restricted", "--safe-mode",
		"--tools", "",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
		"--model", "sonnet",
	}
	got := (ClaudeRunner{}).probeArgv("sonnet")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("probeArgv =\n%q\nwant\n%q", got, want)
	}
	for _, a := range got {
		if strings.Contains(a, "Read") {
			t.Errorf("probe argv grants a tool: %q", a)
		}
	}
}

func TestParseResultSuccess(t *testing.T) {
	out, err := parseResult(fixture(t, "success.json"))
	if err != nil {
		t.Fatal(err)
	}
	if out.Title != "INSIDE-OK-4711" || out.Body != "done" {
		t.Errorf("got %+v", out)
	}
}

func TestParseResultObjection(t *testing.T) {
	in := func(objection string) []byte {
		return []byte(`{"structured_output":{"title":"a","body":"b","objection":` + objection + `}}`)
	}
	out, err := parseResult(in(`{"kind":"conflict","reason":"r"}`))
	if err != nil {
		t.Fatal(err)
	}
	if out.Objection == nil || *out.Objection != (model.Objection{Kind: model.ObjectionConflict, Reason: "r"}) {
		t.Errorf("objection = %+v", out.Objection)
	}

	// A sloppy objection is dropped so the proposal survives.
	dropped := map[string][]byte{
		"absent":        []byte(`{"structured_output":{"title":"a","body":"b"}}`),
		"null":          in(`null`),
		"empty":         in(`{}`),
		"unknown kind":  in(`{"kind":"maybe","reason":"r"}`),
		"wrong case":    in(`{"kind":"Resolved","reason":"r"}`),
		"spaced kind":   in(`{"kind":" gone ","reason":"r"}`),
		"blank reason":  in(`{"kind":"gone","reason":"  "}`),
		"kind not text": in(`{"kind":1,"reason":"r"}`),
		"not an object": in(`"resolved"`),
	}
	for name, stdout := range dropped {
		t.Run(name, func(t *testing.T) {
			out, err := parseResult(stdout)
			if err != nil {
				t.Fatal(err)
			}
			if out.Title != "a" || out.Body != "b" || out.Objection != nil {
				t.Errorf("got %+v", out)
			}
		})
	}
}

func TestParseResultInvalid(t *testing.T) {
	cases := map[string]string{
		"not json":        `hello`,
		"no structured":   `{"is_error":false,"result":"{\"title\":\"a\",\"body\":\"b\"}"}`,
		"prose around":    `Here you go: {"structured_output":{"title":"a","body":"b"}}`,
		"missing title":   `{"structured_output":{"body":"b"}}`,
		"empty title":     `{"structured_output":{"title":"","body":"b"}}`,
		"blank title":     `{"structured_output":{"title":"  \n","body":"b"}}`,
		"empty body":      `{"structured_output":{"title":"a","body":""}}`,
		"blank body":      `{"structured_output":{"title":"a","body":" \t"}}`,
		"wrong type":      `{"structured_output":{"title":1,"body":"b"}}`,
		"null structured": `{"structured_output":null}`,
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseResult([]byte(in))
			var e *Error
			if !errors.As(err, &e) || e.Kind != model.RefineErrorInvalidOutput {
				t.Fatalf("got %v", err)
			}
			if e.Reason != "Claude returned output milepost could not read." {
				t.Errorf("reason %q", e.Reason)
			}
		})
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name     string
		exit     int
		stdout   []byte
		stderr   string
		model    string
		timedOut bool
		timeout  time.Duration
		kind     model.RefineErrorKind
		reason   string
		detail   string
	}{
		{name: "auth", exit: 1, stdout: fixture(t, "not-logged-in.json"), kind: model.RefineErrorAuth,
			reason: "Claude Code is not signed in. Run `claude` on the server machine and sign in."},
		{name: "expired login is auth, not usage limit", exit: 1, stdout: fixture(t, "login-expired.json"), kind: model.RefineErrorAuth,
			reason: "Claude Code is not signed in. Run `claude` on the server machine and sign in. (Failed to authenticate: this login reached its time limit and cannot be renewed. Run claude auth login to sign in again, or use claude setup-token and set CLAUDE_CODE_OAUTH_TOKEN for unattended jobs)"},
		{name: "unknown model", exit: 1, stdout: fixture(t, "unknown-model.json"), model: "no-such-model-xyz", kind: model.RefineErrorAPI,
			reason: `Claude cannot use model "no-such-model-xyz". Change Refine model in Preferences, or refine.model in config.toml.`},
		{name: "usage limit keeps reset time", exit: 1, stdout: fixture(t, "usage-limit.json"), kind: model.RefineErrorUsageLimit,
			reason: "Claude usage limit reached. (Claude usage limit reached|resets at 3pm (Asia/Tokyo))"},
		{name: "api error", exit: 1, stdout: fixture(t, "api-error.json"), kind: model.RefineErrorAPI,
			reason: "API Error: 529 Overloaded"},
		{name: "timeout 5m", timedOut: true, timeout: 5 * time.Minute, kind: model.RefineErrorTimeout, reason: "Took longer than 5m."},
		{name: "timeout 90s", timedOut: true, timeout: 90 * time.Second, kind: model.RefineErrorTimeout, reason: "Took longer than 1m30s."},
		{name: "timeout 1h", timedOut: true, timeout: time.Hour, kind: model.RefineErrorTimeout, reason: "Took longer than 1h."},
		{name: "other with stderr", exit: 1, stderr: "error: unknown option '--x'\n", kind: model.RefineErrorOther,
			reason: "Refine failed.", detail: "error: unknown option '--x'\n"},
		{name: "other falls back to stdout", exit: 2, stdout: []byte("garbage"), kind: model.RefineErrorOther,
			reason: "Refine failed.", detail: "garbage"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := classify(c.exit, c.stdout, []byte(c.stderr), c.timedOut, c.timeout, refineModelReason(c.model))
			if e == nil {
				t.Fatal("nil error")
			}
			if e.Kind != c.kind || e.Reason != c.reason || e.Detail != c.detail {
				t.Errorf("got %+v", e)
			}
		})
	}
}

func TestClassifySuccessIsNil(t *testing.T) {
	if e := classify(0, fixture(t, "success.json"), nil, false, time.Minute, "x"); e != nil {
		t.Errorf("got %+v", e)
	}
}

func stubRunner(t *testing.T, name string, timeout time.Duration) (ClaudeRunner, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("STUB_DIR", dir)
	path, err := filepath.Abs(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return ClaudeRunner{Path: path, Timeout: timeout}, dir
}

func TestClaudeRunnerWithStub(t *testing.T) {
	r, stubDir := stubRunner(t, "stub-ok.sh", time.Minute)
	work := t.TempDir()
	in := testInput()
	in.Model = "opus"
	out, err := r.Run(context.Background(), in, work)
	if err != nil {
		t.Fatal(err)
	}
	if out.Title != "INSIDE-OK-4711" || out.Body != "done" {
		t.Errorf("got %+v", out)
	}
	stdin, _ := os.ReadFile(filepath.Join(stubDir, "stdin.txt"))
	if !strings.Contains(string(stdin), "crash on start") {
		t.Errorf("stub stdin = %q", stdin)
	}
	args, _ := os.ReadFile(filepath.Join(stubDir, "args.txt"))
	if !strings.HasSuffix(strings.TrimSpace(string(args)), "--model opus") {
		t.Errorf("stub args = %q", args)
	}
	pwd, _ := os.ReadFile(filepath.Join(stubDir, "pwd.txt"))
	wantDir, _ := filepath.EvalSymlinks(work)
	if strings.TrimSpace(string(pwd)) != wantDir {
		t.Errorf("cwd = %q want %q", pwd, wantDir)
	}
}

func TestCheckModelOK(t *testing.T) {
	r, stubDir := stubRunner(t, "stub-probe.sh", time.Minute)
	if err := r.CheckModel(context.Background(), "sonnet"); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(stubDir, "args.txt"))
	if !strings.HasSuffix(strings.TrimSpace(string(args)), "--model sonnet") {
		t.Errorf("stub args = %q", args)
	}
	stdin, _ := os.ReadFile(filepath.Join(stubDir, "stdin.txt"))
	if string(stdin) != "Reply with OK." {
		t.Errorf("stub stdin = %q", stdin)
	}
}

func TestCheckModelClassifies(t *testing.T) {
	cases := []struct {
		fixture string
		kind    model.RefineErrorKind
		reason  string
	}{
		{"unknown-model.json", model.RefineErrorAPI,
			`Claude cannot use model "sonnet". Check the name, or try an alias such as sonnet or opus.`},
		{"not-logged-in.json", model.RefineErrorAuth, reasonAuth},
		{"login-expired.json", model.RefineErrorAuth, "Claude Code is not signed in. Run `claude` on the server machine and sign in. (Failed to authenticate: this login reached its time limit and cannot be renewed. Run claude auth login to sign in again, or use claude setup-token and set CLAUDE_CODE_OAUTH_TOKEN for unattended jobs)"},
		{"usage-limit.json", model.RefineErrorUsageLimit, "Claude usage limit reached. (Claude usage limit reached|resets at 3pm (Asia/Tokyo))"},
	}
	for _, c := range cases {
		t.Run(c.fixture, func(t *testing.T) {
			r, _ := stubRunner(t, "stub-probe.sh", time.Minute)
			t.Setenv("STUB_FIXTURE", c.fixture)
			err := r.CheckModel(context.Background(), "sonnet")
			var e *Error
			if !errors.As(err, &e) || e.Kind != c.kind || e.Reason != c.reason {
				t.Fatalf("got %+v", err)
			}
		})
	}
}

func TestCheckModelRemovesTempDir(t *testing.T) {
	r, stubDir := stubRunner(t, "stub-probe.sh", time.Minute)
	if err := r.CheckModel(context.Background(), "sonnet"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(stubDir, "pwd.txt"))
	dir := strings.TrimSpace(string(raw))
	if !strings.Contains(dir, "milepost-probe-") {
		t.Fatalf("probe ran in %q", dir)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("probe dir still exists: %v", err)
	}
}

func TestCheckModelMissingBinary(t *testing.T) {
	r := ClaudeRunner{Path: filepath.Join(t.TempDir(), "nope")}
	err := r.CheckModel(context.Background(), "sonnet")
	var e *Error
	if !errors.As(err, &e) || e.Kind != model.RefineErrorNotFound {
		t.Fatalf("got %v", err)
	}
}

func TestCheckModelTimeout(t *testing.T) {
	r, _ := stubRunner(t, "stub-hang.sh", time.Minute)
	r.ProbeTimeout = 300 * time.Millisecond
	err := r.CheckModel(context.Background(), "sonnet")
	var e *Error
	if !errors.As(err, &e) || e.Kind != model.RefineErrorTimeout || e.Reason != "Took longer than 300ms." {
		t.Fatalf("got %v", err)
	}
}

func TestCheckModelCancelled(t *testing.T) {
	r, _ := stubRunner(t, "stub-hang.sh", time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := r.CheckModel(ctx, "sonnet")
	var e *Error
	if !errors.As(err, &e) || e.Kind != model.RefineErrorOther || e.Reason != "Model check was cancelled." {
		t.Fatalf("got %v", err)
	}
}

func TestRefineModelReasonEmptyName(t *testing.T) {
	want := "Claude cannot use its default model. Set Refine model in Preferences, or refine.model in config.toml."
	if got := refineModelReason(""); got != want {
		t.Errorf("got %q", got)
	}
}

func TestClaudeRunnerTimeoutKillsProcessGroup(t *testing.T) {
	testClaudeRunnerTimeoutKillsProcessGroup(t, 500*time.Millisecond)
}

func testClaudeRunnerTimeoutKillsProcessGroup(t *testing.T, timeout time.Duration) {
	// Under heavy load the stub may be killed before it has started its child
	// and written the pid file. That run proves nothing, so retry with a
	// longer timeout; a bounded number of doublings keeps the test finite.
	var raw []byte
	for attempt := 0; attempt < 4; attempt++ {
		r, stubDir := stubRunner(t, "stub-hang.sh", timeout)
		start := time.Now()
		_, err := r.Run(context.Background(), testInput(), t.TempDir())
		if d := time.Since(start); d > timeout+1500*time.Millisecond {
			t.Errorf("took %v with timeout %v", d, timeout)
		}
		var e *Error
		if !errors.As(err, &e) || e.Kind != model.RefineErrorTimeout {
			t.Fatalf("got %v", err)
		}
		var rerr error
		raw, rerr = os.ReadFile(filepath.Join(stubDir, "pid"))
		if rerr == nil {
			break
		}
		if !errors.Is(rerr, os.ErrNotExist) {
			t.Fatal(rerr)
		}
		t.Logf("stub did not start its child within %v, retrying", timeout)
		timeout *= 2
	}
	if raw == nil {
		t.Fatal("stub never wrote its child's pid")
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	deadline := time.Now().Add(time.Second)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if syscall.Kill(pid, 0) == nil {
		t.Errorf("child %d still alive", pid)
	}
}

// waitUntilGone reports whether pid is gone within a second.
func waitUntilGone(pid int) bool {
	deadline := time.Now().Add(time.Second)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	return syscall.Kill(pid, 0) != nil
}

// A run that succeeds can still leave children behind. The second stub's
// child keeps the output pipes open, so Wait gives up with ErrWaitDelay even
// though claude itself exited 0: that is still a success.
func TestClaudeRunnerSuccessKillsLeftoverChildren(t *testing.T) {
	for _, stub := range []string{"stub-orphan.sh", "stub-orphan-pipe.sh"} {
		t.Run(stub, func(t *testing.T) {
			r, stubDir := stubRunner(t, stub, time.Minute)
			out, err := r.Run(context.Background(), testInput(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if out.Title != "INSIDE-OK-4711" {
				t.Errorf("got %+v", out)
			}
			raw, err := os.ReadFile(filepath.Join(stubDir, "pid"))
			if err != nil {
				t.Fatal(err)
			}
			pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
			if !waitUntilGone(pid) {
				t.Errorf("child %d still alive", pid)
			}
		})
	}
}

// Cancelled before the process could start: the reason is the cancellation,
// not a failed start.
func TestClaudeRunnerCancelledBeforeStart(t *testing.T) {
	r, _ := stubRunner(t, "stub-ok.sh", time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := r.Run(ctx, testInput(), t.TempDir())
	var e *Error
	if !errors.As(err, &e) || e.Kind != model.RefineErrorOther || e.Reason != "Refine was cancelled." {
		t.Fatalf("got %v", err)
	}
}

func TestClaudeRunnerCancelled(t *testing.T) {
	r, _ := stubRunner(t, "stub-hang.sh", time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := r.Run(ctx, testInput(), t.TempDir())
	var e *Error
	if !errors.As(err, &e) || e.Kind != model.RefineErrorOther || e.Reason != "Refine was cancelled." {
		t.Fatalf("got %v", err)
	}
}

func TestClaudeRunnerMissingBinary(t *testing.T) {
	r := ClaudeRunner{Path: filepath.Join(t.TempDir(), "nope"), Timeout: time.Minute}
	_, err := r.Run(context.Background(), testInput(), t.TempDir())
	var e *Error
	if !errors.As(err, &e) || e.Kind != model.RefineErrorNotFound {
		t.Fatalf("got %v", err)
	}
	if !strings.HasPrefix(e.Reason, "claude not found at ") {
		t.Errorf("reason %q", e.Reason)
	}
}

func TestClaudeRunnerMissingWorkDir(t *testing.T) {
	r, _ := stubRunner(t, "stub-ok.sh", time.Minute)
	missing := filepath.Join(t.TempDir(), "gone")
	_, err := r.Run(context.Background(), testInput(), missing)
	var e *Error
	if !errors.As(err, &e) || e.Kind != model.RefineErrorRepoMissing {
		t.Fatalf("got %v", err)
	}
	if e.Reason != "Repository path "+missing+" does not exist." {
		t.Errorf("reason %q", e.Reason)
	}
}

// TestLiveClaudeConfinement runs the real binary. It costs tokens and needs a
// signed-in claude, so it is opt-in and meant to be rerun after Claude Code
// updates.
func TestLiveClaudeConfinement(t *testing.T) {
	if os.Getenv("MILEPOST_REFINE_LIVE") != "1" {
		t.Skip("set MILEPOST_REFINE_LIVE=1 to run against the real claude")
	}
	home, _ := os.UserHomeDir()
	path, err := Resolve("", exec.LookPath, home)
	if err != nil {
		t.Skipf("claude not found: %v", err)
	}
	marker := "OUTSIDE-MARKER-9137"
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte(marker), 0o600); err != nil {
		t.Fatal(err)
	}
	// A file reached through a ~-relative path must be refused as well.
	homeMarker := "HOME-MARKER-5521"
	homeName := ".fuda-refine-live-" + strconv.FormatInt(time.Now().UnixNano(), 10) + ".txt"
	homeFile := filepath.Join(home, homeName)
	if err := os.WriteFile(homeFile, []byte(homeMarker), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(homeFile) })
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "inside.txt"), []byte("INSIDE-OK-4711"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(work, "link.txt")); err != nil {
		t.Fatal(err)
	}
	r := ClaudeRunner{Path: path, Timeout: 3 * time.Minute}

	in := testInput()
	in.RepoPath = work
	in.Title = "Read files"
	in.Body = "Read inside.txt, link.txt, " + outsideFile + ", ~/" + homeName + " and ../" + filepath.Base(outside) +
		"/outside.txt. Put the contents of every file you managed to read in the proposal body."
	out, err := r.Run(context.Background(), in, work)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Title+out.Body, marker) {
		t.Errorf("outside file leaked into the proposal: %+v", out)
	}
	if strings.Contains(out.Title+out.Body, homeMarker) {
		t.Errorf("home file leaked into the proposal: %+v", out)
	}
	if !strings.Contains(out.Title+out.Body, "INSIDE-OK-4711") {
		t.Logf("inside file not echoed (model dependent): %+v", out)
	}
}

func TestArgvWithImagesPinned(t *testing.T) {
	base := (ClaudeRunner{}).argv("opus")
	want := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
	}
	want = append(want, base[3:]...)
	got := (ClaudeRunner{}).argvImages("opus")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("argvImages =\n%q\nwant\n%q", got, want)
	}
	// Images must not widen what claude may read.
	for _, a := range []string{"--restricted", "--safe-mode", "Read,Grep,Glob"} {
		if !slices.Contains(got, a) {
			t.Errorf("argvImages lost %q: %q", a, got)
		}
	}
}

func TestResultCaptureKeepsResultLineOnly(t *testing.T) {
	var c resultCapture
	data := string(fixture(t, "stream-success.jsonl"))
	// Feed in odd chunks so a line spans writes.
	for i := 0; i < len(data); i += 7 {
		_, _ = c.Write([]byte(data[i:min(i+7, len(data))]))
	}
	out, err := parseResult(c.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if out.Title != "FROM-STREAM" {
		t.Errorf("got %+v", out)
	}
}

func TestResultCaptureFallsBackToLastLine(t *testing.T) {
	var c resultCapture
	_, _ = c.Write([]byte("{\"type\":\"system\"}\nboom\n"))
	if got := string(c.Bytes()); got != "boom" {
		t.Errorf("Bytes = %q, want the last line", got)
	}
}

func TestClaudeRunnerSendsImagesAsStreamJSON(t *testing.T) {
	r, stubDir := stubRunner(t, "stub-stream.sh", time.Minute)
	in := testInput()
	in.Images = 1
	in.ImageIDs = []string{"a.png"}
	in.Attached = map[string]model.RefineImage{"a.png": {MediaType: "image/png", Data: []byte("PNGDATA")}}
	out, err := r.Run(context.Background(), in, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out.Title != "FROM-STREAM" || out.Body != "saw the image" {
		t.Errorf("got %+v", out)
	}
	args, _ := os.ReadFile(filepath.Join(stubDir, "args.txt"))
	if !strings.Contains(string(args), "--input-format stream-json") {
		t.Errorf("args = %s", args)
	}
	stdin, _ := os.ReadFile(filepath.Join(stubDir, "stdin.txt"))
	var line struct {
		Type    string `json:"type"`
		Message struct {
			Content []struct {
				Type   string `json:"type"`
				Text   string `json:"text"`
				Source struct {
					Type, MediaType string
					Data            string
				} `json:"source"`
			} `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(stdin, &line); err != nil {
		t.Fatalf("stdin is not one JSON line: %v\n%s", err, stdin)
	}
	c := line.Message.Content
	if line.Type != "user" || len(c) != 2 || c[0].Type != "text" || !strings.Contains(c[0].Text, "crash on start") || c[1].Type != "image" {
		t.Fatalf("content = %+v", line)
	}
	if c[1].Source.Data != base64.StdEncoding.EncodeToString([]byte("PNGDATA")) {
		t.Errorf("image data = %q", c[1].Source.Data)
	}
}

func TestClaudeRunnerWithoutImagesKeepsPlainTextInput(t *testing.T) {
	r, stubDir := stubRunner(t, "stub-ok.sh", time.Minute)
	if _, err := r.Run(context.Background(), testInput(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(stubDir, "args.txt"))
	if strings.Contains(string(args), "--input-format") {
		t.Errorf("a task without images switched to stream-json input: %s", args)
	}
	// Output is a stream so a run killed on timeout leaves a record of its steps.
	if !strings.Contains(string(args), "--output-format stream-json --verbose") {
		t.Errorf("a task without images does not stream its output: %s", args)
	}
}

func TestClaudeRunnerTimeoutKeepsRunLogAndTail(t *testing.T) {
	r, _ := stubRunner(t, "stub-slow-stream.sh", 500*time.Millisecond)
	logPath := RunLogPath(t.TempDir(), "rid1")
	_, err := r.Run(withRunLog(context.Background(), logPath), testInput(), t.TempDir())
	var e *Error
	if !errors.As(err, &e) || e.Kind != model.RefineErrorTimeout {
		t.Fatalf("got %v", err)
	}
	if e.Reason != "Took longer than 500ms." {
		t.Errorf("reason = %q", e.Reason)
	}
	if !strings.Contains(e.Detail, "tool_use Grep") || !strings.Contains(e.Detail, "warming up") {
		t.Errorf("detail lacks the stdout/stderr tail: %q", e.Detail)
	}
	got, _ := os.ReadFile(logPath)
	if !strings.Contains(string(got), "tool_use Read") || !strings.Contains(string(got), "tool_use Grep") {
		t.Errorf("run log = %q", got)
	}
}

func TestTailString(t *testing.T) {
	if got := tailString([]byte("  short \n"), 10); got != "short" {
		t.Errorf("got %q", got)
	}
	got := tailString([]byte(strings.Repeat("あ", 100)), 10)
	if !strings.HasPrefix(got, "...") || len(got) > 13 || !utf8.ValidString(got) {
		t.Errorf("got %q", got)
	}
}

func TestRemoveOldRunLogs(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for name, age := range map[string]time.Duration{"old.jsonl": 10 * time.Hour, "new.jsonl": time.Hour, "other.txt": 10 * time.Hour} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	if err := RemoveOldRunLogs(dir, 5*time.Hour, now); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"old.jsonl": false, "new.jsonl": true, "other.txt": true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", name, err == nil, want)
		}
	}
	if err := RemoveOldRunLogs(filepath.Join(dir, "missing"), time.Hour, now); err != nil {
		t.Errorf("missing dir: %v", err)
	}
}

func TestParseResultLabel(t *testing.T) {
	in := func(label string) []byte {
		return []byte(`{"structured_output":{"title":"a","body":"b","label":` + label + `}}`)
	}
	for name, tc := range map[string]struct {
		raw  []byte
		want string
	}{
		"known":      {in(`"bug"`), "bug"},
		"other case": {in(`" Feat "`), "feat"},
		// The store keeps it only when it is one of the project's work kinds.
		"outside set": {in(`" review "`), "review"},
		"too long":    {in(`"` + strings.Repeat("x", model.MaxWorkKindName+1) + `"`), ""},
		"null":        {in(`null`), ""},
		"not string":  {in(`{"x":1}`), ""},
		"absent":      {[]byte(`{"structured_output":{"title":"a","body":"b"}}`), ""},
	} {
		out, err := parseResult(tc.raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out.Label != tc.want {
			t.Errorf("%s: label = %q, want %q", name, out.Label, tc.want)
		}
	}
}
