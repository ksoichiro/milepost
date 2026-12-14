package datarestore

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/ksoichiro/milepost/internal/store"
)

// fixture returns a data directory whose database has a "marker" table and a
// backup file of a database that does not.
func fixture(t *testing.T) (dataDir, backup string) {
	t.Helper()
	dataDir = t.TempDir()
	cur, err := store.Open(t.Context(), filepath.Join(dataDir, "milepost.db"))
	if err != nil {
		t.Fatal(err)
	}
	backup, err = cur.Backup(t.Context(), filepath.Join(t.TempDir(), "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cur.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "milepost.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE marker (x)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return dataDir, backup
}

func hasMarker(t *testing.T, path string) bool {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'marker'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func TestRestoreReplacesDatabase(t *testing.T) {
	t.Parallel()
	dataDir, backup := fixture(t)
	if _, err := Restore(dataDir, backup, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if hasMarker(t, filepath.Join(dataDir, "milepost.db")) {
		t.Error("restored database still has the marker table")
	}
}

func TestRestoreKeepsReplacedFiles(t *testing.T) {
	t.Parallel()
	dataDir, backup := fixture(t)
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(filepath.Join(dataDir, "milepost.db"+suffix), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	replaced, err := Restore(dataDir, backup, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(replaced) != 3 {
		t.Fatalf("replaced = %v, want 3 files", replaced)
	}
	kept := filepath.Join(dataDir, "milepost.db.replaced-20261109-120000")
	if !hasMarker(t, kept) {
		t.Errorf("%s does not hold the old database", kept)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(filepath.Join(dataDir, "milepost.db"+suffix)); err == nil {
			t.Errorf("milepost.db%s was not moved away", suffix)
		}
	}
}

func TestRestoreRefusesRunningServer(t *testing.T) {
	t.Parallel()
	dataDir, backup := fixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}
	}))
	defer srv.Close()
	_, err := Restore(dataDir, backup, srv.URL, time.Now())
	if err != ErrServerRunning {
		t.Fatalf("Restore = %v, want ErrServerRunning", err)
	}
	if !hasMarker(t, filepath.Join(dataDir, "milepost.db")) {
		t.Error("the database was replaced although a server is running")
	}
}

func TestRestoreRejectsNonSQLite(t *testing.T) {
	t.Parallel()
	dataDir, _ := fixture(t)
	bad := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(bad, []byte(strings.Repeat("not sqlite ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(dataDir, bad, "", time.Now()); err == nil {
		t.Fatal("Restore accepted a text file")
	}
	if !hasMarker(t, filepath.Join(dataDir, "milepost.db")) {
		t.Error("the database was replaced by a rejected backup")
	}
}
