package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seedData makes a server with two tasks, one of them with a comment.
func seedData(t *testing.T) *httptest.Server {
	t.Helper()
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "one", "--body", "text of one")
	mustRun(t, srv, "task", "create", "-p", "MOD", "two")
	mustRun(t, srv, "comment", "add", "MOD-1", "-m", "a comment")
	return srv
}

// brokenExport is a server whose export breaks off in the middle.
func brokenExport(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"version": 3, "projects": [`)
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func fileNames(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

func TestDataExportKeepsTheOldFileOnFailure(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "snap.json")
	if err := os.WriteFile(file, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, brokenExport(t), "data", "export", "--out", file); err == nil {
		t.Error("a response that breaks off gave no error")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "old" {
		t.Errorf("file = %q, %v", b, err)
	}
	if got := fileNames(t, dir); got != "snap.json" {
		t.Errorf("files = %s", got)
	}
}

func TestDataExportReplacesTheFile(t *testing.T) {
	srv := seedData(t)
	dir := t.TempDir()
	file, link, fresh := filepath.Join(dir, "snap.json"), filepath.Join(dir, "link.json"), filepath.Join(dir, "new.json")
	if err := os.WriteFile(file, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Chmod, because the umask may take bits away from WriteFile.
	if err := os.Chmod(file, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("snap.json", link); err != nil {
		t.Fatal(err)
	}
	mustRun(t, srv, "data", "export", "--out", link)
	mustRun(t, srv, "data", "export", "--out", fresh)
	for path, mode := range map[string]os.FileMode{file: 0o640, fresh: 0o600} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil || !json.Valid(b) || !bytes.Contains(b, []byte("text of one")) {
			t.Errorf("%s = %q, %v", path, b, err)
		}
		if info.Mode() != mode {
			t.Errorf("%s has mode %v, want %v", path, info.Mode(), mode)
		}
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v, %v", info, err)
	}
	if got := fileNames(t, dir); got != "link.json new.json snap.json" {
		t.Errorf("files = %s", got)
	}
}

// Something like /dev/stdout must be written to and not replaced.
func TestDataExportToADevice(t *testing.T) {
	mustRun(t, seedData(t), "data", "export", "--out", os.DevNull)
	if info, err := os.Stat(os.DevNull); err != nil || info.Mode().IsRegular() {
		t.Errorf("%s = %v, %v", os.DevNull, info, err)
	}
}

// oldSnapshot is an export with a key that the server does not know, and without
// keys that the schema requires.
func oldSnapshot(t *testing.T, srv *httptest.Server) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(mustRun(t, srv, "data", "export", "--out", "-")), &m); err != nil {
		t.Fatal(err)
	}
	m["version"] = 1
	m["$schema"] = "http://localhost/schemas/Snapshot.json"
	p := m["projects"].([]any)[0].(map[string]any)
	delete(p, "refine_auto_apply")
	task := p["tasks"].([]any)[0].(map[string]any)
	task["unknown"] = true
	delete(task, "branches")
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDataImportReadsOldFilesAndStdin(t *testing.T) {
	src := seedData(t)
	doc := oldSnapshot(t, src)
	want := mustRun(t, src, "task", "show", "MOD-1")
	file := filepath.Join(t.TempDir(), "old.json")
	if err := os.WriteFile(file, doc, 0o600); err != nil {
		t.Fatal(err)
	}
	dst := newTestServer(t)
	if out := mustRun(t, dst, "data", "import", file); out != "imported "+file+"\n" {
		t.Errorf("output = %q", out)
	}
	if got := mustRun(t, dst, "task", "show", "MOD-1"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	// Stdin may be a file or a pipe.
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for name, in := range map[string]io.Reader{"file": f, "pipe": io.MultiReader(bytes.NewReader(doc))} {
		dst := newTestServer(t)
		cmd := NewRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetIn(in)
		cmd.SetArgs([]string{"--url", dst.URL, "--actor", "test", "data", "import", "-"})
		if err := execute(cmd); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := mustRun(t, dst, "task", "show", "MOD-1"); got != want {
			t.Errorf("%s: got  %s\nwant %s", name, got, want)
		}
	}
}

func TestDataImportSendsNothingForABadFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()
	for name, doc := range map[string]string{
		"not json":     "nope",
		"cut off":      `{"version": 3, "projects": [{"tasks": [{"id": "a"}`,
		"task of junk": `{"version": 3, "projects": [{"tasks": [{"id": 1}]}]}`,
	} {
		file := filepath.Join(t.TempDir(), "bad.json")
		if err := os.WriteFile(file, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := runCLI(t, srv, "data", "import", file); err == nil || !strings.Contains(err.Error(), file+" is not a valid snapshot") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestDataImportReportsTheServersError(t *testing.T) {
	srv := seedData(t)
	file := filepath.Join(t.TempDir(), "snap.json")
	mustRun(t, srv, "data", "export", "--out", file)
	if _, err := runCLI(t, srv, "data", "import", file); err == nil || !strings.Contains(err.Error(), "409") {
		t.Errorf("import into a used database: err = %v", err)
	}
}

func TestDataExportMarkdownWritesNothingOnFailure(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "a", "export")
	if _, err := runCLI(t, brokenExport(t), "data", "export", "--format", "markdown", "--out", dir); err == nil {
		t.Error("a response that breaks off gave no error")
	}
	if _, err := runCLI(t, seedData(t), "data", "export", "--format", "markdown", "--project", "NOPE", "--out", dir); err == nil {
		t.Error("an unknown project gave no error")
	}
	if got := fileNames(t, parent); got != "" {
		t.Errorf("files = %s", got)
	}
}

func TestDataExportMarkdownLeavesNoTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, seedData(t), "data", "export", "--format", "markdown", "--out", dir)
	if got := fileNames(t, dir); got != "MOD" {
		t.Errorf("files = %s", got)
	}
	b, err := os.ReadFile(filepath.Join(dir, "MOD", "MOD-1.md"))
	if err != nil || !strings.Contains(string(b), "text of one") || !strings.Contains(string(b), "a comment") {
		t.Errorf("task file = %q, %v", b, err)
	}
}

// The command passes the export on without decoding it.
func TestDataExportCopiesTheServersBytes(t *testing.T) {
	doc := "{\"version\":3,\n\"added_later\":1,\"projects\":[]}\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, doc)
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "snap.json")
	mustRun(t, srv, "data", "export", "--out", file)
	if b, err := os.ReadFile(file); err != nil || string(b) != doc {
		t.Errorf("file = %q, %v", b, err)
	}
	if out := mustRun(t, srv, "data", "export", "--out", "-"); out != doc {
		t.Errorf("stdout = %q", out)
	}
}

// A length would mean that the whole request was in memory before it was sent.
func TestDataImportSendsInPieces(t *testing.T) {
	file := filepath.Join(t.TempDir(), "snap.json")
	mustRun(t, seedData(t), "data", "export", "--out", file)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != -1 {
			t.Errorf("content length = %d, want none", r.ContentLength)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	mustRun(t, srv, "data", "import", file)
}
