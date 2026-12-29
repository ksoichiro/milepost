package cli

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

func newImageTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", BackupDir: t.TempDir(), TaskImages: images.NewTaskStore(t.TempDir())}))
	t.Cleanup(func() {
		ts.Close()
		_ = st.Close()
	})
	return ts
}

func writeTestImage(t *testing.T, name string, salt byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	data := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), salt)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCommentImages(t *testing.T) {
	srv := newImageTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "x")
	c := client.New(srv.URL, "test", "")
	ctx := context.Background()

	// Images alone make a comment, without waiting for stdin.
	mustRun(t, srv, "comment", "add", "MOD-1", "--image", writeTestImage(t, "a.png", 1), "--image", writeTestImage(t, "b.png", 2))
	cms, err := c.ListComments(ctx, "MOD-1")
	if err != nil || len(cms) != 1 || len(cms[0].Images) != 2 || cms[0].Body != "" {
		t.Fatalf("comments = %+v, %v", cms, err)
	}
	id := cms[0].ID

	// Edit with --image needs --task and keeps the body and earlier images.
	if _, err := runCLI(t, srv, "comment", "edit", id, "--image", writeTestImage(t, "c.png", 3)); err == nil || !strings.Contains(err.Error(), "--task") {
		t.Fatalf("err = %v, want one naming --task", err)
	}
	mustRun(t, srv, "comment", "edit", id, "--task", "MOD-1", "--image", writeTestImage(t, "c.png", 3))
	cms, _ = c.ListComments(ctx, "MOD-1")
	if len(cms[0].Images) != 3 || cms[0].Images[0].ID == "" {
		t.Fatalf("images = %+v", cms[0].Images)
	}
	mustRun(t, srv, "comment", "edit", id, "--task", "MOD-1", "-m", "now with text", "--image", writeTestImage(t, "d.png", 4))
	cms, _ = c.ListComments(ctx, "MOD-1")
	if cms[0].Body != "now with text" || len(cms[0].Images) != 4 {
		t.Fatalf("comment = %+v", cms[0])
	}

	// Text-only operations and the empty check still hold.
	mustRun(t, srv, "comment", "add", "MOD-1", "-m", "plain")
	if _, err := runCLI(t, srv, "comment", "add", "MOD-1", "-m", " "); err == nil {
		t.Error("an empty comment without images should fail")
	}
	if _, err := runCLI(t, srv, "comment", "add", "MOD-1", "-m", "x", "--image", filepath.Join(t.TempDir(), "missing.png")); err == nil {
		t.Error("a missing image file should fail")
	}
}

func TestTaskUpdateImages(t *testing.T) {
	srv := newImageTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")
	mustRun(t, srv, "task", "create", "-p", "MOD", "x")
	mustRun(t, srv, "task", "update", "MOD-1", "--body", "desc", "--image", writeTestImage(t, "a.png", 1))
	mustRun(t, srv, "task", "update", "MOD-1", "--image", writeTestImage(t, "b.png", 2))
	d, err := client.New(srv.URL, "test", "").GetTask(context.Background(), "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Images) != 2 || d.Body == nil || *d.Body != "desc" {
		t.Fatalf("task = %+v", d)
	}
}
