package images

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	pngHead   = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	jpgHead   = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00")
	gifHead   = []byte("GIF89a\x01\x00\x01\x00")
	gif87Head = []byte("GIF87a\x01\x00\x01\x00")
	webpHead  = []byte("RIFF\x24\x00\x00\x00WEBPVP8 ")
)

func TestSaveDetectsTypeFromBytes(t *testing.T) {
	s := New(t.TempDir())
	cases := []struct {
		name, ext, mt string
		data          []byte
	}{
		{"png", ".png", "image/png", pngHead},
		{"jpg", ".jpg", "image/jpeg", jpgHead},
		{"gif", ".gif", "image/gif", gifHead},
		{"gif87a", ".gif", "image/gif", gif87Head},
		{"webp", ".webp", "image/webp", webpHead},
	}
	for _, c := range cases {
		info, err := s.Save("s1", c.data)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !strings.HasSuffix(info.ID, c.ext) || info.MediaType != c.mt || info.Size != len(c.data) {
			t.Errorf("%s: got %+v", c.name, info)
		}
		if !idPattern.MatchString(info.ID) {
			t.Errorf("%s: id %q does not match pattern", c.name, info.ID)
		}
		got, mt, err := s.Open("s1", info.ID)
		if err != nil || mt != c.mt || !bytes.Equal(got, c.data) {
			t.Errorf("%s: open: %v %q", c.name, err, mt)
		}
	}
}

func TestSaveRefusesSVGAndEmptyAndText(t *testing.T) {
	s := New(t.TempDir())
	for name, data := range map[string][]byte{
		"svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
		"empty": nil,
		"text":  []byte("hello world"),
	} {
		if _, err := s.Save("s1", data); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestSaveRefusesOverLimit(t *testing.T) {
	s := New(t.TempDir())
	data := append(append([]byte{}, pngHead...), make([]byte, MaxBytes+1-len(pngHead))...)
	if _, err := s.Save("s1", data); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
	data = data[:MaxBytes]
	if _, err := s.Save("s1", data); err != nil {
		t.Fatalf("exactly the limit: %v", err)
	}
}

func TestSaveIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	a, err := s.Save("s1", pngHead)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Save("s1", pngHead)
	if err != nil || a != b {
		t.Fatalf("got %+v %+v %v", a, b, err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "agent-images", "s1"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries %v %v", entries, err)
	}
	if !s.Has("s1", a.ID) {
		t.Error("Has should be true")
	}
}

func TestOpenRejectsBadIDs(t *testing.T) {
	s := New(t.TempDir())
	hex := strings.Repeat("a", 64)
	for _, id := range []string{
		"../x", "a.png", strings.ToUpper(hex) + ".png", hex + ".svg", hex + ".png/", "",
	} {
		if _, _, err := s.Open("s1", id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("%q: got %v", id, err)
		}
		if s.Has("s1", id) {
			t.Errorf("%q: Has should be false", id)
		}
	}
}

func TestOpenAcrossSessions(t *testing.T) {
	s := New(t.TempDir())
	info, err := s.Save("A", pngHead)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Open("B", info.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	if s.Has("B", info.ID) {
		t.Error("Has should be false in B")
	}
}

func TestRemoveSession(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	info, err := s.Save("A", pngHead)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveSession("A"); err != nil {
		t.Fatal(err)
	}
	if s.Has("A", info.ID) {
		t.Error("image should be gone")
	}
	if err := s.RemoveSession("A"); err != nil {
		t.Fatalf("removing twice: %v", err)
	}
}

func TestTaskStoreRemoveAndList(t *testing.T) {
	dir := t.TempDir()
	s := NewTaskStore(dir)
	a, err := s.Save("t1", pngHead)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Save("t1", jpgHead)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "task-images", "t1", a.ID)); err != nil {
		t.Fatalf("file is not under task-images: %v", err)
	}
	files, err := s.List("t1")
	if err != nil || len(files) != 2 {
		t.Fatalf("List = %+v, %v", files, err)
	}
	if err := s.Remove("t1", a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("t1", a.ID); err != nil {
		t.Errorf("removing a missing image: %v", err)
	}
	if s.Has("t1", a.ID) || !s.Has("t1", b.ID) {
		t.Error("Remove took the wrong file")
	}
	if err := s.Remove("t1", "../x"); !errors.Is(err, ErrInvalidID) {
		t.Errorf("Remove with a bad id: %v", err)
	}
	if files, err := s.List("none"); err != nil || len(files) != 0 {
		t.Errorf("List of a missing task = %+v, %v", files, err)
	}
}

func TestSaveAgainRefreshesAge(t *testing.T) {
	dir := t.TempDir()
	s := NewTaskStore(dir)
	info, err := s.Save("t1", pngHead)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	path := filepath.Join(dir, "task-images", "t1", info.ID)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("t1", pngHead); err != nil {
		t.Fatal(err)
	}
	files, _ := s.List("t1")
	if len(files) != 1 || time.Since(files[0].ModTime) > time.Minute {
		t.Errorf("mod time not refreshed: %+v", files)
	}
}

func TestSessionIDGuard(t *testing.T) {
	s := New(t.TempDir())
	for _, sid := range []string{"", ".", "..", "a/b", `a\b`} {
		if _, err := s.Save(sid, pngHead); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Save(%q): got %v", sid, err)
		}
	}
}

func TestSaveSameBytesConcurrently(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := New(dir)
	const n = 16
	infos := make([]Info, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			infos[i], errs[i] = s.Save("s1", pngHead)
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil || infos[i] != infos[0] {
			t.Fatalf("save %d: %+v %v", i, infos[i], errs[i])
		}
	}
	// No temp file may be left behind.
	entries, err := os.ReadDir(filepath.Join(dir, "agent-images", "s1"))
	if err != nil || len(entries) != 1 || entries[0].Name() != infos[0].ID {
		t.Fatalf("entries %v %v", entries, err)
	}
	got, _, err := s.Open("s1", infos[0].ID)
	if err != nil || !bytes.Equal(got, pngHead) {
		t.Fatalf("open: %v", err)
	}
}

func TestMediaType(t *testing.T) {
	hash := strings.Repeat("a", 64)
	cases := map[string]string{
		hash + ".png":                    "image/png",
		hash + ".jpg":                    "image/jpeg",
		hash + ".gif":                    "image/gif",
		hash + ".webp":                   "image/webp",
		hash + ".svg":                    "",
		hash + ".PNG":                    "",
		hash:                             "",
		"":                               "",
		strings.Repeat("a", 63) + ".png": "",
		strings.Repeat("A", 64) + ".png": "",
		"../" + hash + ".png":            "",
	}
	for id, want := range cases {
		if got := MediaType(id); got != want {
			t.Errorf("MediaType(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestPendingStoreIsSeparateFromSessionStore(t *testing.T) {
	dir := t.TempDir()
	p := NewPendingStore(dir)
	info, err := p.Save("proj1", pngHead)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "agent-images-pending", "proj1", info.ID)); err != nil {
		t.Fatalf("not under agent-images-pending: %v", err)
	}
	if New(dir).Has("proj1", info.ID) {
		t.Error("session store sees a pending image")
	}
}

func TestAdoptMovesImage(t *testing.T) {
	dir := t.TempDir()
	pending, sessions := NewPendingStore(dir), New(dir)
	info, err := pending.Save("proj1", pngHead)
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.Adopt(pending, "proj1", "sess1", info.ID); err != nil {
		t.Fatal(err)
	}
	got, mt, err := sessions.Open("sess1", info.ID)
	if err != nil || mt != "image/png" || !bytes.Equal(got, pngHead) {
		t.Fatalf("open: %v %q", err, mt)
	}
	if pending.Has("proj1", info.ID) {
		t.Error("source image still exists")
	}
}

func TestAdoptErrors(t *testing.T) {
	dir := t.TempDir()
	pending, sessions := NewPendingStore(dir), New(dir)
	missing := strings.Repeat("b", 64) + ".png"
	if err := sessions.Adopt(pending, "proj1", "sess1", missing); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing source: %v", err)
	}
	if err := sessions.Adopt(pending, "proj1", "sess1", "../x"); !errors.Is(err, ErrInvalidID) {
		t.Errorf("invalid id: %v", err)
	}
	info, err := pending.Save("proj1", pngHead)
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.Adopt(pending, "proj1", "..", info.ID); !errors.Is(err, ErrInvalidID) {
		t.Errorf("invalid target session: %v", err)
	}
	if !pending.Has("proj1", info.ID) {
		t.Error("source removed although adopt failed")
	}
}

func TestSessions(t *testing.T) {
	s := New(t.TempDir())
	if got, err := s.Sessions(); err != nil || len(got) != 0 {
		t.Fatalf("no root: %v %v", got, err)
	}
	for _, sid := range []string{"s1", "s2"} {
		if _, err := s.Save(sid, pngHead); err != nil {
			t.Fatal(err)
		}
	}
	// A stray file under the root is not a session.
	if err := os.WriteFile(filepath.Join(s.root, "stray"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"s1", "s2"}) {
		t.Fatalf("got %v", got)
	}
}

func TestSessionsRootIsFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "agent-images"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir).Sessions(); err == nil {
		t.Fatal("want an error when the root is a file")
	}
}
