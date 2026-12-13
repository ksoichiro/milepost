// Package datarestore replaces the SQLite database with a backup. It is an
// offline maintenance step (the updater's rollback runs it while the server is
// stopped), so it works on files and never goes through the server.
package datarestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrServerRunning means a server still answers at the given URL.
var ErrServerRunning = errors.New("a milepost server is running: stop it before restoring")

const dbFile = "milepost.db"

// dbFiles are moved aside before the backup goes in. The fuda.db* names are
// from before the rename: a data directory the server has not started on since
// still holds them, and leaving them would make the next start refuse to pick
// between fuda.db and milepost.db.
var dbFiles = []string{
	dbFile, dbFile + "-wal", dbFile + "-shm",
	"fuda.db", "fuda.db-wal", "fuda.db-shm",
}

// Restore replaces <dataDir>/milepost.db with backupPath. The files it replaces
// (the database and its WAL and SHM files) are renamed to
// <name>.replaced-<YYYYMMDD-HHMMSS> and returned. When serverURL is not empty,
// Restore refuses if GET <serverURL>/api/v1/health answers, because replacing
// the file under a live server corrupts it.
func Restore(dataDir, backupPath, serverURL string, now time.Time) ([]string, error) {
	if serverURL != "" && serverAnswers(serverURL) {
		return nil, ErrServerRunning
	}
	if err := check(backupPath); err != nil {
		return nil, err
	}
	// Copy first, next to the target, so the final step is one rename.
	tmp, err := os.CreateTemp(dataDir, "restore-*.db")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	src, err := os.Open(backupPath)
	if err != nil {
		_ = tmp.Close()
		return nil, err
	}
	_, err = io.Copy(tmp, src)
	_ = src.Close()
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}

	stamp := now.UTC().Format("20060102-150405")
	var replaced []string
	for _, name := range dbFiles {
		path := filepath.Join(dataDir, name)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		kept := path + ".replaced-" + stamp
		if err := os.Rename(path, kept); err != nil {
			return replaced, err
		}
		replaced = append(replaced, kept)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dataDir, dbFile)); err != nil {
		return replaced, err
	}
	return replaced, nil
}

func serverAnswers(url string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(url, "/")+"/api/v1/health", nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// check opens the backup read-only and runs an integrity check, so a text file
// or a truncated copy is refused before anything is moved.
func check(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var res string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&res); err != nil {
		return fmt.Errorf("%s is not a usable backup: %w", path, err)
	}
	if res != "ok" {
		return fmt.Errorf("%s is not a usable backup: integrity_check: %s", path, res)
	}
	return nil
}
