package server_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/server"
)

func TestExportImportThroughAPI(t *testing.T) {
	ctx := context.Background()
	_, src := newTestServer(t)
	setupProject(t, src)
	mkTask(t, src, "one")
	mkTask(t, src, "two")
	snap, err := src.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}

	_, dst := newTestServer(t)
	if err := dst.Import(ctx, snap); err != nil {
		t.Fatal(err)
	}
	want, _ := src.ListTasks(ctx, model.ListOptions{})
	got, err := dst.ListTasks(ctx, model.ListOptions{})
	if err != nil || len(got.Items) != 2 || !reflect.DeepEqual(got.Items, want.Items) {
		t.Fatalf("imported list = %+v, %v; want %+v", got, err, want)
	}
}

func TestImportNonEmptyIs409(t *testing.T) {
	ctx := context.Background()
	_, src := newTestServer(t)
	setupProject(t, src)
	snap, err := src.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := src.Import(ctx, snap); apiStatus(t, err) != http.StatusConflict {
		t.Fatalf("err = %v", err)
	}
	ps, err := src.ListProjects(ctx, true)
	if err != nil || len(ps) != 1 {
		t.Errorf("projects = %+v, %v; want 1", ps, err)
	}
}

func TestImportBadVersionIs422(t *testing.T) {
	_, c := newTestServer(t)
	err := c.Import(context.Background(), &model.Snapshot{Version: 2, Projects: []model.ProjectSnapshot{}, Relations: []model.Relation{}})
	if apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("err = %v", err)
	}
}

func TestBackupReturnsPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backups")
	_, c := newTestServer(t, func(o *server.Options) { o.BackupDir = dir })
	setupProject(t, c)
	p, err := c.Backup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(p) != dir {
		t.Errorf("path = %q, want under %q", p, dir)
	}
	if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
		t.Errorf("backup file: %v", err)
	}
}

func TestBackupWithoutDirIs500(t *testing.T) {
	_, c := newTestServer(t)
	if _, err := c.Backup(context.Background()); apiStatus(t, err) != http.StatusInternalServerError {
		t.Errorf("err = %v", err)
	}
}
