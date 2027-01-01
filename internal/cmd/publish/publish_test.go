package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/updater/release"
)

type fakeStore struct {
	files map[string][]byte
	puts  []string
	// failPut breaks the upload of this name.
	failPut string
}

func (s *fakeStore) list(context.Context) ([]string, error) {
	return slices.Collect(maps.Keys(s.files)), nil
}

func (s *fakeStore) get(_ context.Context, name string) ([]byte, error) {
	b, ok := s.files[name]
	if !ok {
		return nil, errors.New("not found")
	}
	return b, nil
}

func (s *fakeStore) put(_ context.Context, name string, content []byte) error {
	if name == s.failPut {
		return errors.New("upload broke off")
	}
	s.files[name] = content
	s.puts = append(s.puts, name)
	return nil
}

func (s *fakeStore) remove(_ context.Context, name string) error {
	delete(s.files, name)
	return nil
}

func commitNo(i int) string { return fmt.Sprintf("%040x", i) }

// historyTo is the history of main at commit n, newest first.
func historyTo(n int) []string {
	var h []string
	for i := n; i > 0; i-- {
		h = append(h, commitNo(i))
	}
	return h
}

func buildNo(i int) build {
	return build{
		manifest: release.Manifest{Commit: commitNo(i), Sequence: i, Version: "v", Protocol: 4},
		binaries: map[string][]byte{"linux-amd64": []byte("linux"), "darwin-arm64": []byte("darwin")},
	}
}

func newPublisher(t *testing.T) (publisher, *fakeStore) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeStore{files: map[string][]byte{}}
	return publisher{
		store: s, private: []ed25519.PrivateKey{priv}, public: []ed25519.PublicKey{pub},
		now: func() time.Time { return time.Unix(0, 0) }, log: io.Discard,
	}, s
}

func latest(t *testing.T, p publisher, s *fakeStore) int {
	t.Helper()
	m, err := release.Open(s.files["latest.json"], s.files["latest.json.sig"], p.public)
	if err != nil {
		t.Fatal(err)
	}
	return m.Sequence
}

func TestPublishedBuildPassesTheCheck(t *testing.T) {
	p, s := newPublisher(t)
	if err := p.publish(t.Context(), buildNo(3), historyTo(3)); err != nil {
		t.Fatal(err)
	}
	// A machine takes the manifest as the sign that the build is complete.
	if got := s.puts[3]; got != commitNo(3)+".json" {
		t.Errorf("the manifest is not the last file of the build: %v", s.puts)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := s.files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	for _, commit := range []string{release.Latest, commitNo(3)} {
		out := t.TempDir()
		if err := check(t.Context(), srv.URL+"/", commit, out, p.public, io.Discard); err != nil {
			t.Fatalf("check(%s): %v", commit, err)
		}
		if b, err := os.ReadFile(filepath.Join(out, "milepost-darwin-arm64")); err != nil || string(b) != "darwin" {
			t.Errorf("unpacked = %q, %v", b, err)
		}
	}

	if err := check(t.Context(), srv.URL+"/", commitNo(9), "", p.public, io.Discard); err == nil {
		t.Error("a build that is not published passed")
	}
	// The signed manifest of one commit under the name of another.
	s.files[commitNo(4)+".json"], s.files[commitNo(4)+".json.sig"] = s.files["latest.json"], s.files["latest.json.sig"]
	if err := check(t.Context(), srv.URL+"/", commitNo(4), "", p.public, io.Discard); !errors.Is(err, release.ErrCommit) {
		t.Errorf("check() = %v, want ErrCommit", err)
	}
	name := release.BinaryName(commitNo(3), "linux-amd64")
	s.files[name] = s.files[name][:5]
	if err := check(t.Context(), srv.URL+"/", commitNo(3), "", p.public, io.Discard); !errors.Is(err, release.ErrSize) {
		t.Errorf("check() = %v, want ErrSize", err)
	}
}

func TestLatestNeverGoesBack(t *testing.T) {
	p, s := newPublisher(t)
	for _, n := range []int{5, 4} {
		if err := p.publish(t.Context(), buildNo(n), historyTo(n)); err != nil {
			t.Fatal(err)
		}
	}
	if got := latest(t, p, s); got != 5 {
		t.Errorf("latest = %d after an older commit, want 5", got)
	}
	if _, ok := s.files[commitNo(4)+".json"]; !ok {
		t.Error("the older commit was not published")
	}
	if err := p.publish(t.Context(), buildNo(6), historyTo(6)); err != nil {
		t.Fatal(err)
	}
	if got := latest(t, p, s); got != 6 {
		t.Errorf("latest = %d, want 6", got)
	}
}

func TestBrokenLatestIsReplaced(t *testing.T) {
	p, s := newPublisher(t)
	s.files["latest.json"] = []byte(`{"format":1,"sequence":999}`)
	s.files["latest.json.sig"] = []byte("bad\n")
	if err := p.publish(t.Context(), buildNo(5), historyTo(5)); err != nil {
		t.Fatal(err)
	}
	if got := latest(t, p, s); got != 5 {
		t.Errorf("latest = %d, want 5", got)
	}
}

func TestSecondRunOfACommit(t *testing.T) {
	p, s := newPublisher(t)
	// The first run breaks off before the manifest, and the next one completes it.
	s.failPut = commitNo(5) + ".json"
	if err := p.publish(t.Context(), buildNo(5), historyTo(5)); err == nil {
		t.Fatal("publish succeeded")
	}
	if _, ok := s.files["latest.json"]; ok {
		t.Error("latest names a build that is not complete")
	}
	s.failPut = ""
	if err := p.publish(t.Context(), buildNo(5), historyTo(5)); err != nil {
		t.Fatal(err)
	}
	// A complete build is not replaced.
	s.puts = nil
	again := buildNo(5)
	again.binaries["linux-amd64"] = []byte("another build")
	if err := p.publish(t.Context(), again, historyTo(5)); err != nil {
		t.Fatal(err)
	}
	if len(s.puts) != 0 {
		t.Errorf("uploaded again: %v", s.puts)
	}
}

func TestUnknownSigningKeyPublishesNothing(t *testing.T) {
	p, s := newPublisher(t)
	other, _ := newPublisher(t)
	p.private = append(p.private, other.private...)
	if err := p.publish(t.Context(), buildNo(1), historyTo(1)); !errors.Is(err, release.ErrSignature) {
		t.Fatalf("publish() = %v, want ErrSignature", err)
	}
	if len(s.files) != 0 {
		t.Errorf("published %v", s.puts)
	}
}

func TestOldBuildsAreRemoved(t *testing.T) {
	p, s := newPublisher(t)
	// Odd commits only, as not every commit has a build. 200 is newer than the
	// commit of this run, whose history does not have it.
	for i := 1; i < 2*keepCommits+2; i += 2 {
		for _, suffix := range []string{".json", ".json.sig", "-linux-amd64.gz", "-darwin-arm64.gz"} {
			s.files[commitNo(i)+suffix] = nil
		}
	}
	newer := commitNo(9999) + ".json"
	s.files[newer], s.files["notes.txt"] = nil, nil
	n := 2*keepCommits + 2
	if err := p.publish(t.Context(), buildNo(n), historyTo(n)); err != nil {
		t.Fatal(err)
	}
	// 150 were there besides commit 1, and one came in.
	for _, gone := range []int{1, 3} {
		for name := range s.files {
			if strings.HasPrefix(name, commitNo(gone)) {
				t.Errorf("%s is still there", name)
			}
		}
	}
	for _, name := range []string{commitNo(5) + ".json", commitNo(n) + ".json", newer, "notes.txt", "latest.json"} {
		if _, ok := s.files[name]; !ok {
			t.Errorf("%s is gone", name)
		}
	}
}

func TestManifestFor(t *testing.T) {
	info := func(commit string, clean bool) []byte {
		b, err := json.Marshal(map[string]any{"version": "v1", "commit": commit, "clean": clean, "protocol": 4})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	m, err := manifestFor(info(commitNo(3), true), historyTo(3), "feat: x\n\nbody")
	if err != nil {
		t.Fatal(err)
	}
	if m.Commit != commitNo(3) || m.Sequence != 3 || m.Version != "v1" || m.Protocol != 4 || m.Subject != "feat: x" {
		t.Errorf("manifest = %+v", m)
	}
	if _, err := manifestFor(info(commitNo(2), true), historyTo(3), ""); err == nil {
		t.Error("a binary of another commit passed")
	}
	if _, err := manifestFor(info(commitNo(3), false), historyTo(3), ""); err == nil {
		t.Error("a build with local changes passed")
	}
}

func TestSubject(t *testing.T) {
	for message, want := range map[string]string{
		"fix(web): a\n\nlong text":                                   "fix(web): a",
		"Merge pull request #12 from me/branch\n\nfeat: the title\n": "feat: the title",
		"Merge pull request #12 from me/branch":                      "Merge pull request #12 from me/branch",
	} {
		if got := subject(message); got != want {
			t.Errorf("subject(%q) = %q, want %q", message, got, want)
		}
	}
}

func TestKeyRoundTrip(t *testing.T) {
	var private, public bytes.Buffer
	if err := newKey(&private, &public); err != nil {
		t.Fatal(err)
	}
	keys, err := signingKeys(private.String(), "")
	if err != nil || len(keys) != 1 {
		t.Fatalf("signingKeys() = %d keys, %v", len(keys), err)
	}
	want := base64.StdEncoding.EncodeToString(keys[0].Public().(ed25519.PublicKey))
	if !strings.Contains(public.String(), want) {
		t.Errorf("public key = %q, want %s", public.String(), want)
	}
	if _, err := signingKeys("", ""); err == nil {
		t.Error("no key passed")
	}
	if _, err := signingKeys("secret!"); err == nil || strings.Contains(err.Error(), "secret!") {
		t.Errorf("signingKeys() = %v, want an error without the value", err)
	}
}
