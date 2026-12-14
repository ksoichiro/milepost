package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func legacyEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	return home
}

func TestDataDirDefaultsToMilepost(t *testing.T) {
	home := legacyEnv(t)
	writeFile(t, filepath.Join(home, ".local", "share", "fuda", "fuda.db"))
	if got, want := defaultDataDir(), filepath.Join(home, ".local", "share", "milepost"); got != want {
		t.Fatalf("defaultDataDir() = %q, want %q", got, want)
	}
}

func TestConfigFilePathIsMilepost(t *testing.T) {
	home := legacyEnv(t)
	writeFile(t, filepath.Join(home, ".config", "fuda", "config.toml"))
	if got, want := configFilePath(), filepath.Join(home, ".config", "milepost", "config.toml"); got != want {
		t.Fatalf("configFilePath() = %q, want %q", got, want)
	}
}

func TestStateDirFallsBackToLegacy(t *testing.T) {
	home := legacyEnv(t)
	if got, want := Default().Agent.WorktreeDir, filepath.Join(home, ".milepost", "worktrees"); got != want {
		t.Fatalf("worktree dir = %q, want %q", got, want)
	}
	if err := os.MkdirAll(filepath.Join(home, ".fuda", "worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	d := Default()
	if want := filepath.Join(home, ".fuda", "worktrees"); d.Agent.WorktreeDir != want {
		t.Fatalf("worktree dir = %q, want legacy %q", d.Agent.WorktreeDir, want)
	}
	if want := filepath.Join(home, ".fuda", "repos"); d.Repos.Dir != want {
		t.Fatalf("repos dir = %q, want legacy %q", d.Repos.Dir, want)
	}
}

func TestUpdaterLabel(t *testing.T) {
	legacyEnv(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Updater.Label != "com.ksoichiro.milepost" {
		t.Errorf("default Label = %q", c.Updater.Label)
	}
	t.Setenv("MILEPOST_UPDATER_LABEL", "org.example.mp")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Updater.Label != "org.example.mp" {
		t.Errorf("Label = %q, want the env value", c.Updater.Label)
	}
}
