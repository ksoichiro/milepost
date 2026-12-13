package legacyenv

import (
	"os"
	"testing"
)

func TestMigrateMovesOldNamesToNew(t *testing.T) {
	t.Setenv("FUDA_URL", "http://old")
	t.Setenv("FUDA_TOKEN", "")
	t.Setenv("MILEPOST_URL", "")
	t.Setenv("MILEPOST_TOKEN", "")
	_ = os.Unsetenv("MILEPOST_URL")
	_ = os.Unsetenv("MILEPOST_TOKEN")
	Migrate()
	if got := os.Getenv("MILEPOST_URL"); got != "http://old" {
		t.Errorf("MILEPOST_URL = %q", got)
	}
	if v, ok := os.LookupEnv("MILEPOST_TOKEN"); !ok || v != "" {
		t.Errorf("an empty FUDA_TOKEN must stay set and empty, got %q %v", v, ok)
	}
	if _, ok := os.LookupEnv("FUDA_URL"); ok {
		t.Error("the old name stays in the environment, so children would inherit it")
	}
}

func TestMigrateKeepsTheNewNameWhenBothAreSet(t *testing.T) {
	t.Setenv("FUDA_URL", "http://old")
	t.Setenv("MILEPOST_URL", "http://new")
	Migrate()
	if got := os.Getenv("MILEPOST_URL"); got != "http://new" {
		t.Errorf("MILEPOST_URL = %q, want the new name to win", got)
	}
	if _, ok := os.LookupEnv("FUDA_URL"); ok {
		t.Error("the old name stays in the environment")
	}
}

func TestMigrateLeavesOtherVariablesAlone(t *testing.T) {
	t.Setenv("NOT_FUDA_URL", "x")
	t.Setenv("FUDAX", "y")
	Migrate()
	if os.Getenv("NOT_FUDA_URL") != "x" || os.Getenv("FUDAX") != "y" {
		t.Error("unrelated variables changed")
	}
}
