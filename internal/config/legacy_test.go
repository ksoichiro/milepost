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
	if got, want := defaultDataDir(), filepath.Join(home, ".local", "share", "milepost"); got != want {
		t.Fatalf("defaultDataDir() = %q, want %q", got, want)
	}
}

func TestDataDirKeepsLegacyDirWithDatabase(t *testing.T) {
	home := legacyEnv(t)
	old := filepath.Join(home, ".local", "share", "fuda")
	writeFile(t, filepath.Join(old, "fuda.db"))
	if got := defaultDataDir(); got != old {
		t.Fatalf("defaultDataDir() = %q, want legacy %q so the update does not start on an empty database", got, old)
	}
}

func TestDataDirPrefersMilepostWhenItHoldsTheDatabase(t *testing.T) {
	home := legacyEnv(t)
	writeFile(t, filepath.Join(home, ".local", "share", "fuda", "fuda.db"))
	nu := filepath.Join(home, ".local", "share", "milepost")
	writeFile(t, filepath.Join(nu, "fuda.db"))
	if got := defaultDataDir(); got != nu {
		t.Fatalf("defaultDataDir() = %q, want %q", got, nu)
	}
}

func TestDataDirIgnoresEmptyLegacyDir(t *testing.T) {
	home := legacyEnv(t)
	if err := os.MkdirAll(filepath.Join(home, ".local", "share", "fuda"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := defaultDataDir(), filepath.Join(home, ".local", "share", "milepost"); got != want {
		t.Fatalf("defaultDataDir() = %q, want %q", got, want)
	}
}

func TestDataDirHonorsXDGWithLegacyFallback(t *testing.T) {
	legacyEnv(t)
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	if got, want := defaultDataDir(), filepath.Join(xdg, "milepost"); got != want {
		t.Fatalf("defaultDataDir() = %q, want %q", got, want)
	}
	writeFile(t, filepath.Join(xdg, "fuda", "fuda.db"))
	if got, want := defaultDataDir(), filepath.Join(xdg, "fuda"); got != want {
		t.Fatalf("defaultDataDir() = %q, want legacy %q", got, want)
	}
}

func TestConfigFilePathFallsBackToLegacy(t *testing.T) {
	home := legacyEnv(t)
	if got, want := configFilePath(), filepath.Join(home, ".config", "milepost", "config.toml"); got != want {
		t.Fatalf("configFilePath() = %q, want %q", got, want)
	}
	old := filepath.Join(home, ".config", "fuda", "config.toml")
	writeFile(t, old)
	if got := configFilePath(); got != old {
		t.Fatalf("configFilePath() = %q, want legacy %q", got, old)
	}
	nu := filepath.Join(home, ".config", "milepost", "config.toml")
	writeFile(t, nu)
	if got := configFilePath(); got != nu {
		t.Fatalf("configFilePath() = %q, want %q", got, nu)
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
