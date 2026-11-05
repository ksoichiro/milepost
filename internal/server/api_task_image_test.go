package server_test

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/agent/images"
	"github.com/ksoichiro/fuda/internal/client"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/server"
)

func imageServer(t *testing.T, dir string) (*client.Client, string) {
	t.Helper()
	_, c := newTestServer(t, func(o *server.Options) {
		o.TaskImages = images.NewTaskStore(dir)
		o.TaskImageGrace = time.Nanosecond
	})
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Module"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateTask(ctx, "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	return c, "MOD-1"
}

func TestTaskImageLifecycle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	c, id := imageServer(t, dir)
	ctx := context.Background()

	info, err := c.UploadTaskImage(ctx, id, testPNG)
	if err != nil || info.MediaType != "image/png" {
		t.Fatalf("upload: %+v %v", info, err)
	}
	data, mt, err := c.FetchTaskImage(ctx, id, info.ID)
	if err != nil || mt != "image/png" || !bytes.Equal(data, testPNG) {
		t.Fatalf("fetch before attaching: %v %q", err, mt)
	}
	if _, err := c.UploadTaskImage(ctx, id, []byte("<svg/>")); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("svg: %v", err)
	}
	if _, err := c.UploadTaskImage(ctx, "MOD-9", testPNG); apiStatus(t, err) != http.StatusNotFound {
		t.Errorf("unknown task: %v", err)
	}

	// An id that was never uploaded is refused.
	ghost := []string{"0000000000000000000000000000000000000000000000000000000000000000.png"}
	if _, err := c.UpdateTask(ctx, id, model.UpdateTaskInput{ImageIDs: &ghost}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("unknown image: %v", err)
	}

	ids := []string{info.ID}
	if _, err := c.UpdateTask(ctx, id, model.UpdateTaskInput{ImageIDs: &ids}); err != nil {
		t.Fatal(err)
	}
	cm, err := c.AddComment(ctx, id, model.CreateCommentInput{Body: "see", ImageIDs: ids})
	if err != nil || len(cm.Images) != 1 {
		t.Fatalf("comment: %+v %v", cm, err)
	}
	d, err := c.GetTask(ctx, id)
	if err != nil || len(d.Images) != 1 || len(d.Comments[0].Images) != 1 || len(d.Images[0].Data) != 0 {
		t.Fatalf("detail: %+v %v", d, err)
	}
	file := filepath.Join(dir, "task-images", d.ID, info.ID)

	// Still owned by the comment after the description lets go.
	none := []string{}
	if _, err := c.UpdateTask(ctx, id, model.UpdateTaskInput{ImageIDs: &none}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("file removed while a comment owns it: %v", err)
	}
	// The last owner goes, and so does the file.
	if err := c.DeleteComment(ctx, cm.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("file kept after the last owner went: %v", err)
	}
}

func TestTaskImageGraceKeepsUnattachedUploads(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, c := newTestServer(t, func(o *server.Options) { o.TaskImages = images.NewTaskStore(dir) }) // default grace
	ctx := context.Background()
	_, _ = c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Module"})
	task, _ := c.CreateTask(ctx, "MOD", model.CreateTaskInput{Title: "x"})
	info, err := c.UploadTaskImage(ctx, "MOD-1", testPNG)
	if err != nil {
		t.Fatal(err)
	}
	none := []string{}
	if _, err := c.UpdateTask(ctx, "MOD-1", model.UpdateTaskInput{ImageIDs: &none}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "task-images", task.ID, info.ID)); err != nil {
		t.Errorf("a fresh upload was swept: %v", err)
	}
}

func TestDeleteTaskRemovesImageDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	c, id := imageServer(t, dir)
	ctx := context.Background()
	d, _ := c.GetTask(ctx, id)
	if _, err := c.UploadTaskImage(ctx, id, testPNG); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteTask(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "task-images", d.ID)); !os.IsNotExist(err) {
		t.Errorf("directory kept: %v", err)
	}
}

func TestTaskImagesWithoutStoreAre503(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	_, _ = c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Module"})
	_, _ = c.CreateTask(ctx, "MOD", model.CreateTaskInput{Title: "x"})
	if _, err := c.UploadTaskImage(ctx, "MOD-1", testPNG); apiStatus(t, err) != http.StatusServiceUnavailable {
		t.Errorf("upload: %v", err)
	}
}

func TestSnapshotRoundTripCarriesImageBytes(t *testing.T) {
	t.Parallel()
	c, id := imageServer(t, t.TempDir())
	ctx := context.Background()
	info, err := c.UploadTaskImage(ctx, id, testPNG)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{info.ID}
	if _, err := c.UpdateTask(ctx, id, model.UpdateTaskInput{ImageIDs: &ids}); err != nil {
		t.Fatal(err)
	}
	snap, err := c.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := snap.Projects[0].Tasks[0].Images
	if len(got) != 1 || !bytes.Equal(got[0].Data, testPNG) {
		t.Fatalf("exported images = %+v", got)
	}

	c2, _ := imageServer2(t, t.TempDir())
	if err := c2.Import(ctx, snap); err != nil {
		t.Fatal(err)
	}
	data, _, err := c2.FetchTaskImage(ctx, id, info.ID)
	if err != nil || !bytes.Equal(data, testPNG) {
		t.Errorf("imported image: %v", err)
	}

	// Data that does not match its id is refused before anything is written.
	snap.Projects[0].Tasks[0].Images[0].Data = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDX")
	c3, _ := imageServer2(t, t.TempDir())
	if err := c3.Import(ctx, snap); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("mismatched data: %v", err)
	}
}

// imageServer2 is a server with an image store and no data.
func imageServer2(t *testing.T, dir string) (*client.Client, string) {
	t.Helper()
	_, c := newTestServer(t, func(o *server.Options) { o.TaskImages = images.NewTaskStore(dir) })
	return c, dir
}
