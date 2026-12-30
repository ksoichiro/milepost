package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", BackupDir: t.TempDir()}))
	t.Cleanup(func() {
		ts.Close()
		_ = st.Close()
	})
	return ts
}

// runCLI runs the milepost command against srv and returns its stdout.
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
	for _, k := range []string{"MILEPOST_URL", "MILEPOST_ACTOR", "MILEPOST_TOKEN", "MILEPOST_TOKEN_FILE", "MILEPOST_LISTEN", "MILEPOST_DATA_DIR", "MILEPOST_BASE_PATH", "MILEPOST_INSTANCE_LABEL", "MILEPOST_AGENT_ID"} {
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
		t.Fatalf("milepost %v: %v", args, err)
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

func TestProjectUpdateRepoPathFlag(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	dir := t.TempDir()
	mustRun(t, srv, "project", "update", "MOD", "--repo-path", dir)
	if show := mustRun(t, srv, "project", "show", "MOD"); !strings.Contains(show, "repo: "+dir) {
		t.Errorf("show missing repo line in:\n%s", show)
	}
	mustRun(t, srv, "project", "update", "MOD", "--repo-path", "")
	if show := mustRun(t, srv, "project", "show", "MOD"); strings.Contains(show, "repo:") {
		t.Errorf("repo line should be cleared:\n%s", show)
	}
	if _, err := runCLI(t, srv, "project", "update", "MOD", "--repo-path", "relative"); err == nil {
		t.Error("relative path should fail")
	}
}

func projectLocalFiles(t *testing.T, srv *httptest.Server, prefix string) []string {
	t.Helper()
	var p model.Project
	if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "project", "show", prefix)), &p); err != nil {
		t.Fatal(err)
	}
	return p.AgentLocalFiles
}

func TestProjectUpdateAgentLocalFile(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "project", "update", "MOD", "--agent-local-file", ".env", "--agent-local-file", "config/*.local")
	got := projectLocalFiles(t, srv, "MOD")
	if len(got) != 2 || got[0] != ".env" || got[1] != "config/*.local" {
		t.Errorf("agent_local_files = %v", got)
	}
}

func TestProjectUpdateClearAgentLocalFiles(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module", "--agent-local-file", ".env")
	mustRun(t, srv, "project", "update", "MOD", "--clear-agent-local-files")
	if got := projectLocalFiles(t, srv, "MOD"); len(got) != 0 {
		t.Errorf("agent_local_files = %v, want empty", got)
	}
	if _, err := runCLI(t, srv, "project", "update", "MOD", "--agent-local-file", "a", "--clear-agent-local-files"); err == nil {
		t.Error("--agent-local-file with --clear-agent-local-files should fail")
	}
}

func TestProjectUpdateWithoutFlagLeavesField(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module", "--agent-local-file", ".env")
	mustRun(t, srv, "project", "update", "MOD", "--name", "Renamed")
	if got := projectLocalFiles(t, srv, "MOD"); len(got) != 1 || got[0] != ".env" {
		t.Errorf("agent_local_files = %v, want [.env]", got)
	}
}

func TestProjectCreateAgentLocalFile(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module", "--agent-local-file", ".env", "--agent-local-file", "x/y")
	got := projectLocalFiles(t, srv, "MOD")
	if len(got) != 2 || got[0] != ".env" || got[1] != "x/y" {
		t.Errorf("agent_local_files = %v", got)
	}
}

func TestProjectShowPrintsAgentLocalFiles(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	// A new project starts with the store's default patterns, so clear them first.
	mustRun(t, srv, "project", "update", "MOD", "--clear-agent-local-files")
	if show := mustRun(t, srv, "project", "show", "MOD"); !strings.Contains(show, "agent local files: none\n") {
		t.Errorf("show missing none line:\n%s", show)
	}
	mustRun(t, srv, "project", "update", "MOD", "--agent-local-file", "a", "--agent-local-file", "b")
	if show := mustRun(t, srv, "project", "show", "MOD"); !strings.Contains(show, "agent local files: a, b\n") {
		t.Errorf("show missing list line:\n%s", show)
	}
}

func TestProjectInboxFlag(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "IN", "--name", "Inbox")
	if show := mustRun(t, srv, "project", "show", "IN"); !strings.Contains(show, "inbox: no\n") {
		t.Errorf("show missing inbox line:\n%s", show)
	}
	mustRun(t, srv, "project", "update", "IN", "--inbox")
	if show := mustRun(t, srv, "project", "show", "IN"); !strings.Contains(show, "inbox: yes\n") {
		t.Errorf("show after --inbox:\n%s", show)
	}
	mustRun(t, srv, "project", "update", "IN", "--inbox=false")
	if show := mustRun(t, srv, "project", "show", "IN"); !strings.Contains(show, "inbox: no\n") {
		t.Errorf("show after --inbox=false:\n%s", show)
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

func TestTaskSummaryFlags(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "Title", "--summary", "asked Bob about the plan")
	if out := mustRun(t, srv, "--json", "task", "show", "MOD-1"); !strings.Contains(out, `"summary": "asked Bob about the plan"`) {
		t.Errorf("show after create:\n%s", out)
	}
	mustRun(t, srv, "task", "update", "MOD-1", "--summary", "decided: SQLite")
	if out := mustRun(t, srv, "--json", "task", "show", "MOD-1"); !strings.Contains(out, `"summary": "decided: SQLite"`) {
		t.Errorf("show after update:\n%s", out)
	}
	if _, _, err := runCLIErr(t, srv, "task", "update", "MOD-1", "--summary", "x", "--no-summary"); err == nil {
		t.Error("--summary with --no-summary should be refused")
	}
	mustRun(t, srv, "task", "update", "MOD-1", "--no-summary")
	if out := mustRun(t, srv, "--json", "task", "show", "MOD-1"); !strings.Contains(out, `"summary": ""`) {
		t.Errorf("show after --no-summary:\n%s", out)
	}
}

func TestTaskShowBodyChangeOmitsValues(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "Body me")
	mustRun(t, srv, "task", "update", "MOD-1", "--body", "new body")
	show := mustRun(t, srv, "task", "show", "MOD-1")
	if !strings.Contains(show, "test  description changed\n") {
		t.Errorf("show should report the body change without values:\n%s", show)
	}
	if strings.Contains(show, "body: - -> -") {
		t.Errorf("show should not print empty body values:\n%s", show)
	}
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

// scripts/vps-remote.sh looks for these words to tell a long migration from a
// server that does not start.
func TestServerStatusDuringMigration(t *testing.T) {
	srv := newTestServer(t)
	srv.Close()
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	dir = filepath.Join(dir, "milepost")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "milepost.db.migrating")
	if err := os.WriteFile(marker, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr, err := runCLIErr(t, srv, "server", "status")
	if err == nil || !strings.Contains(stderr, "the database is being migrated") {
		t.Errorf("err = %v, stderr = %q", err, stderr)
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

func TestTaskListStatusFlag(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "open one")
	mustRun(t, srv, "task", "create", "-p", "MOD", "finished one", "--status", "Done")
	mustRun(t, srv, "task", "create", "-p", "MOD", "started one", "--status", "In Progress")
	out := mustRun(t, srv, "task", "list", "-p", "MOD", "--status", "Done")
	if !strings.Contains(out, "MOD-2") || strings.Contains(out, "MOD-1") || strings.Contains(out, "MOD-3") {
		t.Errorf("--status Done output = %q", out)
	}
	out = mustRun(t, srv, "task", "list", "-p", "MOD", "--status", "In Progress")
	if !strings.Contains(out, "MOD-3") || strings.Contains(out, "MOD-1") || strings.Contains(out, "MOD-2") {
		t.Errorf("--status \"In Progress\" output = %q", out)
	}
	out = mustRun(t, srv, "task", "list", "-p", "MOD", "--category", "done")
	if !strings.Contains(out, "MOD-2") || strings.Contains(out, "MOD-1") || strings.Contains(out, "MOD-3") {
		t.Errorf("--category done output = %q", out)
	}
}

func TestTaskListAllShowsOpenAndFinished(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "open one")
	mustRun(t, srv, "task", "create", "-p", "MOD", "finished one", "--status", "Done")
	if out := mustRun(t, srv, "task", "list", "-p", "MOD"); !strings.Contains(out, "MOD-1") || strings.Contains(out, "MOD-2") {
		t.Errorf("default output = %q", out)
	}
	if out := mustRun(t, srv, "task", "list", "-p", "MOD", "--all"); !strings.Contains(out, "MOD-1") || !strings.Contains(out, "MOD-2") {
		t.Errorf("--all output = %q, want both MOD-1 and MOD-2", out)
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

func TestCommentAddFromStdin(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")

	cmd := NewRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader("from stdin\nsecond line\n"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cmd.SetArgs([]string{"--url", srv.URL, "--actor", "test", "comment", "add", "MOD-1"})
	if err := execute(cmd); err != nil {
		t.Fatalf("comment add: %v", err)
	}
	if !strings.Contains(out.String(), "test") {
		t.Errorf("add output = %q", out.String())
	}
	mustRun(t, srv, "comment", "add", "MOD-1", "-m", "inline")

	list := mustRun(t, srv, "comment", "list", "MOD-1")
	for _, want := range []string{"ACTOR", "from stdin", "inline"} {
		if !strings.Contains(list, want) {
			t.Errorf("list missing %q in:\n%s", want, list)
		}
	}
	if strings.Contains(list, "second line") {
		t.Errorf("list should show only the first line:\n%s", list)
	}

	file := filepath.Join(t.TempDir(), "c.md")
	if err := os.WriteFile(file, []byte("from file"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRun(t, srv, "comment", "add", "MOD-1", "--file", file)

	if _, err := runCLI(t, srv, "comment", "add", "MOD-1", "-m", "x", "--file", file); err == nil {
		t.Error("-m with --file should fail")
	}
	empty := NewRootCmd()
	empty.SetOut(&out)
	empty.SetErr(&out)
	empty.SetIn(strings.NewReader("  \n"))
	empty.SetArgs([]string{"--url", srv.URL, "comment", "add", "MOD-1"})
	if err := empty.Execute(); err == nil || !strings.Contains(err.Error(), "comment body is empty") {
		t.Errorf("empty body err = %v", err)
	}
}

func TestCommentEditAndDelete(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")
	out := mustRun(t, srv, "--json", "comment", "add", "MOD-1", "-m", "wrong sha")
	var added struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &added); err != nil || added.ID == "" {
		t.Fatalf("add output = %q, %v", out, err)
	}
	mustRun(t, srv, "comment", "edit", added.ID, "-m", "right sha")
	if list := mustRun(t, srv, "comment", "list", "MOD-1"); !strings.Contains(list, "right sha") || strings.Contains(list, "wrong sha") {
		t.Errorf("list after edit:\n%s", list)
	}
	if _, err := runCLI(t, srv, "comment", "edit", added.ID, "-m", "x", "--file", "y"); err == nil {
		t.Error("-m with --file should fail")
	}
	if _, err := runCLI(t, srv, "comment", "edit", added.ID, "-m", " "); err == nil || !strings.Contains(err.Error(), "comment body is empty") {
		t.Errorf("empty body err = %v", err)
	}
	// Another actor cannot touch the comment.
	other := NewRootCmd()
	var buf bytes.Buffer
	other.SetOut(&buf)
	other.SetErr(&buf)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	other.SetArgs([]string{"--url", srv.URL, "--actor", "intruder", "comment", "delete", added.ID})
	if err := execute(other); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("delete by other actor err = %v, want 403", err)
	}
	mustRun(t, srv, "comment", "delete", added.ID)
	if list := mustRun(t, srv, "comment", "list", "MOD-1"); strings.Contains(list, "right sha") {
		t.Errorf("list after delete:\n%s", list)
	}
}

func TestLinkAddAndShow(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")
	mustRun(t, srv, "task", "create", "-p", "MOD", "two")
	mustRun(t, srv, "link", "add", "MOD-1", "MOD-2")
	show := mustRun(t, srv, "task", "show", "MOD-1")
	if !strings.Contains(show, "Related:") || !strings.Contains(show, "MOD-2") {
		t.Errorf("show missing related:\n%s", show)
	}
	mustRun(t, srv, "link", "remove", "MOD-1", "MOD-2")
	if show := mustRun(t, srv, "task", "show", "MOD-1"); strings.Contains(show, "Related:") {
		t.Errorf("link not removed:\n%s", show)
	}
}

func TestPullRequestAddAndRemove(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")
	// runCLIErr clears MILEPOST_AGENT_ID, so run pr add directly to keep it.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MILEPOST_AGENT_ID", "agent-xyz")
	cmd := NewRootCmd()
	var added bytes.Buffer
	cmd.SetOut(&added)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--url", srv.URL, "--actor", "test", "pr", "add", "MOD-1", "https://GitHub.com/o/r/pull/33/files", "--branch", "feat-x"})
	if err := execute(cmd); err != nil {
		t.Fatal(err)
	}
	if out := added.String(); !strings.Contains(out, "recorded https://github.com/o/r/pull/33 on MOD-1") {
		t.Errorf("pr add output = %q, want normalized URL", out)
	}
	show := mustRun(t, srv, "task", "show", "MOD-1")
	if !strings.Contains(show, "#33") || !strings.Contains(show, "feat-x") {
		t.Fatalf("show missing pull request:\n%s", show)
	}
	if !strings.Contains(show, "agent: agent-xyz") {
		t.Errorf("show missing agent:\n%s", show)
	}
	out := mustRun(t, srv, "--json", "task", "show", "MOD-1")
	var d model.TaskDetail
	if err := json.Unmarshal([]byte(out), &d); err != nil || len(d.PullRequests) != 1 {
		t.Fatalf("json = %s, err %v", out, err)
	}
	if !strings.Contains(show, d.PullRequests[0].ID) {
		t.Errorf("show missing PR ID %s:\n%s", d.PullRequests[0].ID, show)
	}
	mustRun(t, srv, "pr", "remove", "MOD-1", d.PullRequests[0].ID)
	if show := mustRun(t, srv, "task", "show", "MOD-1"); strings.Contains(show, "#33") {
		t.Errorf("pull request not removed:\n%s", show)
	}
}

func TestMilestoneCreateAndComplete(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "milestone", "create", "-p", "MOD", "v1", "--date", "2026-12-01", "--description", "first")
	mustRun(t, srv, "milestone", "create", "-p", "MOD", "v2")

	var ms []model.Milestone
	if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "milestone", "list", "-p", "MOD")), &ms); err != nil || len(ms) != 2 {
		t.Fatalf("json list = %v, %v", ms, err)
	}
	v1, v2 := ms[0].ID, ms[1].ID

	list := mustRun(t, srv, "milestone", "list", "-p", "MOD")
	for _, want := range []string{"NAME", "TARGET", "COMPLETED", "v1", "2026-12-01"} {
		if !strings.Contains(list, want) {
			t.Errorf("list missing %q in:\n%s", want, list)
		}
	}

	mustRun(t, srv, "milestone", "update", v1, "--name", "v1.0")
	mustRun(t, srv, "milestone", "update", v1, "--no-date")
	if _, err := runCLI(t, srv, "milestone", "update", v1, "--date", "2026-01-01", "--no-date"); err == nil {
		t.Error("--date with --no-date should fail")
	}
	if _, err := runCLI(t, srv, "milestone", "move", v2, "--top", "--bottom"); err == nil {
		t.Error("two anchors should fail")
	}
	mustRun(t, srv, "milestone", "move", v2, "--top")

	mustRun(t, srv, "milestone", "complete", v1)
	ms = nil
	if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "milestone", "list", "-p", "MOD")), &ms); err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].ID != v2 {
		t.Fatalf("order after move = %+v", ms)
	}
	for _, m := range ms {
		if m.ID == v1 && (m.CompletedAt == nil || m.Name != "v1.0" || m.TargetDate != nil) {
			t.Errorf("v1 = %+v", m)
		}
	}
	if _, err := runCLI(t, srv, "milestone", "delete", v2); err == nil || !strings.Contains(err.Error(), "refusing to delete without --yes") {
		t.Fatalf("delete without --yes: %v", err)
	}
	if out := mustRun(t, srv, "milestone", "delete", v2, "--yes"); out != "deleted "+v2+"  v2\n" {
		t.Fatalf("delete output = %q", out)
	}
	mustRun(t, srv, "milestone", "complete", v1, "--reopen")
	out := mustRun(t, srv, "--json", "milestone", "complete", v1)
	if !strings.Contains(out, "completed_at") {
		t.Errorf("json = %q", out)
	}
	out = mustRun(t, srv, "--json", "milestone", "delete", v1, "--yes")
	var deleted map[string]string
	if err := json.Unmarshal([]byte(out), &deleted); err != nil || deleted["deleted"] != v1 {
		t.Fatalf("delete JSON = %q, %v", out, err)
	}

}

func TestSearchFindsComment(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "needle task")
	mustRun(t, srv, "comment", "add", "MOD-1", "-m", "a zebrafish appears")
	out := mustRun(t, srv, "search", "zebrafish", "-p", "MOD")
	if !strings.Contains(out, "MOD-1") || !strings.Contains(out, "SNIPPET") {
		t.Errorf("search output = %q", out)
	}
	if out := mustRun(t, srv, "search", "zebrafish", "-p", "OTHER", "--limit", "5"); strings.Contains(out, "MOD-1") {
		t.Errorf("project filter ignored: %q", out)
	}
}

func TestDataExportImportFiles(t *testing.T) {
	src := newTestServer(t)
	mustRun(t, src, "project", "create", "MOD", "--name", "Module")
	mustRun(t, src, "task", "create", "-p", "MOD", "one")
	file := filepath.Join(t.TempDir(), "snap.json")
	mustRun(t, src, "data", "export", "--out", file)
	raw, err := os.ReadFile(file)
	if err != nil || !bytes.HasSuffix(raw, []byte("}\n")) || !bytes.Contains(raw, []byte("\n  \"")) {
		t.Fatalf("export file = %q, %v", raw, err)
	}
	if _, err := runCLI(t, src, "data", "export", "--format", "md", "--out", file); err == nil || !strings.Contains(err.Error(), `unsupported format "md"`) {
		t.Errorf("format err = %v", err)
	}
	if out := mustRun(t, src, "data", "export", "--out", "-"); !strings.Contains(out, "\"projects\"") {
		t.Errorf("stdout export = %q", out)
	}

	dst := newTestServer(t)
	mustRun(t, dst, "data", "import", file)
	if got, want := mustRun(t, dst, "project", "list"), mustRun(t, src, "project", "list"); got != want {
		t.Errorf("project list = %q, want %q", got, want)
	}
	if _, err := runCLI(t, dst, "data", "import", filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("missing file should fail")
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte("nope"), 0o600)
	if _, err := runCLI(t, dst, "data", "import", bad); err == nil {
		t.Error("non-JSON file should fail")
	}
	if out := mustRun(t, dst, "data", "backup"); !strings.Contains(out, ".db") {
		t.Errorf("backup output = %q", out)
	}
}

func TestSearchOutputHasNoControlCharacters(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "needle task")
	mustRun(t, srv, "comment", "add", "MOD-1", "-m", "a zebrafish appears")
	out := mustRun(t, srv, "search", "zebrafish")
	if !strings.Contains(out, "zebrafish") || strings.ContainsAny(out, "\x02\x03") {
		t.Errorf("search output = %q", out)
	}

	var hits []model.SearchHit
	if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "search", "zebrafish")), &hits); err != nil || len(hits) != 1 {
		t.Fatalf("--json hits = %v, err = %v", hits, err)
	}
	if s := hits[0].Snippet; !strings.Contains(s, "zebrafish") || strings.ContainsAny(s, "\x02\x03") {
		t.Errorf("--json snippet = %q", s)
	}
}

func TestDataExportMarkdown(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "project", "create", "WEB", "--name", "Web")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")
	mustRun(t, srv, "task", "create", "-p", "MOD", "two")
	mustRun(t, srv, "task", "create", "-p", "WEB", "three")

	dir := filepath.Join(t.TempDir(), "export")
	want := "exported 3 tasks to " + dir + "\n"
	if got := mustRun(t, srv, "data", "export", "--format", "markdown", "--out", dir); got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	for _, rel := range []string{"MOD/README.md", "MOD/MOD-1.md", "MOD/MOD-2.md", "WEB/WEB-1.md"} {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("missing %s: %v", rel, err)
			continue
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", rel, info.Mode().Perm())
		}
	}

	stale := filepath.Join(dir, "MOD", "stale.md")
	if err := os.WriteFile(stale, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRun(t, srv, "data", "export", "--format", "markdown", "--out", dir)
	if _, err := os.Stat(stale); err != nil {
		t.Errorf("stale file removed: %v", err)
	}

	out := mustRun(t, srv, "--json", "data", "export", "--format", "markdown", "--out", dir)
	var got struct {
		Exported string `json:"exported"`
		Tasks    int    `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Exported != dir || got.Tasks != 3 {
		t.Errorf("json output = %q, %v", out, err)
	}

	only := filepath.Join(t.TempDir(), "only")
	mustRun(t, srv, "data", "export", "--format", "markdown", "--project", "mod", "--out", only)
	if _, err := os.Stat(filepath.Join(only, "MOD", "MOD-1.md")); err != nil {
		t.Errorf("MOD not written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(only, "WEB")); err == nil {
		t.Error("WEB written despite --project mod")
	}

	if _, err := runCLI(t, srv, "data", "export", "--format", "markdown", "--project", "NOPE", "--out", filepath.Join(t.TempDir(), "x")); err == nil {
		t.Error("unknown project should fail")
	}
	if _, err := runCLI(t, srv, "data", "export", "--format", "markdown", "--out", "-"); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Errorf("stdout markdown err = %v", err)
	}
	if _, err := runCLI(t, srv, "data", "export", "--format", "json", "--project", "MOD", "--out", filepath.Join(t.TempDir(), "x.json")); err == nil || !strings.Contains(err.Error(), "--project is only valid with --format markdown") {
		t.Errorf("--project with json err = %v", err)
	}
}

func TestDataExportMarkdownListsPullRequests(t *testing.T) {
	src := newTestServer(t)
	mustRun(t, src, "project", "create", "MOD", "--name", "Module")
	mustRun(t, src, "task", "create", "-p", "MOD", "one")
	var snap model.Snapshot
	if err := json.Unmarshal([]byte(mustRun(t, src, "data", "export", "--out", "-")), &snap); err != nil {
		t.Fatal(err)
	}
	task := &snap.Projects[0].Tasks[0]
	task.PullRequests = []model.PullRequestSnapshot{{
		ID: "01PR", TaskID: task.ID, URL: "https://github.com/o/r/pull/7", Number: 7, Branch: "feat/x",
		Actor: "me", CreatedAt: task.CreatedAt, UpdatedAt: task.CreatedAt,
	}}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "snap.json")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	// The CLI has no way to record a pull request yet, so import one.
	dst := newTestServer(t)
	mustRun(t, dst, "data", "import", file)

	dir := filepath.Join(t.TempDir(), "export")
	mustRun(t, dst, "data", "export", "--format", "markdown", "--out", dir)
	raw, err := os.ReadFile(filepath.Join(dir, "MOD", "MOD-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "## Pull requests\n\n- https://github.com/o/r/pull/7 (feat/x)\n") {
		t.Errorf("markdown = %q", raw)
	}
}

func TestPrintTaskDetailPullRequestStatus(t *testing.T) {
	at := time.Date(2026, 10, 31, 21, 40, 0, 0, time.UTC)
	st, ck, mg := "OPEN", "failing", "MERGEABLE"
	d := &model.TaskDetail{}
	d.DisplayID = "MOD-1"
	d.PullRequests = []model.PullRequest{
		{ID: "pr-1", URL: "https://github.com/o/r/pull/1", Number: 1, State: &st, Checks: &ck, Mergeable: &mg, CheckedAt: &at},
		{ID: "pr-2", URL: "https://github.com/o/r/pull/2", Number: 2},
	}
	var b strings.Builder
	printTaskDetail(&b, d)
	out := b.String()
	if !strings.Contains(out, "      status: open, checks failing, mergeable (checked ") {
		t.Errorf("checked PR lacks status:\n%s", out)
	}
	if strings.Count(out, "status:") != 1 {
		t.Errorf("unchecked PR shows status:\n%s", out)
	}
}

func TestCLISendsAgentHeader(t *testing.T) {
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	api := server.New(st, server.Options{Version: "test"})
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			got = r.Header.Get("X-Milepost-Agent")
		}
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "one", "--project", "MOD")
	// runCLIErr clears MILEPOST_AGENT_ID, so run the command directly.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MILEPOST_AGENT_ID", "sess-1")
	cmd := NewRootCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--url", srv.URL, "--actor", "test", "task", "update", "MOD-1", "--title", "two"})
	if err := execute(cmd); err != nil {
		t.Fatal(err)
	}
	if got != "sess-1" {
		t.Errorf("X-Milepost-Agent = %q, want sess-1", got)
	}
}

func TestBranchAddAndRemove(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")
	out := mustRun(t, srv, "branch", "add", "MOD-1", "--branch", "feat-x", "--sha", "0123abc")
	if !strings.Contains(out, "recorded branch feat-x on MOD-1") {
		t.Errorf("branch add output = %q", out)
	}
	show := mustRun(t, srv, "task", "show", "MOD-1")
	for _, want := range []string{"Branches:", "feat-x", "status: "} {
		if !strings.Contains(show, want) {
			t.Fatalf("show missing %q:\n%s", want, show)
		}
	}
	var d model.TaskDetail
	if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "task", "show", "MOD-1")), &d); err != nil || len(d.Branches) != 1 {
		t.Fatalf("branches = %+v, err %v", d.Branches, err)
	}
	mustRun(t, srv, "branch", "remove", "MOD-1", d.Branches[0].ID)
	if show := mustRun(t, srv, "task", "show", "MOD-1"); strings.Contains(show, "Branches:") {
		t.Errorf("branch not removed:\n%s", show)
	}
}

func TestBranchList(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	if out := mustRun(t, srv, "branch", "list", "MOD"); !strings.Contains(out, "note: project has no repo_path") {
		t.Errorf("without repo_path:\n%s", out)
	}

	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"},
		{"commit", "-q", "--allow-empty", "-m", "base"}, {"checkout", "-q", "-b", "feat-x"},
		{"commit", "-q", "--allow-empty", "-m", "work"}, {"checkout", "-q", "main"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	mustRun(t, srv, "project", "update", "MOD", "--repo-path", dir)
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")
	mustRun(t, srv, "branch", "add", "MOD-1", "--branch", "feat-x")
	out := mustRun(t, srv, "branch", "list", "MOD")
	for _, want := range []string{"feat-x  not merged", "base: main at ", "task: MOD-1  one", "squash, rebase and fast-forward"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	var pb model.ProjectBranches
	if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "branch", "list", "MOD")), &pb); err != nil || len(pb.Branches) != 1 {
		t.Fatalf("json = %+v, err %v", pb, err)
	}
}

func TestProjectUpdateRefineAnalysis(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	show := func() model.Project {
		var p model.Project
		if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "project", "show", "MOD")), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if !show().RefineAnalysisEnabled {
		t.Fatal("refine analysis should start on")
	}
	mustRun(t, srv, "project", "update", "MOD", "--refine-analysis=false")
	if show().RefineAnalysisEnabled {
		t.Error("--refine-analysis=false did not turn it off")
	}
	if out := mustRun(t, srv, "project", "show", "MOD"); !strings.Contains(out, "refine analysis: no") {
		t.Errorf("show = %s", out)
	}
	// Another flag leaves it alone.
	mustRun(t, srv, "project", "update", "MOD", "--name", "Renamed")
	if show().RefineAnalysisEnabled {
		t.Error("an unrelated update turned it back on")
	}
	mustRun(t, srv, "project", "update", "MOD", "--refine-analysis")
	if !show().RefineAnalysisEnabled {
		t.Error("--refine-analysis did not turn it on")
	}
}

func TestProjectUpdateRefineReviewToTodo(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	show := func() model.Project {
		var p model.Project
		if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "project", "show", "MOD")), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if !show().RefineReviewToTodo {
		t.Fatal("refine review to todo should start on")
	}
	mustRun(t, srv, "project", "update", "MOD", "--refine-review-to-todo=false")
	if show().RefineReviewToTodo {
		t.Error("--refine-review-to-todo=false did not turn it off")
	}
	if out := mustRun(t, srv, "project", "show", "MOD"); !strings.Contains(out, "refine review to todo: no") {
		t.Errorf("show = %s", out)
	}
	// Another flag leaves it alone.
	mustRun(t, srv, "project", "update", "MOD", "--name", "Renamed")
	if show().RefineReviewToTodo {
		t.Error("an unrelated update turned it back on")
	}
	mustRun(t, srv, "project", "update", "MOD", "--refine-review-to-todo")
	if !show().RefineReviewToTodo {
		t.Error("--refine-review-to-todo did not turn it on")
	}
}

func TestDataRestoreReplacesDatabase(t *testing.T) {
	srv := newTestServer(t)
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, "milepost.db"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	backup := mustRun(t, srv, "data", "backup")
	out := mustRun(t, srv, "data", "restore", strings.TrimSpace(backup), "--data-dir", dataDir, "--url", "http://127.0.0.1:1")
	if !strings.Contains(out, "restored") {
		t.Errorf("output = %q", out)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "milepost.db")); err != nil {
		t.Errorf("restored database missing: %v", err)
	}
	kept, _ := filepath.Glob(filepath.Join(dataDir, "milepost.db.replaced-*"))
	if len(kept) != 1 {
		t.Errorf("kept files = %v, want the old database", kept)
	}
}

func TestDataPruneDryRunAndRun(t *testing.T) {
	srv := newTestServer(t)
	dataDir := t.TempDir()
	dir := filepath.Join(dataDir, "backups")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Two backups of one day: the earlier one is not kept (default policy).
	early := filepath.Join(dir, "milepost-"+"20260101-010000.db")
	late := filepath.Join(dir, "milepost-"+"20260101-020000.db")
	for _, p := range []string{early, late} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := mustRun(t, srv, "data", "prune", "--dry-run", "--data-dir", dataDir)
	if !strings.Contains(out, "would remove "+early) || !strings.Contains(out, "1 kept, 1 remove") {
		t.Errorf("dry-run output = %q", out)
	}
	if _, err := os.Stat(early); err != nil {
		t.Fatalf("dry-run removed the file: %v", err)
	}
	mustRun(t, srv, "data", "prune", "--data-dir", dataDir)
	if _, err := os.Stat(early); !os.IsNotExist(err) {
		t.Errorf("early backup still there: %v", err)
	}
	if _, err := os.Stat(late); err != nil {
		t.Errorf("late backup gone: %v", err)
	}
}

func TestTaskMoveProject(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "project", "create", "OTH", "--name", "Other")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one")
	mustRun(t, srv, "milestone", "create", "-p", "MOD", "v1")
	mustRun(t, srv, "task", "update", "MOD-1", "--milestone", "v1")
	out := mustRun(t, srv, "task", "move-project", "mod-1", "oth")
	if !strings.Contains(out, "moved MOD-1 to OTH-1  one") || !strings.Contains(out, "milestone: v1 -> none") {
		t.Errorf("output = %q", out)
	}
	show := mustRun(t, srv, "task", "show", "MOD-1")
	if !strings.Contains(show, "OTH-1") {
		t.Errorf("show MOD-1 = %q, want the moved task", show)
	}
	if _, err := runCLI(t, srv, "task", "move-project", "OTH-1", "OTH"); err == nil {
		t.Error("move to the same project should fail")
	}
}

func TestProjectUpdateMergedReview(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	show := func() model.Project {
		var p model.Project
		if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "project", "show", "MOD")), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if !show().MergedReviewEnabled {
		t.Fatal("merged review should start on")
	}
	mustRun(t, srv, "project", "update", "MOD", "--merged-review=false")
	if show().MergedReviewEnabled {
		t.Error("--merged-review=false did not turn it off")
	}
	if out := mustRun(t, srv, "project", "show", "MOD"); !strings.Contains(out, "merged review: no") {
		t.Errorf("show = %s", out)
	}
	mustRun(t, srv, "project", "update", "MOD", "--name", "Renamed")
	if show().MergedReviewEnabled {
		t.Error("an unrelated update turned it back on")
	}
	mustRun(t, srv, "project", "update", "MOD", "--merged-review")
	if !show().MergedReviewEnabled {
		t.Error("--merged-review did not turn it on")
	}
}

func TestProjectUpdateAutoClose(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	show := func() string { return mustRun(t, srv, "project", "show", "MOD") }
	if !strings.Contains(show(), "auto close: no") {
		t.Fatalf("auto close should start off: %s", show())
	}
	mustRun(t, srv, "project", "update", "MOD", "--auto-close-merged")
	mustRun(t, srv, "project", "update", "MOD", "--name", "Renamed")
	if !strings.Contains(show(), "auto close: yes") {
		t.Errorf("--auto-close-merged did not turn it on: %s", show())
	}
	mustRun(t, srv, "project", "update", "MOD", "--auto-close-merged=false")
	if !strings.Contains(show(), "auto close: no") {
		t.Errorf("--auto-close-merged=false did not turn it off: %s", show())
	}
}

func TestLabelCommands(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	if out := mustRun(t, srv, "label", "create", "-p", "MOD", "bug", "--color", "#d73a4a", "--description", "broken"); !strings.HasPrefix(out, "created ") || !strings.HasSuffix(out, "  bug\n") {
		t.Fatalf("create output = %q", out)
	}
	mustRun(t, srv, "label", "create", "-p", "MOD", "docs")
	var ls []model.LabelSummary
	if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "label", "list", "-p", "MOD")), &ls); err != nil || len(ls) != 2 {
		t.Fatalf("labels = %v, %v", ls, err)
	}
	bug := ls[0]
	if bug.Name != "bug" || bug.Color != "#d73a4a" || bug.Description != "broken" {
		t.Fatalf("bug = %+v", bug)
	}
	list := mustRun(t, srv, "label", "list", "-p", "MOD")
	for _, want := range []string{"NAME", "bug", "broken", "docs"} {
		if !strings.Contains(list, want) {
			t.Errorf("list missing %q:\n%s", want, list)
		}
	}
	mustRun(t, srv, "label", "update", bug.ID, "--name", "defect", "--description", "")
	if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "label", "list", "-p", "MOD")), &ls); err != nil {
		t.Fatal(err)
	}
	if ls[0].Name != "defect" || ls[0].Description != "" || ls[0].Color != "#d73a4a" {
		t.Errorf("after update = %+v", ls[0])
	}
	if _, err := runCLI(t, srv, "label", "delete", bug.ID); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("delete without --yes: %v", err)
	}
	if out := mustRun(t, srv, "label", "delete", bug.ID, "--yes"); out != "deleted "+bug.ID+"\n" {
		t.Errorf("delete output = %q", out)
	}
}

func TestTaskLabelFlags(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	for _, n := range []string{"bug", "docs", "ui"} {
		mustRun(t, srv, "label", "create", "-p", "MOD", n)
	}
	labelsOf := func() []string {
		t.Helper()
		var d model.TaskDetail
		if err := json.Unmarshal([]byte(mustRun(t, srv, "--json", "task", "show", "MOD-1")), &d); err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, l := range d.Labels {
			out = append(out, l.Name)
		}
		return out
	}
	mustRun(t, srv, "task", "create", "-p", "MOD", "x", "--label", "bug")
	mustRun(t, srv, "task", "update", "MOD-1", "--add-label", "docs", "--add-label", "UI")
	if got := labelsOf(); !slices.Equal(got, []string{"bug", "docs", "ui"}) {
		t.Fatalf("after add = %v", got)
	}
	mustRun(t, srv, "task", "update", "MOD-1", "--remove-label", "bug")
	if got := labelsOf(); !slices.Equal(got, []string{"docs", "ui"}) {
		t.Fatalf("after remove = %v", got)
	}
	show := mustRun(t, srv, "task", "show", "MOD-1")
	if !strings.Contains(show, "  Labels:    docs, ui\n") {
		t.Errorf("show:\n%s", show)
	}
	if list := mustRun(t, srv, "task", "list", "-p", "MOD"); !strings.Contains(list, "LABELS") || !strings.Contains(list, "docs, ui") {
		t.Errorf("list:\n%s", list)
	}
	mustRun(t, srv, "task", "update", "MOD-1", "--label", "bug")
	if got := labelsOf(); !slices.Equal(got, []string{"bug"}) {
		t.Fatalf("after replace = %v", got)
	}
	mustRun(t, srv, "task", "update", "MOD-1", "--no-labels")
	if got := labelsOf(); len(got) != 0 {
		t.Fatalf("after clear = %v", got)
	}

	for _, args := range [][]string{
		{"--label", "bug", "--add-label", "docs"},
		{"--label", "bug", "--no-labels"},
		{"--no-labels", "--remove-label", "bug"},
	} {
		if _, err := runCLI(t, srv, append([]string{"task", "update", "MOD-1"}, args...)...); err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
			t.Errorf("%v: err = %v", args, err)
		}
	}
	_, err := runCLI(t, srv, "task", "update", "MOD-1", "--add-label", "nope")
	if err == nil || !strings.Contains(formatError(err), "unknown label nope") || !strings.Contains(formatError(err), "milepost label list") {
		t.Errorf("unknown label: %v", err)
	}
	_, err = runCLI(t, srv, "task", "create", "-p", "MOD", "y", "--label", "nope")
	if err == nil || !strings.Contains(formatError(err), "milepost label list -p MOD") {
		t.Errorf("create unknown label: %v", err)
	}
}
