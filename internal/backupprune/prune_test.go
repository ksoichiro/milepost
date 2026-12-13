package backupprune

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func touch(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestPruneKeepsNewestPerPeriod(t *testing.T) {
	data := t.TempDir()
	dir := filepath.Join(data, "backups")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	// Two backups on the same day: only the later one is the day's backup.
	early := touch(t, dir, "fuda-"+"20261124-033000.db")
	late := touch(t, dir, "fuda-"+"20261124-110000.db")
	// 20 consecutive days back: the first Daily=3 days stay by the daily rule.
	var old []string
	for i := 1; i <= 20; i++ {
		old = append(old, touch(t, dir, now.AddDate(0, 0, -i).Format("fuda-"+"20060102-")+"033000.db"))
	}
	other := touch(t, dir, "notes.txt")

	res, err := Prune(data, dir, Policy{Daily: 3, Weekly: 1, Monthly: 1}, now, false)
	if err != nil {
		t.Fatal(err)
	}
	if exists(early) {
		t.Error("earlier backup of the same day should go")
	}
	for _, p := range append([]string{late, other}, old[0], old[1]) {
		if !exists(p) {
			t.Errorf("%s should stay", p)
		}
	}
	// 2026-11-24 is a Tuesday: the week's newest is already kept, so the
	// 20th day back (11-04, week 45) is not special and goes.
	if exists(old[19]) {
		t.Error("old backup outside every window should go")
	}
	if len(res.Kept) == 0 || len(res.Removed) == 0 {
		t.Errorf("result = %+v", res)
	}
}

func TestPruneDryRunRemovesNothing(t *testing.T) {
	data := t.TempDir()
	dir := filepath.Join(data, "backups")
	_ = os.Mkdir(dir, 0o755)
	a := touch(t, dir, "fuda-"+"20260101-000000.db")
	b := touch(t, dir, "fuda-"+"20260102-000000.db")
	res, err := Prune(data, dir, Policy{Daily: 1}, time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 1 || res.Removed[0] != a || !exists(a) || !exists(b) {
		t.Errorf("res = %+v", res)
	}
}

func TestPruneGapDoesNotUseSlots(t *testing.T) {
	data := t.TempDir()
	dir := filepath.Join(data, "backups")
	_ = os.Mkdir(dir, 0o755)
	a := touch(t, dir, "fuda-"+"20260101-000000.db")
	b := touch(t, dir, "fuda-"+"20260601-000000.db")
	if _, err := Prune(data, dir, Policy{Daily: 2}, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), false); err != nil {
		t.Fatal(err)
	}
	if !exists(a) || !exists(b) {
		t.Error("days without backups must not count against the budget")
	}
}

func TestPruneReplacedFiles(t *testing.T) {
	data := t.TempDir()
	now := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	oldDB := touch(t, data, "fuda.db.replaced-20261001-000000")
	oldWAL := touch(t, data, "fuda.db-wal.replaced-20261001-000000")
	fresh := touch(t, data, "fuda.db.replaced-20261120-000000")
	live := touch(t, data, "fuda.db")
	if _, err := Prune(data, filepath.Join(data, "missing"), Policy{Daily: 1, ReplacedRetention: 30 * 24 * time.Hour}, now, false); err != nil {
		t.Fatal(err)
	}
	if exists(oldDB) || exists(oldWAL) || !exists(fresh) || !exists(live) {
		t.Error("only replaced files older than the retention should go")
	}
}

func TestPruneKeepsNewestEvenWhenAncient(t *testing.T) {
	data := t.TempDir()
	dir := filepath.Join(data, "backups")
	_ = os.Mkdir(dir, 0o755)
	a := touch(t, dir, "fuda-"+"20200101-000000.db")
	if _, err := Prune(data, dir, Policy{Daily: 1}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), false); err != nil {
		t.Fatal(err)
	}
	if !exists(a) {
		t.Error("the newest backup always stays")
	}
}

func TestValidate(t *testing.T) {
	if err := (Policy{}).Validate(); err == nil {
		t.Error("all zero must be rejected")
	}
	if err := (Policy{Daily: -1, Weekly: 1}).Validate(); err == nil {
		t.Error("negative must be rejected")
	}
	if err := Default().Validate(); err != nil {
		t.Error(err)
	}
}

func TestPruneCountsLegacyAndNewBackupNamesTogether(t *testing.T) {
	data := t.TempDir()
	dir := filepath.Join(data, "backups")
	_ = os.Mkdir(dir, 0o755)
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	// One day with a backup under each name: the later one, whatever its
	// name, is the day's backup.
	legacyEarly := touch(t, dir, "fuda-"+"20261124-033000.db")
	newLate := touch(t, dir, "milepost-"+"20261124-110000.db")
	newEarly := touch(t, dir, "milepost-"+"20261123-033000.db")
	legacyLate := touch(t, dir, "fuda-"+"20261123-110000.db")
	legacyOld := touch(t, dir, "fuda-"+"20261101-000000.db")
	newOld := touch(t, dir, "milepost-"+"20261102-000000.db")
	if _, err := Prune(data, dir, Policy{Daily: 2}, now, false); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{newLate, legacyLate} {
		if !exists(p) {
			t.Errorf("%s should stay as its day's newest backup", p)
		}
	}
	for _, p := range []string{legacyEarly, newEarly, legacyOld, newOld} {
		if exists(p) {
			t.Errorf("%s should go", p)
		}
	}
}

func TestPruneReplacedFilesUnderBothNames(t *testing.T) {
	data := t.TempDir()
	now := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	oldLegacy := touch(t, data, "fuda.db.replaced-20261001-000000")
	oldNew := touch(t, data, "milepost.db-shm.replaced-20261001-000000")
	fresh := touch(t, data, "milepost.db.replaced-20261120-000000")
	live := touch(t, data, "milepost.db")
	if _, err := Prune(data, filepath.Join(data, "missing"), Policy{Daily: 1, ReplacedRetention: 30 * 24 * time.Hour}, now, false); err != nil {
		t.Fatal(err)
	}
	if exists(oldLegacy) || exists(oldNew) || !exists(fresh) || !exists(live) {
		t.Error("replaced files of both names older than the retention should go, nothing else")
	}
}
