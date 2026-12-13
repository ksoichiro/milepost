package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// dbFileName is the SQLite database inside DataDir. legacyDBFileName is its
// name from before the project was renamed. RenameLegacyDB moves a database
// under the old name to the new one when the server starts.
const (
	dbFileName       = "milepost.db"
	legacyDBFileName = "fuda.db"
)

// dbSidecars are the files SQLite keeps next to the database in WAL mode. They
// belong to the database by name, so they move with it.
var dbSidecars = []string{"-wal", "-shm"}

// RenameLegacyDB renames fuda.db (and its -wal and -shm files) in dataDir to
// milepost.db when only the old name is there, and reports whether it did. It
// must run before the database is opened and while no other server uses the
// directory.
//
// When both names are there it refuses with an error instead of guessing:
// starting on the wrong one would look like lost or rolled back data.
func RenameLegacyDB(dataDir string) (bool, error) {
	nu := filepath.Join(dataDir, dbFileName)
	old := filepath.Join(dataDir, legacyDBFileName)
	nuExists, err := exists(nu)
	if err != nil {
		return false, err
	}
	oldFiles, err := existing(old)
	if err != nil {
		return false, err
	}
	if nuExists {
		if len(oldFiles) == 0 {
			return false, nil
		}
		return false, fmt.Errorf("data directory %s holds both %s and %s (or its -wal/-shm files), so it is not clear which database is current: stop every milepost server, move the older one out of the directory, and start again", dataDir, dbFileName, legacyDBFileName+"*")
	}
	if oldExists, err := exists(old); err != nil || !oldExists {
		return false, err
	}
	// The sidecars move first and the database last. A run that stops halfway
	// leaves fuda.db in place, so the next start sees the old name again and
	// finishes the rest.
	for _, s := range dbSidecars {
		from, to := old+s, nu+s
		fromExists, err := exists(from)
		if err != nil {
			return false, err
		}
		if !fromExists {
			continue
		}
		toExists, err := exists(to)
		if err != nil {
			return false, err
		}
		if toExists {
			// os.Rename would replace it, and a WAL file that belongs to some
			// other database must not be dropped or applied to this one.
			return false, fmt.Errorf("cannot rename %s to %s in %s: %s already exists; move it out of the directory and start again", legacyDBFileName+s, dbFileName+s, dataDir, dbFileName+s)
		}
		if err := os.Rename(from, to); err != nil {
			return false, fmt.Errorf("rename %s to %s: %w", from, to, err)
		}
	}
	if err := os.Rename(old, nu); err != nil {
		return false, fmt.Errorf("rename %s to %s: %w", old, nu, err)
	}
	return true, nil
}

// existing returns which of base and its sidecars exist.
func existing(base string) ([]string, error) {
	var found []string
	for _, s := range append([]string{""}, dbSidecars...) {
		ok, err := exists(base + s)
		if err != nil {
			return nil, err
		}
		if ok {
			found = append(found, base+s)
		}
	}
	return found, nil
}

func exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}
