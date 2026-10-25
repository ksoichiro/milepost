package preview

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRegistryRoundTrip(t *testing.T) {
	reg := Registry{Root: filepath.Join(t.TempDir(), "root")}
	e := Entry{Name: "a", Worktree: "/w/a", Port: 4001, PID: 42,
		StartedAt: time.Date(2026, 10, 25, 1, 2, 3, 0, time.UTC), Commit: "abc123"}
	if err := reg.Save(e); err != nil {
		t.Fatal(err)
	}
	got, err := reg.Load("a")
	if err != nil {
		t.Fatal(err)
	}
	if got != e {
		t.Errorf("Load = %+v, want %+v", got, e)
	}
	fi, err := os.Stat(filepath.Join(reg.Dir("a"), "preview.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", fi.Mode().Perm())
	}
	di, err := os.Stat(reg.Dir("a"))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %v, want 0700", di.Mode().Perm())
	}
	if err := reg.Remove("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Load("a"); !errors.Is(err, ErrNoPreview) {
		t.Errorf("Load after Remove err = %v, want ErrNoPreview", err)
	}
}

func TestRegistryLoadMissing(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	if _, err := reg.Load("nope"); !errors.Is(err, ErrNoPreview) {
		t.Errorf("err = %v, want ErrNoPreview", err)
	}
	if es, err := (Registry{Root: filepath.Join(t.TempDir(), "absent")}).List(); err != nil || len(es) != 0 {
		t.Errorf("List on absent root = %v, %v", es, err)
	}
}

func TestRegistryListSorted(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	for _, n := range []string{"b", "c", "a"} {
		if err := reg.Save(Entry{Name: n, Port: 1}); err != nil {
			t.Fatal(err)
		}
	}
	// A stray directory without preview.json must not break listing.
	if err := os.MkdirAll(filepath.Join(reg.Root, "stray"), 0o700); err != nil {
		t.Fatal(err)
	}
	es, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name)
	}
	if len(names) != 3 || names[0] != "a" || names[1] != "b" || names[2] != "c" {
		t.Errorf("names = %v", names)
	}
}

func TestRegistryPaths(t *testing.T) {
	reg := Registry{Root: "/r"}
	if reg.DataDir("n") != "/r/n/data" || reg.ConfigDir("n") != "/r/n/config" || reg.LogPath("n") != "/r/n/server.log" {
		t.Errorf("paths: %s %s %s", reg.DataDir("n"), reg.ConfigDir("n"), reg.LogPath("n"))
	}
}

func TestDefaultRegistry(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/xdg")
	if got := DefaultRegistry().Root; got != "/xdg/fuda-preview" {
		t.Errorf("Root = %q", got)
	}
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "/home/u")
	if got := DefaultRegistry().Root; got != "/home/u/.local/share/fuda-preview" {
		t.Errorf("Root = %q", got)
	}
}

func TestOrigin(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	t.Setenv("FUDA_PREVIEW_ORIGIN", "")
	if got := Origin(reg); got != "" {
		t.Errorf("none: %q", got)
	}
	if err := os.WriteFile(filepath.Join(reg.Root, "origin"), []byte("  https://file.example:8443  \nsecond\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Origin(reg); got != "https://file.example:8443" {
		t.Errorf("file: %q", got)
	}
	t.Setenv("FUDA_PREVIEW_ORIGIN", " https://env.example ")
	if got := Origin(reg); got != "https://env.example" {
		t.Errorf("env: %q", got)
	}
}

func TestPublicURL(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	e := Entry{Name: "n", Port: 4001}
	t.Setenv("FUDA_PREVIEW_ORIGIN", "")
	if got := PublicURL(reg, e); got != "http://127.0.0.1:4001/n/" {
		t.Errorf("local: %q", got)
	}
	t.Setenv("FUDA_PREVIEW_ORIGIN", "https://h.example:8443/")
	if got := PublicURL(reg, e); got != "https://h.example:8443/n/" {
		t.Errorf("origin: %q", got)
	}
}
