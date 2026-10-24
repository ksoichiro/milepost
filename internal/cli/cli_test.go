package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/server"
	"github.com/ksoichiro/fuda/internal/store"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test"}))
	t.Cleanup(func() {
		ts.Close()
		_ = st.Close()
	})
	return ts
}

// runCLI runs the fuda command against srv and returns its stdout.
func runCLI(t *testing.T, srv *httptest.Server, args ...string) (string, error) {
	t.Helper()
	out, _, err := runCLIErr(t, srv, args...)
	return out, err
}

// runCLIErr is runCLI that also returns what was written to stderr.
func runCLIErr(t *testing.T, srv *httptest.Server, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	// Keep the developer's real config and environment out of the test.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"FUDA_URL", "FUDA_ACTOR", "FUDA_TOKEN", "FUDA_LISTEN", "FUDA_DATA_DIR"} {
		t.Setenv(k, "")
	}
	cmd := NewRootCmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	full := append([]string{"--url", srv.URL, "--actor", "test"}, args...)
	cmd.SetArgs(full)
	err = execute(cmd)
	return out.String(), errOut.String(), err
}

func mustRun(t *testing.T, srv *httptest.Server, args ...string) string {
	t.Helper()
	out, err := runCLI(t, srv, args...)
	if err != nil {
		t.Fatalf("fuda %v: %v", args, err)
	}
	return out
}

func TestProjectCreateAndList(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	out := mustRun(t, srv, "project", "list")
	if !strings.Contains(out, "PREFIX") || !strings.Contains(out, "MOD") || !strings.Contains(out, "Module") {
		t.Errorf("list output = %q", out)
	}
	show := mustRun(t, srv, "project", "show", "MOD")
	if !strings.Contains(show, "Module") || !strings.Contains(show, "Task types") || !strings.Contains(show, "Statuses") {
		t.Errorf("show output = %q", show)
	}
	mustRun(t, srv, "project", "update", "MOD", "--archive")
	if out := mustRun(t, srv, "project", "list"); strings.Contains(out, "Module") {
		t.Errorf("archived project listed: %q", out)
	}
	if out := mustRun(t, srv, "project", "list", "--all"); !strings.Contains(out, "yes") {
		t.Errorf("--all output = %q", out)
	}
}

func TestTaskCreateShowUpdate(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	out := mustRun(t, srv, "task", "create", "-p", "MOD", "日本語のタイトル", "--body", "hello body")
	if !strings.Contains(out, "MOD-1") {
		t.Fatalf("create output = %q", out)
	}
	mustRun(t, srv, "task", "update", "MOD-1", "--status", "Done", "--priority", "P1")
	mustRun(t, srv, "task", "update", "MOD-1", "--priority", "P1") // idempotent
	show := mustRun(t, srv, "task", "show", "MOD-1")
	for _, want := range []string{"MOD-1  日本語のタイトル", "Done", "P1", "  hello body"} {
		if !strings.Contains(show, want) {
			t.Errorf("show missing %q in:\n%s", want, show)
		}
	}
	if !strings.Contains(show, "test") {
		t.Errorf("show should include the actor in activity:\n%s", show)
	}
	mustRun(t, srv, "task", "update", "MOD-1", "--no-priority")
}

func TestTaskListJSON(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")
	out := mustRun(t, srv, "--json", "task", "list", "-p", "MOD")
	var page model.Page[model.Task]
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatalf("unmarshal %q: %v", out, err)
	}
	if len(page.Items) != 1 || page.Items[0].DisplayID != "MOD-1" {
		t.Errorf("items = %+v", page.Items)
	}
	table := mustRun(t, srv, "task", "list", "-p", "MOD")
	if !strings.Contains(table, "MOD-1") || !strings.Contains(table, "TITLE") {
		t.Errorf("table = %q", table)
	}
}

func TestTaskMoveTop(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")
	mustRun(t, srv, "task", "create", "-p", "MOD", "two")
	mustRun(t, srv, "task", "move", "MOD-2", "--top")
	var page model.Page[model.Task]
	out := mustRun(t, srv, "--json", "task", "list", "-p", "MOD")
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Items[0].DisplayID != "MOD-2" {
		t.Errorf("order = %+v", page.Items)
	}
	if _, err := runCLI(t, srv, "task", "move", "MOD-2"); err == nil {
		t.Error("move without position should fail")
	}
}

func TestServerStatus(t *testing.T) {
	srv := newTestServer(t)
	out := mustRun(t, srv, "server", "status")
	if want := "ok test at " + srv.URL; strings.TrimSpace(out) != want {
		t.Errorf("status = %q, want %q", out, want)
	}
}

func TestServerStatusDown(t *testing.T) {
	srv := newTestServer(t)
	url := srv.URL
	srv.Close()
	_, stderr, err := runCLIErr(t, srv, "server", "status")
	if err == nil || !strings.Contains(err.Error(), url) {
		t.Fatalf("err = %v, want mention of %s", err, url)
	}
	if !strings.HasPrefix(stderr, "error: ") || !strings.Contains(stderr, url) {
		t.Errorf("stderr = %q, want error: prefix and %s", stderr, url)
	}
}

func TestTaskDeleteRequiresYes(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")
	_, err := runCLI(t, srv, "task", "delete", "MOD-1")
	if err == nil || !strings.Contains(err.Error(), "refusing to delete without --yes") {
		t.Fatalf("err = %v", err)
	}
	if out := mustRun(t, srv, "task", "list", "-p", "MOD"); !strings.Contains(out, "MOD-1") {
		t.Errorf("task was deleted: %q", out)
	}
	mustRun(t, srv, "task", "delete", "MOD-1", "--yes")
	if out := mustRun(t, srv, "task", "list", "-p", "MOD", "--all"); strings.Contains(out, "MOD-1") {
		t.Errorf("task still listed: %q", out)
	}
}

func TestDisplayWidth(t *testing.T) {
	if got := displayWidth("abc"); got != 3 {
		t.Errorf("ascii = %d", got)
	}
	if got := displayWidth("日本語"); got != 6 {
		t.Errorf("cjk = %d", got)
	}
	var b bytes.Buffer
	printTable(&b, []string{"A", "B"}, [][]string{{"日本", "x"}, {"ab", "y"}})
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %q", lines)
	}
	col := func(l, cell string) int { return displayWidth(l[:strings.Index(l, cell)]) }
	if col(lines[1], "x") != col(lines[2], "y") || col(lines[0], "B") != col(lines[1], "x") {
		t.Errorf("misaligned:\n%s", b.String())
	}
}

func TestAPIErrorFormat(t *testing.T) {
	srv := newTestServer(t)
	_, err := runCLI(t, srv, "project", "show", "NOPE")
	if err == nil {
		t.Fatal("expected error")
	}
	if got := formatError(err); !strings.HasPrefix(got, "error: ") || !strings.Contains(got, "(HTTP 404)") {
		t.Errorf("formatError = %q", got)
	}
}
