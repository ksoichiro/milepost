package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ksoichiro/milepost/internal/config"
)

func writeAgent(t *testing.T, home, label string) string {
	t.Helper()
	dir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, label+".plist")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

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

func TestUpdaterAgentsFallBackToTheOldLabel(t *testing.T) {
	home := t.TempDir()
	old := writeAgent(t, home, "com.ksoichiro.fuda")
	plist, label, upd := updaterAgents(home, config.Updater{Label: "com.ksoichiro.milepost"})
	if label != "com.ksoichiro.fuda" || upd != "com.ksoichiro.fuda-updater" || plist != old {
		t.Errorf("got %q %q %q, want the agents registered before the rename", plist, label, upd)
	}
}

func TestUpdaterAgentsPreferTheNewLabelWhenRegistered(t *testing.T) {
	home := t.TempDir()
	writeAgent(t, home, "com.ksoichiro.fuda")
	nu := writeAgent(t, home, "com.ksoichiro.milepost")
	plist, label, _ := updaterAgents(home, config.Updater{Label: "com.ksoichiro.milepost"})
	if label != "com.ksoichiro.milepost" || plist != nu {
		t.Errorf("got %q %q", plist, label)
	}
}

func TestUpdaterAgentsKeepAnExplicitPlist(t *testing.T) {
	home := t.TempDir()
	writeAgent(t, home, "com.ksoichiro.fuda")
	plist, label, _ := updaterAgents(home, config.Updater{Label: "a.b", Plist: "/p/x.plist"})
	if plist != "/p/x.plist" || label != "a.b" {
		t.Errorf("got %q %q", plist, label)
	}
}
