package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDBPathIsMilepostDB(t *testing.T) {
	c := Config{DataDir: "/data"}
	if got, want := c.DBPath(), filepath.Join("/data", "milepost.db"); got != want {
		t.Fatalf("DBPath() = %q, want %q", got, want)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeContent(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func missing(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

func TestRenameLegacyDBMovesAllFiles(t *testing.T) {
	dir := t.TempDir()
	for _, s := range []string{"", "-wal", "-shm"} {
		writeContent(t, filepath.Join(dir, "fuda.db"+s), "old"+s)
	}
	renamed, err := RenameLegacyDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !renamed {
		t.Error("RenameLegacyDB reported nothing renamed")
	}
	for _, s := range []string{"", "-wal", "-shm"} {
		if got := readFile(t, filepath.Join(dir, "milepost.db"+s)); got != "old"+s {
			t.Errorf("milepost.db%s = %q, want the content of fuda.db%s", s, got, s)
		}
		if !missing(filepath.Join(dir, "fuda.db"+s)) {
			t.Errorf("fuda.db%s is still there", s)
		}
	}
}

func TestRenameLegacyDBWithoutSidecars(t *testing.T) {
	dir := t.TempDir()
	writeContent(t, filepath.Join(dir, "fuda.db"), "old")
	if _, err := RenameLegacyDB(dir); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dir, "milepost.db")); got != "old" {
		t.Errorf("milepost.db = %q", got)
	}
	for _, s := range []string{"-wal", "-shm"} {
		if !missing(filepath.Join(dir, "milepost.db"+s)) {
			t.Errorf("milepost.db%s was created", s)
		}
	}
}

func TestRenameLegacyDBLeavesNewNameAlone(t *testing.T) {
	dir := t.TempDir()
	writeContent(t, filepath.Join(dir, "milepost.db"), "new")
	renamed, err := RenameLegacyDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	if renamed {
		t.Error("RenameLegacyDB reported a rename with only milepost.db present")
	}
	if got := readFile(t, filepath.Join(dir, "milepost.db")); got != "new" {
		t.Errorf("milepost.db = %q", got)
	}
}

func TestRenameLegacyDBEmptyDir(t *testing.T) {
	dir := t.TempDir()
	renamed, err := RenameLegacyDB(dir)
	if err != nil || renamed {
		t.Fatalf("RenameLegacyDB = %v, %v on an empty directory", renamed, err)
	}
	if !missing(filepath.Join(dir, "milepost.db")) {
		t.Error("milepost.db was created")
	}
}

func TestRenameLegacyDBRefusesBothNames(t *testing.T) {
	dir := t.TempDir()
	writeContent(t, filepath.Join(dir, "fuda.db"), "old")
	writeContent(t, filepath.Join(dir, "milepost.db"), "new")
	_, err := RenameLegacyDB(dir)
	if err == nil {
		t.Fatal("RenameLegacyDB accepted a directory with both fuda.db and milepost.db")
	}
	for _, want := range []string{"fuda.db", "milepost.db", dir} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
	if readFile(t, filepath.Join(dir, "fuda.db")) != "old" || readFile(t, filepath.Join(dir, "milepost.db")) != "new" {
		t.Error("a file was changed although the start was refused")
	}
}

func TestRenameLegacyDBRefusesLegacySidecarNextToNewDB(t *testing.T) {
	dir := t.TempDir()
	writeContent(t, filepath.Join(dir, "milepost.db"), "new")
	writeContent(t, filepath.Join(dir, "fuda.db-wal"), "old wal")
	if _, err := RenameLegacyDB(dir); err == nil {
		t.Fatal("RenameLegacyDB accepted milepost.db next to fuda.db-wal")
	}
}

func TestRenameLegacyDBRefusesStaleNewSidecar(t *testing.T) {
	// A milepost.db-wal that does not belong to fuda.db would be applied to it
	// on open, so the rename must not mix the two.
	dir := t.TempDir()
	writeContent(t, filepath.Join(dir, "fuda.db"), "old")
	writeContent(t, filepath.Join(dir, "fuda.db-wal"), "old wal")
	writeContent(t, filepath.Join(dir, "milepost.db-wal"), "stray wal")
	if _, err := RenameLegacyDB(dir); err == nil {
		t.Fatal("RenameLegacyDB overwrote a stray milepost.db-wal")
	}
	if readFile(t, filepath.Join(dir, "fuda.db")) != "old" || readFile(t, filepath.Join(dir, "fuda.db-wal")) != "old wal" {
		t.Error("the legacy files were changed")
	}
	if readFile(t, filepath.Join(dir, "milepost.db-wal")) != "stray wal" {
		t.Error("the stray milepost.db-wal was overwritten")
	}
}

func TestRenameLegacyDBResumesAfterPartialRename(t *testing.T) {
	// A run that stopped after moving the WAL leaves fuda.db in place, so the
	// next start finishes the job.
	dir := t.TempDir()
	writeContent(t, filepath.Join(dir, "fuda.db"), "old")
	writeContent(t, filepath.Join(dir, "milepost.db-wal"), "old-wal")
	writeContent(t, filepath.Join(dir, "fuda.db-shm"), "old-shm")
	if _, err := RenameLegacyDB(dir); err != nil {
		t.Fatal(err)
	}
	for s, want := range map[string]string{"": "old", "-wal": "old-wal", "-shm": "old-shm"} {
		if got := readFile(t, filepath.Join(dir, "milepost.db"+s)); got != want {
			t.Errorf("milepost.db%s = %q, want %q", s, got, want)
		}
	}
}

func TestRenameLegacyDBUnwritableDirKeepsOriginal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	for _, s := range []string{"", "-wal"} {
		writeContent(t, filepath.Join(dir, "fuda.db"+s), "old"+s)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := RenameLegacyDB(dir); err == nil {
		t.Fatal("RenameLegacyDB succeeded in a read-only directory")
	}
	for _, s := range []string{"", "-wal"} {
		if got := readFile(t, filepath.Join(dir, "fuda.db"+s)); got != "old"+s {
			t.Errorf("fuda.db%s = %q after a failed rename", s, got)
		}
	}
}

func TestDataDirKeepsLegacyDirWithNewDBName(t *testing.T) {
	home := legacyEnv(t)
	old := filepath.Join(home, ".local", "share", "fuda")
	writeFile(t, filepath.Join(old, "milepost.db"))
	if got := defaultDataDir(); got != old {
		t.Fatalf("defaultDataDir() = %q, want legacy %q", got, old)
	}
}

func TestDataDirPrefersMilepostDirWithNewDBName(t *testing.T) {
	home := legacyEnv(t)
	writeFile(t, filepath.Join(home, ".local", "share", "fuda", "fuda.db"))
	nu := filepath.Join(home, ".local", "share", "milepost")
	writeFile(t, filepath.Join(nu, "milepost.db"))
	if got := defaultDataDir(); got != nu {
		t.Fatalf("defaultDataDir() = %q, want %q", got, nu)
	}
}
