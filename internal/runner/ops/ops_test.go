package ops

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
)

// script writes a stub CLI and returns its path.
func script(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil { //nolint:gosec // a program has to be executable
		t.Fatal(err)
	}
	return p
}

// machine returns a Runner that finds the given programs.
func machine(t *testing.T, paths map[string]string) *Runner {
	t.Helper()
	return &Runner{
		Detector: binaries.New(func(name string) (string, error) {
			if p := paths[name]; p != "" {
				return p, nil
			}
			return "", errors.New(name + " not found")
		}, binaries.ExecVersion),
		Find:  func(name string) string { return paths[name] },
		Repos: runner.Local{},
	}
}

func run[T any](t *testing.T, r *Runner, kind string, payload any) (T, error) {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	raw, err := r.Run(context.Background(), model.RunnerClaimedJob{Kind: kind, Payload: b}, io.Discard, nil)
	if err == nil {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
	}
	return out, err
}

func isTrue(b *bool) bool  { return b != nil && *b }
func isFalse(b *bool) bool { return b != nil && !*b }

func TestProbeVersions(t *testing.T) {
	r := machine(t, map[string]string{
		"claude": script(t, "claude", `case "$1" in --version) echo "2.0.0 (Claude Code)";; auth) echo '{"loggedIn": false}'; exit 1;; esac`),
		"git":    script(t, "git", `echo "git version 2.50.0"; echo more`),
		"gh":     script(t, "gh", `case "$1" in --version) echo "gh version 2.80.0";; auth) echo gho_verysecret;; esac`),
	})
	raw, err := r.Run(context.Background(), model.RunnerClaimedJob{Kind: model.RunnerJobProbeVersions}, io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "verysecret") || strings.Contains(string(raw), os.TempDir()) {
		t.Errorf("the result holds a token or a path: %s", raw)
	}
	var got model.RunnerCapabilities
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if c := got.Tools["claude"]; !c.Found || !strings.Contains(c.Version, "2.0.0") || !isFalse(c.SignedIn) {
		t.Errorf("claude = %+v", c)
	}
	if c := got.Tools["codex"]; c.Found || c.SignedIn != nil {
		t.Errorf("codex = %+v", c)
	}
	if c := got.Tools["git"]; c.Version != "git version 2.50.0" || c.SignedIn != nil {
		t.Errorf("git = %+v", c)
	}
	if c := got.Tools["gh"]; c.Version != "gh version 2.80.0" || !isTrue(c.SignedIn) {
		t.Errorf("gh = %+v", c)
	}
	if !r.Capabilities().Has("gh") {
		t.Error("the probe did not update the capabilities")
	}
}

func TestSignInChecks(t *testing.T) {
	for name, tc := range map[string]struct {
		claude string
		want   func(*bool) bool
	}{
		"json wins over the exit code": {`echo '{"loggedIn": true}'; exit 3`, isTrue},
		"exit code without json":       {`echo signed in`, isTrue},
		"failure without json":         {`exit 1`, isFalse},
	} {
		r := machine(t, map[string]string{"claude": script(t, "claude", tc.claude)})
		r.Refresh(context.Background())
		if got := r.Capabilities().Tools["claude"].SignedIn; !tc.want(got) {
			t.Errorf("%s: %v", name, got)
		}
	}
	r := machine(t, map[string]string{"gh": script(t, "gh", `[ "$1" = --version ] || touch "$0.asked"`)})
	r.SkipSignIn = true
	r.Refresh(context.Background())
	if r.Capabilities().Tools["gh"].SignedIn != nil {
		t.Error("the sign-in was looked at")
	}
	if _, err := os.Stat(r.Find("gh") + ".asked"); err == nil {
		t.Error("gh was asked for its token")
	}
}

func TestRefreshCutOffKeepsWhatWasKnown(t *testing.T) {
	r := machine(t, map[string]string{"git": script(t, "git", "echo git version 1")})
	r.Refresh(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.Refresh(ctx)
	if got := r.Capabilities().Tools["git"].Version; got != "git version 1" {
		t.Errorf("version = %q", got)
	}
}

func TestRepoCheck(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"remote", "add", "origin", "git@github.com:o/a.git"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command(git, append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil { //nolint:gosec // fixed arguments
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	r := machine(t, map[string]string{"git": git})
	check := func(r *Runner, path string) model.RunnerPathCheck {
		t.Helper()
		out, err := run[model.RunnerPathCheck](t, r, model.RunnerJobRepoCheck, model.RunnerRepoCheckPayload{Path: path})
		if err != nil || out.Path != path || out.CheckedAt.IsZero() {
			t.Fatalf("%s: %+v, %v", path, out, err)
		}
		return out
	}
	if got := check(r, dir); !got.OK || got.OriginURL != "https://github.com/o/a" || got.MainBranch != "main" {
		t.Errorf("repository: %+v", got)
	}
	if got := check(r, filepath.Join(dir, "missing")); got.OK || got.Error == "" {
		t.Errorf("missing path: %+v", got)
	}
	if got := check(r, t.TempDir()); got.OK || !strings.Contains(got.Error, "not a git repository") {
		t.Errorf("no repository: %+v", got)
	}
	if got := check(machine(t, nil), dir); got.OK || !strings.Contains(got.Error, "git was not found") {
		t.Errorf("without git: %+v", got)
	}
}

func TestCodexModels(t *testing.T) {
	codex := script(t, "codex", `[ "$1 $2" = "debug models" ] || exit 0
echo '{"models":[{"slug":"a","display_name":"A","visibility":"list"},{"slug":"b","visibility":"list"},{"slug":"c","visibility":"hide"}]}'`)
	r := machine(t, map[string]string{"codex": codex})
	r.Detector.Detect(context.Background())
	got, err := run[model.RunnerCodexModels](t, r, model.RunnerJobProbeCodexModels, nil)
	if err != nil || len(got.Models) != 2 || got.Models[0] != (model.RunnerCodexModel{ID: "a", Name: "A"}) || got.Models[1].Name != "b" {
		t.Errorf("%+v, %v", got, err)
	}
	if _, err := run[model.RunnerCodexModels](t, machine(t, nil), model.RunnerJobProbeCodexModels, nil); err == nil {
		t.Error("no error without codex")
	}
}

func TestUsageAndUnknownKind(t *testing.T) {
	r := machine(t, nil)
	r.Usage = func(_ context.Context, backend string) (json.RawMessage, error) {
		return json.RawMessage(`"` + backend + `"`), nil
	}
	if got, err := run[string](t, r, model.RunnerJobProbeUsage, model.RunnerProbeUsagePayload{Backend: "codex"}); err != nil || got != "codex" {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := run[string](t, r, "shell.run", map[string]string{"command": "true"}); err == nil || !strings.Contains(err.Error(), "does not know") {
		t.Errorf("unknown kind: %v", err)
	}
	if _, err := r.Run(context.Background(), model.RunnerClaimedJob{Kind: model.RunnerJobRepoCheck, Payload: json.RawMessage(`[`)}, io.Discard, nil); err == nil {
		t.Error("a broken payload was accepted")
	}
}

func TestCanceledJobStopsItsProgram(t *testing.T) {
	codex := script(t, "codex", `[ "$1" = debug ] || exit 0; sleep 60 & wait`)
	r := machine(t, map[string]string{"codex": codex})
	r.Detector.Detect(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := r.Run(ctx, model.RunnerClaimedJob{Kind: model.RunnerJobProbeCodexModels}, io.Discard, nil); err == nil {
		t.Error("no error")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
}

// TestSessionWork: what an agent session needs is done by its own executor.
func TestSessionWork(t *testing.T) {
	t.Parallel()
	r := machine(t, nil)
	r.Agent = &agent.RemoteExecutor{Repos: runner.Local{}}
	type reply struct{ Error *struct{ Message string } }
	got, err := run[reply](t, r, model.RunnerJobGitReadDir, map[string]string{"path": "/none"})
	if err != nil || got.Error == nil || !strings.Contains(got.Error.Message, "/none") {
		t.Fatalf("got %+v, %v", got, err)
	}
	// Only `milepost runner run` sets up the hosts.
	if got, err = run[reply](t, r, model.RunnerJobSessionHosts, struct{}{}); err != nil || got.Error == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
}
