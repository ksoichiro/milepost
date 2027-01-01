package milepost

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func installUnits(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range SystemdUnits {
		b, err := serviceFiles.ReadFile("deploy/systemd/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSystemdUnitsChanged(t *testing.T) {
	t.Parallel()
	check := func(name, dir string, want bool) {
		t.Helper()
		if got, err := SystemdUnitsChanged(dir); err != nil || got != want {
			t.Errorf("%s: %v, %v; want %v", name, got, err, want)
		}
	}
	check("as installed", installUnits(t), false)

	dir := installUnits(t)
	if err := os.WriteFile(filepath.Join(dir, "milepost.service"), []byte("[Unit]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("another unit", dir, true)

	dir = installUnits(t)
	if err := os.Remove(filepath.Join(dir, "milepost-updater.path")); err != nil {
		t.Fatal(err)
	}
	check("from before the unit existed", dir, true)
}

// The list and the script that copies the units must not drift apart.
func TestSystemdUnitsAreTheOnesTheScriptCopies(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("scripts/vps.sh")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(b), "\nunits() {")
	body, _, ok2 := strings.Cut(rest, "\n}")
	if !ok || !ok2 {
		t.Fatal("units() not found in scripts/vps.sh")
	}
	for _, name := range SystemdUnits {
		if !strings.Contains(body, "deploy/systemd/"+name) {
			t.Errorf("units() does not copy %s", name)
		}
	}
	if got := strings.Count(body, "deploy/systemd/"); got != len(SystemdUnits) {
		t.Errorf("units() copies %d files, want %d", got, len(SystemdUnits))
	}
}

// Not parallel: the script reads its input from the environment.
func TestPlistsChanged(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	const label = "org.example.a&b"
	for _, sub := range []string{"bin", "it's <my> \"bin\""} {
		home := t.TempDir()
		installDir := filepath.Join(home, sub)
		t.Setenv("HOME", home)
		t.Setenv("INSTALL_DIR", installDir)
		t.Setenv("LAUNCHD_LABEL", label)
		if out, err := exec.Command(python, "scripts/install-plists.py").CombinedOutput(); err != nil {
			t.Fatalf("install-plists.py: %v\n%s", err, out)
		}
		dir := filepath.Join(home, "Library", "LaunchAgents")
		check := func(name string, want bool) {
			t.Helper()
			if got, err := PlistsChanged(dir, installDir, label); err != nil || got != want {
				t.Errorf("%s, %s: %v, %v; want %v", sub, name, got, err, want)
			}
		}
		check("as installed", false)
		if err := os.Remove(filepath.Join(dir, label+"-preview.plist")); err != nil {
			t.Fatal(err)
		}
		check("without the preview agent", false)
		if err := os.WriteFile(filepath.Join(dir, label+"-updater.plist"), []byte("<plist/>"), 0o600); err != nil {
			t.Fatal(err)
		}
		check("another updater agent", true)
	}
}
