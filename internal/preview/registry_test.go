package preview

import (
	"encoding/json"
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

func TestRegistryListSkipsMismatchedNames(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	if err := reg.Save(Entry{Name: "ok", Port: 1}); err != nil {
		t.Fatal(err)
	}
	for dir, name := range map[string]string{"empty": "", "trav": "../x", "other": "ok"} {
		d := filepath.Join(reg.Root, dir)
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(Entry{Name: name, Port: 1})
		if err := os.WriteFile(filepath.Join(d, "preview.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	es, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || es[0].Name != "ok" {
		t.Errorf("List = %+v, want only ok", es)
	}
}

func TestRegistryRejectsInvalidNames(t *testing.T) {
	root := t.TempDir()
	reg := Registry{Root: filepath.Join(root, "reg")}
	for _, d := range []string{"reg", "x"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"", "../x", "A", "a/b", "."} {
		if err := reg.Remove(name); err == nil {
			t.Errorf("Remove(%q) = nil, want error", name)
		}
		if _, err := reg.Load(name); err == nil || errors.Is(err, ErrNoPreview) {
			t.Errorf("Load(%q) err = %v, want invalid-name error", name, err)
		}
		if err := reg.Save(Entry{Name: name}); err == nil {
			t.Errorf("Save(%q) = nil, want error", name)
		}
	}
	for _, p := range []string{reg.Root, filepath.Join(root, "x")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was touched: %v", p, err)
		}
	}
}

func TestRegistryPaths(t *testing.T) {
	reg := Registry{Root: "/r"}
	if reg.DataDir("n") != "/r/n/data" || reg.ConfigDir("n") != "/r/n/config" || reg.LogPath("n") != "/r/n/server.log" {
		t.Errorf("paths: %s %s %s", reg.DataDir("n"), reg.ConfigDir("n"), reg.LogPath("n"))
	}
}

func TestDefaultRegistry(t *testing.T) {
	t.Run("XDG_DATA_HOME, neither exists", func(t *testing.T) {
		xdg := t.TempDir()
		t.Setenv("XDG_DATA_HOME", xdg)
		if got, want := DefaultRegistry().Root, filepath.Join(xdg, "milepost-preview"); got != want {
			t.Errorf("Root = %q, want %q", got, want)
		}
	})
	t.Run("HOME, neither exists", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("XDG_DATA_HOME", "")
		t.Setenv("HOME", home)
		if got, want := DefaultRegistry().Root, filepath.Join(home, ".local", "share", "milepost-preview"); got != want {
			t.Errorf("Root = %q, want %q", got, want)
		}
	})
	t.Run("only the old fuda-preview exists", func(t *testing.T) {
		xdg := t.TempDir()
		t.Setenv("XDG_DATA_HOME", xdg)
		old := filepath.Join(xdg, "fuda-preview")
		if err := os.MkdirAll(old, 0o700); err != nil {
			t.Fatal(err)
		}
		if got := DefaultRegistry().Root; got != old {
			t.Errorf("Root = %q, want %q", got, old)
		}
	})
	t.Run("only the new milepost-preview exists", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("XDG_DATA_HOME", "")
		t.Setenv("HOME", home)
		nu := filepath.Join(home, ".local", "share", "milepost-preview")
		if err := os.MkdirAll(nu, 0o700); err != nil {
			t.Fatal(err)
		}
		if got := DefaultRegistry().Root; got != nu {
			t.Errorf("Root = %q, want %q", got, nu)
		}
	})
	t.Run("both exist", func(t *testing.T) {
		xdg := t.TempDir()
		t.Setenv("XDG_DATA_HOME", xdg)
		nu, old := filepath.Join(xdg, "milepost-preview"), filepath.Join(xdg, "fuda-preview")
		for _, d := range []string{nu, old} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if got := DefaultRegistry().Root; got != nu {
			t.Errorf("Root = %q, want %q", got, nu)
		}
	})
}

func TestOrigin(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	t.Setenv("MILEPOST_PREVIEW_ORIGIN", "")
	if got := Origin(reg); got != "" {
		t.Errorf("none: %q", got)
	}
	if err := os.WriteFile(filepath.Join(reg.Root, "origin"), []byte("  https://file.example:8443  \nsecond\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Origin(reg); got != "https://file.example:8443" {
		t.Errorf("file: %q", got)
	}
	t.Setenv("MILEPOST_PREVIEW_ORIGIN", " https://env.example ")
	if got := Origin(reg); got != "https://env.example" {
		t.Errorf("env: %q", got)
	}
}

func TestPublicURL(t *testing.T) {
	reg := Registry{Root: t.TempDir()}
	e := Entry{Name: "n", Port: 4001}
	t.Setenv("MILEPOST_PREVIEW_ORIGIN", "")
	if got := PublicURL(reg, e); got != "http://127.0.0.1:4001/n/" {
		t.Errorf("local: %q", got)
	}
	t.Setenv("MILEPOST_PREVIEW_ORIGIN", "https://h.example:8443/")
	if got := PublicURL(reg, e); got != "https://h.example:8443/n/" {
		t.Errorf("origin: %q", got)
	}
}
