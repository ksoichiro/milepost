package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/store"
)

func small() options {
	return options{
		projects: 2, tasks: 40, comments: 2, commentBytes: 300, bodyBytes: 500, activity: 3,
		sessions: 6, eventBytes: 800, dbMiB: 3, imagesMiB: 1, imageKiB: 100, seed: 1,
	}
}

func TestGenerateReachesTheSizesAndIsReadable(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "data")
	if err := generate(t.Context(), dir, small()); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "milepost.db"))
	if err != nil {
		t.Fatal(err)
	}
	if mib := float64(fi.Size()) / (1 << 20); mib < 3 || mib > 4 {
		t.Errorf("database is %.1f MiB, want 3 to 4", mib)
	}

	st, err := store.Open(t.Context(), filepath.Join(dir, "milepost.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	snap, err := st.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	files := images.NewTaskStore(dir)
	tasks, comments, stored := 0, 0, 0
	for _, p := range snap.Projects {
		// Nothing may start an AI run on the machine under test.
		if p.RefineAutoStart || p.AgentAutoStart || p.RefineAnalysisEnabled {
			t.Errorf("project %s has an automatic run on", p.Prefix)
		}
		for _, task := range p.Tasks {
			tasks++
			comments += len(task.Comments)
			for _, im := range task.Images {
				if !files.Has(task.ID, im.ID) {
					t.Errorf("image %s of %s has no file", im.ID, task.ID)
				}
				stored++
			}
		}
	}
	if tasks != 40 || comments != 80 {
		t.Errorf("got %d tasks and %d comments, want 40 and 80", tasks, comments)
	}
	if stored < 10 || stored > 11 {
		t.Errorf("got %d images, want 1 MiB of 100 KiB images", stored)
	}

	hits, err := st.SearchTasks(t.Context(), word(0), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 {
		t.Error("the search index does not know the most common word")
	}
	var mapped int
	if err := st.DB().QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM task_fts_rows r JOIN tasks_fts f ON f.rowid = r.fts_rowid AND f.task_id = r.task_id`).Scan(&mapped); err != nil || mapped != 40 {
		t.Errorf("%d tasks have their search index row mapped, %v, want 40", mapped, err)
	}
}

func TestGenerateAtAnOlderSchemaIsMigratedByOpen(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	o := small()
	o.schema = 52
	if err := generate(t.Context(), dir, o); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.Context(), filepath.Join(dir, "milepost.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if _, err := st.Export(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateRefusesAnExistingDatabase(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "milepost.db")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := generate(t.Context(), dir, small()); err == nil {
		t.Fatal("generate wrote into a directory that has a database")
	}
	if b, _ := os.ReadFile(path); string(b) != "keep" {
		t.Error("the existing database was changed")
	}
}
