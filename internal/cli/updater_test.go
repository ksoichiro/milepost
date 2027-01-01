package cli

import (
	"bytes"
	"os"
	"runtime"
	"testing"

	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/updater"
)

func TestUpdateService(t *testing.T) {
	if got := updateService("linux", "/home/x", config.Updater{}); got != (updater.Systemd{Unit: "milepost.service"}) {
		t.Errorf("linux: %+v", got)
	}
	l, ok := updateService("darwin", "/Users/x", config.Updater{Label: "a.b"}).(updater.Launchd)
	if !ok || l.Label != "a.b" || l.UpdaterLabel != "a.b-updater" || l.Plist != "/Users/x/Library/LaunchAgents/a.b.plist" {
		t.Errorf("darwin: %+v, %v", l, ok)
	}
}

// scripts/vps-remote.sh has the same folder, so that make rollback-vps undoes an
// update from the web UI.
func TestUpdateStateDir(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	if got := updateStateDir("/home/x"); got != "/home/x/.local/state/milepost" {
		t.Errorf("default = %q", got)
	}
	t.Setenv("XDG_STATE_HOME", "/state")
	if got := updateStateDir("/home/x"); got != "/state/milepost" {
		t.Errorf("with XDG_STATE_HOME = %q", got)
	}
}

func TestUpdaterOptions(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir()}
	if o := updaterOptions(cfg); o != nil {
		t.Errorf("off: %+v, want nil", o)
	}
	cfg.Updater.Enabled = true
	t.Setenv("HOME", t.TempDir())
	o := updaterOptions(cfg)
	if o == nil || o.Dir != cfg.UpdaterDir() || o.Source.URL != updater.PublishedBuilds().URL || o.ServiceManager == "" {
		t.Fatalf("on: %+v", o)
	}
	// Nothing is installed in an empty home. The server needs every systemd unit,
	// so a missing one counts as changed. A launchd agent can be left out on purpose.
	want := runtime.GOOS != "darwin"
	if changed, err := o.ServiceFilesChanged(); changed != want || err != nil {
		t.Errorf("service files changed = %v, %v; want %v", changed, err, want)
	}
}

// The unit of `once` runs at each boot, also where the update is off. The
// launchd agent is only installed by who wants it, so it says what is missing.
func TestUpdaterCommandsWhenOff(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("MILEPOST_DATA_DIR", home)
	t.Setenv("MILEPOST_TOKEN_FILE", "")
	t.Setenv("MILEPOST_UPDATER_ENABLED", "false")
	for _, use := range []string{"once", "run"} {
		cmd := newUpdaterCmd()
		cmd.SetArgs([]string{use})
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		if err := cmd.Execute(); (err != nil) != (use == "run") {
			t.Errorf("%s: err = %v", use, err)
		}
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Errorf("files = %v, %v; want none", files, err)
	}
}
