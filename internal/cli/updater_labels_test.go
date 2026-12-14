package cli

import (
	"path/filepath"
	"testing"

	"github.com/ksoichiro/milepost/internal/config"
)

func TestUpdaterAgentsUseConfiguredLabel(t *testing.T) {
	home := t.TempDir()
	plist, label, upd := updaterAgents(home, config.Updater{Label: "org.example.mp"})
	if label != "org.example.mp" || upd != "org.example.mp-updater" {
		t.Errorf("labels = %q %q", label, upd)
	}
	if want := filepath.Join(home, "Library", "LaunchAgents", "org.example.mp.plist"); plist != want {
		t.Errorf("plist = %q, want %q", plist, want)
	}
}

func TestUpdaterAgentsKeepAnExplicitPlist(t *testing.T) {
	plist, label, _ := updaterAgents(t.TempDir(), config.Updater{Label: "a.b", Plist: "/p/x.plist"})
	if plist != "/p/x.plist" || label != "a.b" {
		t.Errorf("got %q %q", plist, label)
	}
}
