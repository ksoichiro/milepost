// Package backupprune applies the retention policy to the database copies that
// accumulate in <data dir>/backups and next to milepost.db.
package backupprune

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// Policy says which copies stay. Daily, Weekly and Monthly are counts of
// periods that have a backup: the newest backup of each of the last Daily
// days, Weekly ISO weeks and Monthly months is kept, and the union of the
// three is the keep set. A period without any backup does not use up a slot,
// so a long gap does not push the older backups out.
type Policy struct {
	Daily, Weekly, Monthly int
	// ReplacedRetention is how long a milepost.db.replaced-* (or legacy
	// fuda.db.replaced-*) file left by "milepost data restore" stays. Zero
	// keeps them forever.
	ReplacedRetention time.Duration
}

// Default keeps about 34 backups, which is roughly 6 GiB at 180 MB each.
func Default() Policy {
	return Policy{Daily: 14, Weekly: 8, Monthly: 12, ReplacedRetention: 30 * 24 * time.Hour}
}

// Validate rejects a policy that would delete every backup.
func (p Policy) Validate() error {
	if p.Daily < 0 || p.Weekly < 0 || p.Monthly < 0 || p.ReplacedRetention < 0 {
		return errors.New("backup retention values must not be negative")
	}
	if p.Daily+p.Weekly+p.Monthly == 0 {
		return errors.New("backup retention needs at least one of daily, weekly and monthly above zero")
	}
	return nil
}

// Result lists what a run kept and removed, as full paths.
type Result struct {
	Kept    []string
	Removed []string
}

// The names Store.Backup and datarestore.Restore write. Builds from before the
// rename wrote fuda-* and fuda.db.*, and those copies are pruned the same way.
var (
	backupName   = regexp.MustCompile(`^(?:milepost|fuda)-(\d{8}-\d{6})\.db$`)
	replacedName = regexp.MustCompile(`^(?:milepost|fuda)\.db(?:-wal|-shm)?\.replaced-(\d{8}-\d{6})$`)
)

const stampLayout = "20060102-150405"

type entry struct {
	path string
	at   time.Time
}

// Prune removes the backups in backupDir that the policy does not keep and the
// replaced-* files in dataDir that are older than ReplacedRetention. With
// dryRun it only reports. Files whose names do not match are never touched,
// and the newest backup always stays.
func Prune(dataDir, backupDir string, p Policy, now time.Time, dryRun bool) (Result, error) {
	if err := p.Validate(); err != nil {
		return Result{}, err
	}
	backups, err := scan(backupDir, backupName)
	if err != nil {
		return Result{}, err
	}
	var res Result
	keep := keepSet(backups, p)
	for _, e := range backups {
		if keep[e.path] {
			res.Kept = append(res.Kept, e.path)
		} else {
			res.Removed = append(res.Removed, e.path)
		}
	}
	replaced, err := scan(dataDir, replacedName)
	if err != nil {
		return Result{}, err
	}
	for _, e := range replaced {
		if p.ReplacedRetention > 0 && now.Sub(e.at) > p.ReplacedRetention {
			res.Removed = append(res.Removed, e.path)
		} else {
			res.Kept = append(res.Kept, e.path)
		}
	}
	if dryRun {
		return res, nil
	}
	var errs []error
	for _, path := range res.Removed {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return res, errors.Join(errs...)
}

// scan returns the matching files of dir, newest first. A missing directory is
// empty, since nothing has been backed up yet.
func scan(dir string, re *regexp.Regexp) ([]entry, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var out []entry
	for _, d := range ents {
		m := re.FindStringSubmatch(d.Name())
		if m == nil || d.IsDir() {
			continue
		}
		at, err := time.Parse(stampLayout, m[1])
		if err != nil {
			continue
		}
		out = append(out, entry{path: filepath.Join(dir, d.Name()), at: at})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.After(out[j].at) })
	return out, nil
}

// keepSet walks the backups newest first and keeps the first one of each
// period until the period budget is used up.
func keepSet(backups []entry, p Policy) map[string]bool {
	keep := map[string]bool{}
	if len(backups) > 0 {
		keep[backups[0].path] = true
	}
	mark := func(limit int, key func(time.Time) string) {
		seen := map[string]bool{}
		for _, e := range backups {
			if len(seen) >= limit {
				return
			}
			k := key(e.at)
			if seen[k] {
				continue
			}
			seen[k] = true
			keep[e.path] = true
		}
	}
	mark(p.Daily, func(t time.Time) string { return t.Format("2006-01-02") })
	mark(p.Weekly, func(t time.Time) string {
		y, w := t.ISOWeek()
		return fmt.Sprintf("%d-W%02d", y, w)
	})
	mark(p.Monthly, func(t time.Time) string { return t.Format("2006-01") })
	return keep
}
