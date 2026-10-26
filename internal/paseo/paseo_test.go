package paseo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// stub writes a #!/bin/sh script that appends its argv (one entry per line,
// each call closed by a "--call--" line) to the returned args file, then runs
// body. Prompts in these tests are single-line so one line is one argv entry.
func stub(t *testing.T, body string) (bin, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '" + argsFile + "'\necho --call-- >> '" + argsFile + "'\n" + body + "\n"
	bin = filepath.Join(dir, "paseo")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil { //nolint:gosec // test stub must be executable
		t.Fatal(err)
	}
	return bin, argsFile
}

// calls returns the recorded invocations, one argv slice per call.
func calls(t *testing.T, argsFile string) [][]string {
	t.Helper()
	data, err := os.ReadFile(argsFile) //nolint:gosec // test path
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatal(err)
	}
	var out [][]string
	var cur []string
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if line == "--call--" {
			out = append(out, cur)
			cur = nil
			continue
		}
		cur = append(cur, line)
	}
	return out
}

const providersStub = `
case "$1 $2" in
"provider ls") cat <<'JSON'
[{"provider":"claude","label":"Claude","status":"available","enabled":"Enabled","defaultMode":"auto","modes":"a, b"},
 {"provider":"codex","label":"Codex","status":"unavailable","enabled":"Enabled","defaultMode":"x","modes":""}]
JSON
;;
"provider models") cat <<'JSON'
[{"model":"Opus 5.5","id":"claude-opus-5-5","description":"d","thinkingOptionIds":["low","medium","high"],"defaultThinkingOptionId":"medium","thinkingOptions":"low, medium, high"},
 {"model":"Haiku","id":"claude-haiku","description":"d"}]
JSON
;;
esac`

func TestProvidersKeepsAvailableAndMapsModels(t *testing.T) {
	bin, argsFile := stub(t, providersStub)
	got, err := NewCLI(bin).Providers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Provider{{
		ID: "claude", Label: "Claude", DefaultMode: "auto", Modes: []Mode{},
		Models: []Model{
			{ID: "claude-opus-5-5", Label: "Opus 5.5", Thinking: []string{"low", "medium", "high"}, DefaultThinking: "medium"},
			{ID: "claude-haiku", Label: "Haiku", Thinking: []string{}},
		},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v\nwant %#v", got, want)
	}
	wantCalls := [][]string{
		{"provider", "ls", "--json"},
		{"provider", "models", "claude", "--json"},
		{"ls", "-g", "--json"},
	}
	if c := calls(t, argsFile); !reflect.DeepEqual(c, wantCalls) {
		t.Errorf("calls = %v, want %v", c, wantCalls)
	}
}

func TestProvidersNoModelsIsEmptySlice(t *testing.T) {
	bin, _ := stub(t, `
case "$1 $2" in
"provider ls") echo '[{"provider":"claude","label":"Claude","status":"available"}]' ;;
"provider models") echo '[]' ;;
esac`)
	got, err := NewCLI(bin).Providers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Models == nil || len(got[0].Models) != 0 {
		t.Errorf("got %#v", got)
	}
}

func TestRunPassesArgsVerbatim(t *testing.T) {
	fixStartID(t, "01START")
	bin, argsFile := stub(t, runOutput)
	_, err := NewCLI(bin).Run(context.Background(), RunInput{
		Cwd:    "/repo",
		Title:  "-rf title",
		Prompt: "-rf; $(echo x)",
		Labels: map[string]string{"zeta": "2", "fuda_task": "FUDA-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"run", "--no-wait", "--json", "--cwd", "/repo", "--new-workspace", "worktree",
		"--title=-rf title",
		"--label", "fuda_start=01START", "--label", "fuda_task=FUDA-1", "--label", "zeta=2",
		"--", "-rf; $(echo x)",
	}
	got := calls(t, argsFile)
	if len(got) != 1 {
		t.Fatalf("calls = %v", got)
	}
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("argv = %q\nwant   %q", got[0], want)
	}
}

func TestRunOptionalFlags(t *testing.T) {
	fixStartID(t, "01START")
	bin, argsFile := stub(t, runOutput)
	_, err := NewCLI(bin).Run(context.Background(), RunInput{
		Cwd: "/repo", Title: "T", Prompt: "p",
		Provider: "claude", Model: "m", Thinking: "high", Mode: "plan",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"run", "--no-wait", "--json", "--cwd", "/repo", "--new-workspace", "worktree",
		"--title=T",
		"--label", "fuda_start=01START",
		"--provider", "claude", "--model", "m", "--thinking", "high", "--mode", "plan",
		"--", "p",
	}
	if got := calls(t, argsFile); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("argv = %q\nwant   %q", got, want)
	}
}

// runOutput is what Paseo 0.13.0 prints for `paseo run --no-wait --json`
// (toRunResult in @getpaseo/cli dist/commands/agent/run.js).
const runOutput = `cat <<'JSON'
{
  "agentId": "abc",
  "status": "running",
  "provider": "claude",
  "cwd": "/Users/me/.paseo/worktrees/0xtt5ux1/married-hyena",
  "title": "FUDA-1 Fix it"
}
JSON`

func TestRunReturnsAgentID(t *testing.T) {
	bin, argsFile := stub(t, runOutput)
	id, err := NewCLI(bin).Run(context.Background(), RunInput{Cwd: "/r", Title: "t", Prompt: "p"})
	if err != nil || id != "abc" {
		t.Errorf("got %q, %v", id, err)
	}
	if got := calls(t, argsFile); len(got) != 1 {
		t.Errorf("calls = %v, want only the run", got)
	}
}

func TestRunWithoutAgentIDIsError(t *testing.T) {
	bin, _ := stub(t, `case "$1" in ls) echo '[]' ;; *) echo '{"ok":true}' ;; esac`)
	_, err := NewCLI(bin).Run(context.Background(), RunInput{Cwd: "/r", Title: "t", Prompt: "p"})
	var pe *Error
	if !errors.As(err, &pe) || pe.Message != wantUnconfirmed+" (paseo run returned no agent id)" {
		t.Errorf("err = %v", err)
	}
}

const wantUnconfirmed = "Paseo may have started the agent, but fuda could not confirm it. Check Paseo before trying again."

func TestRunTimeoutIsUnconfirmed(t *testing.T) {
	old := runTimeout
	runTimeout = 200 * time.Millisecond
	t.Cleanup(func() { runTimeout = old })
	bin, _ := stub(t, `sleep 5`)
	_, err := NewCLI(bin).Run(context.Background(), RunInput{Cwd: "/r", Title: "t", Prompt: "p"})
	var pe *Error
	if !errors.As(err, &pe) || pe.Message != wantUnconfirmed+" (paseo run timed out)" {
		t.Errorf("err = %v", err)
	}
}

func TestRunSucceedsWhenDescendantHoldsStdout(t *testing.T) {
	old := killGrace
	killGrace = 300 * time.Millisecond
	t.Cleanup(func() { killGrace = old })
	// The real paseo is a sh wrapper whose helper process can outlive it and
	// keep the pipes open after the JSON was printed.
	bin, _ := stub(t, runOutput+"\n(sleep 2 &)")
	id, err := NewCLI(bin).Run(context.Background(), RunInput{Cwd: "/r", Title: "t", Prompt: "p"})
	if err != nil || id != "abc" {
		t.Errorf("got %q, %v", id, err)
	}
}

func TestRunJSONErrorIsError(t *testing.T) {
	bin, _ := stub(t, `echo '{"error":{"code":"X","message":"daemon down"}}'; exit 1`)
	_, err := NewCLI(bin).Run(context.Background(), RunInput{Cwd: "/r", Title: "t", Prompt: "p"})
	var pe *Error
	if !errors.As(err, &pe) || pe.Message != "daemon down" {
		t.Errorf("err = %v", err)
	}
}

func TestJSONErrorWithExitZeroIsError(t *testing.T) {
	bin, _ := stub(t, `echo '{"error":{"code":"X","message":"odd"}}'`)
	_, err := NewCLI(bin).Run(context.Background(), RunInput{Cwd: "/r", Title: "t", Prompt: "p"})
	var pe *Error
	if !errors.As(err, &pe) || pe.Message != "odd" {
		t.Errorf("err = %v", err)
	}
}

func TestNonZeroExitUsesStderr(t *testing.T) {
	bin, _ := stub(t, `echo 'boom' >&2; exit 3`)
	err := NewCLI(bin).Open(context.Background(), "abc")
	var pe *Error
	if !errors.As(err, &pe) || pe.Message != "boom" {
		t.Errorf("err = %v", err)
	}
}

func TestProvidersFailureIsError(t *testing.T) {
	bin, _ := stub(t, `echo '{"error":{"code":"DAEMON_STATE_READ_FAILED","message":"Cannot connect to daemon"}}'; exit 1`)
	_, err := NewCLI(bin).Providers(context.Background())
	var pe *Error
	if !errors.As(err, &pe) || pe.Message != "Cannot connect to daemon" {
		t.Errorf("err = %v", err)
	}
}

func TestMissingBinaryIsError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope")
	err := NewCLI(missing).Open(context.Background(), "abc")
	var pe *Error
	if !errors.As(err, &pe) || !strings.Contains(pe.Message, missing) {
		t.Errorf("err = %v", err)
	}
}

func TestEnsureProjectCreatesOnlyWhenMissing(t *testing.T) {
	bin, argsFile := stub(t, `
case "$1 $2" in
"project ls") echo '[{"projectId":"prj_x","name":"a","kind":"git","path":"/a"}]' ;;
esac`)
	cli := NewCLI(bin)
	if err := cli.EnsureProject(context.Background(), "/a"); err != nil {
		t.Fatal(err)
	}
	if got := calls(t, argsFile); !reflect.DeepEqual(got, [][]string{{"project", "ls", "--json"}}) {
		t.Errorf("existing project: calls = %v", got)
	}
	if err := cli.EnsureProject(context.Background(), "/b"); err != nil {
		t.Fatal(err)
	}
	got := calls(t, argsFile)
	if len(got) != 3 || !reflect.DeepEqual(got[2], []string{"project", "create", "/b"}) {
		t.Errorf("missing project: calls = %v", got)
	}
}

func TestOpenCallsAgentOpen(t *testing.T) {
	bin, argsFile := stub(t, `exit 0`)
	if err := NewCLI(bin).Open(context.Background(), "abc"); err != nil {
		t.Fatal(err)
	}
	if got := calls(t, argsFile); !reflect.DeepEqual(got, [][]string{{"agent", "open", "abc"}}) {
		t.Errorf("calls = %v", got)
	}
}

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	configured := filepath.Join(dir, "my-paseo")
	app := filepath.Join(dir, "Paseo.app-paseo")
	for _, p := range []string{configured, app} {
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // test stub
			t.Fatal(err)
		}
	}
	onPath := func(string) (string, error) { return "/usr/bin/paseo", nil }
	notOnPath := func(string) (string, error) { return "", errors.New("not found") }

	tests := []struct {
		name       string
		configured string
		lookPath   func(string) (string, error)
		appPath    string
		want       string
		wantErr    string
	}{
		{"configured wins", configured, onPath, app, configured, ""},
		{"configured missing", filepath.Join(dir, "typo"), onPath, app, "", "typo"},
		{"PATH", "", onPath, app, "/usr/bin/paseo", ""},
		{"app fallback", "", notOnPath, app, app, ""},
		{"nothing found", "", notOnPath, filepath.Join(dir, "absent"), "", "Paseo CLI not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := appPath
			appPath = tt.appPath
			t.Cleanup(func() { appPath = old })
			got, err := Resolve(tt.configured, tt.lookPath)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				if tt.wantErr == "Paseo CLI not found" && !strings.HasPrefix(err.Error(), tt.wantErr) {
					t.Errorf("err %q must start with %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func fixStartID(t *testing.T, id string) {
	t.Helper()
	old := newStartID
	newStartID = func() string { return id }
	t.Cleanup(func() { newStartID = old })
}

func TestRunFindsAgentByStartLabel(t *testing.T) {
	fixStartID(t, "01START")
	// The ls entry is what Paseo 0.13.0 prints for `paseo ls -g --label ... --json`.
	bin, argsFile := stub(t, `case "$1" in
ls) cat <<'JSON'
[{"id":"found-1","shortId":"found-1","name":"FUDA-1 Fix it","provider":"claude/claude-opus-5-5","thinking":"medium","status":"running","cwd":"~/.paseo/worktrees/0xtt5ux1/married-hyena","created":"1 minutes ago"}]
JSON
;;
*) echo '{"ok":true}' ;;
esac`)
	id, err := NewCLI(bin).Run(context.Background(), RunInput{Cwd: "/r", Title: "t", Prompt: "p"})
	if err != nil || id != "found-1" {
		t.Fatalf("got %q, %v", id, err)
	}
	got := calls(t, argsFile)
	want := []string{"ls", "-g", "--label", "fuda_start=01START", "--json"}
	if len(got) != 2 || !reflect.DeepEqual(got[1], want) {
		t.Errorf("calls = %v, want second %q", got, want)
	}
}

func TestRunStartLabelLookupNeedsExactlyOne(t *testing.T) {
	for name, out := range map[string]string{"none": `[]`, "two": `[{"id":"a"},{"id":"b"}]`} {
		t.Run(name, func(t *testing.T) {
			bin, _ := stub(t, `case "$1" in ls) echo '`+out+`' ;; *) echo '{"ok":true}' ;; esac`)
			_, err := NewCLI(bin).Run(context.Background(), RunInput{Cwd: "/r", Title: "t", Prompt: "p"})
			var pe *Error
			if !errors.As(err, &pe) || pe.Message != wantUnconfirmed+" (paseo run returned no agent id)" {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestRunGeneratesDistinctStartLabels(t *testing.T) {
	a, b := newStartID(), newStartID()
	if a == "" || a == b {
		t.Errorf("ids %q %q", a, b)
	}
}

func TestChildEnvironmentDropsCallerAgent(t *testing.T) {
	t.Setenv("PASEO_AGENT_ID", "parent")
	t.Setenv("PASEO_AGENT_CWD", "/parent")
	t.Setenv("PASEO_HOME", "/home/paseo")
	dir := t.TempDir()
	envFile := filepath.Join(dir, "env.txt")
	bin, _ := stub(t, `env > '`+envFile+`'`)
	if err := NewCLI(bin).Open(context.Background(), "abc"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(envFile) //nolint:gosec // test path
	if err != nil {
		t.Fatal(err)
	}
	env := string(data)
	if strings.Contains(env, "PASEO_AGENT_ID") || strings.Contains(env, "PASEO_AGENT_CWD") {
		t.Errorf("caller agent variables leaked:\n%s", env)
	}
	if !strings.Contains(env, "PASEO_HOME=/home/paseo") {
		t.Errorf("PASEO_HOME missing:\n%s", env)
	}
}

const renameStub = `
case "$1" in
inspect) echo '{"Id":"agent-1","Cwd":"/abs/wt"}' ;;
workspace)
  case "$2" in
  ls) echo '[{"workspaceId":"wks_a","cwd":"/abs/other"},{"workspaceId":"wks_b","cwd":"/abs/wt"}]' ;;
  esac ;;
esac`

func TestRenameWorkspace(t *testing.T) {
	bin, argsFile := stub(t, renameStub)
	if err := NewCLI(bin).RenameWorkspace(context.Background(), "agent-1", "FUDA-1 Fix it"); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"inspect", "agent-1", "--json"},
		{"workspace", "ls", "--json"},
		{"workspace", "rename", "wks_b", "FUDA-1 Fix it"},
	}
	if got := calls(t, argsFile); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

func TestRenameWorkspaceNoMatch(t *testing.T) {
	bin, argsFile := stub(t, `
case "$1" in
inspect) echo '{"Cwd":"/abs/none"}' ;;
workspace) echo '[{"workspaceId":"wks_a","cwd":"/abs/other"}]' ;;
esac`)
	if err := NewCLI(bin).RenameWorkspace(context.Background(), "agent-1", "T"); err == nil {
		t.Fatal("want error")
	}
	for _, c := range calls(t, argsFile) {
		if len(c) > 1 && c[1] == "rename" {
			t.Errorf("rename must not run: %v", c)
		}
	}
}

func TestProvidersFillModesFromNewestAgent(t *testing.T) {
	bin, argsFile := stub(t, providersStub+`
case "$1" in
ls) cat <<'JSON'
[{"id":"c-old","provider":"claude/claude-opus-5-5","created":"3 days ago"},
 {"id":"x-1","provider":"codex/gpt","created":"1 minutes ago"},
 {"id":"c-new","provider":"claude/claude-haiku","created":"2 hours ago"}]
JSON
;;
inspect) echo '{"Id":"c-new","AvailableModes":[{"id":"plan","label":"Plan Mode"},{"id":"auto","label":"Auto mode"}]}' ;;
esac`)
	got, err := NewCLI(bin).Providers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Mode{{ID: "plan", Label: "Plan Mode"}, {ID: "auto", Label: "Auto mode"}}
	if len(got) != 1 || !reflect.DeepEqual(got[0].Modes, want) {
		t.Fatalf("got %#v", got)
	}
	found := false
	for _, c := range calls(t, argsFile) {
		if len(c) > 0 && c[0] == "inspect" {
			found = true
			if !reflect.DeepEqual(c, []string{"inspect", "c-new", "--json"}) {
				t.Errorf("inspect call = %v", c)
			}
		}
	}
	if !found {
		t.Error("inspect not called")
	}
}

func TestProvidersWithoutAgentHaveEmptyModes(t *testing.T) {
	bin, _ := stub(t, providersStub+`
case "$1" in ls) echo '[]' ;; esac`)
	got, err := NewCLI(bin).Providers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Modes == nil || len(got[0].Modes) != 0 {
		t.Errorf("got %#v", got)
	}
}
