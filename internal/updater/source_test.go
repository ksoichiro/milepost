package updater

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ksoichiro/milepost/internal/updater/release"
)

const testPlatform = "test-arch"

// builds is a release page with its own key.
type builds struct {
	mu     sync.Mutex
	files  map[string][]byte
	gets   []string
	signer ed25519.PrivateKey
	src    Source
}

func newBuilds(t *testing.T) *builds {
	t.Helper()
	pub, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := &builds{files: map[string][]byte{}, signer: signer}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		b.mu.Lock()
		defer b.mu.Unlock()
		b.gets = append(b.gets, name)
		content, ok := b.files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(content)
	}))
	t.Cleanup(srv.Close)
	b.src = Source{URL: srv.URL, Keys: []ed25519.PublicKey{pub}, Client: srv.Client()}
	return b
}

func sha(c string) string { return strings.Repeat(c, 40) }

// publish adds a build whose binary has the given content, and makes it the
// latest one.
func (b *builds) publish(t *testing.T, commit, version, content string, sequence int) release.Manifest {
	t.Helper()
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write([]byte(content))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(gz.Bytes())
	name := release.BinaryName(commit, testPlatform)
	m := release.Manifest{
		Format: release.Format, Commit: commit, Sequence: sequence, Version: version, Subject: "feat: " + version, Protocol: 4,
		Files: map[string]release.File{testPlatform: {Name: name, SHA256: hex.EncodeToString(sum[:]), Size: int64(gz.Len())}},
	}
	b.files[name] = gz.Bytes()
	b.sign(t, commit, m)
	b.sign(t, release.Latest, m)
	return m
}

func (b *builds) sign(t *testing.T, name string, m release.Manifest) {
	t.Helper()
	j, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	b.files[release.ManifestName(name)] = j
	b.files[release.SignatureName(name)] = release.Sign(j, b.signer)
}

func TestSourceDownload(t *testing.T) {
	t.Parallel()
	b := newBuilds(t)
	b.publish(t, sha("a"), "v2", "the binary", 2)
	m, err := b.src.Manifest(t.Context(), sha("a"))
	if err != nil {
		t.Fatal(err)
	}
	latest, err := b.src.Latest(t.Context())
	if err != nil || latest.Commit != sha("a") {
		t.Errorf("Latest = %+v, %v", latest, err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "milepost")
	if err := b.src.Download(t.Context(), m, testPlatform, path); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "the binary" {
		t.Errorf("content = %q", got)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v", fi.Mode())
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
	if err := b.src.Download(t.Context(), m, "plan9-mips", path); err == nil {
		t.Error("a build without a file for the platform was accepted")
	}
}

func TestSourceRefusesAFalseFile(t *testing.T) {
	t.Parallel()
	c := sha("a")
	name := release.BinaryName(c, testPlatform)
	cases := map[string]struct {
		spoil func(t *testing.T, b *builds)
		want  error
	}{
		"missing build":   {func(_ *testing.T, b *builds) { clear(b.files) }, ErrNoBuild},
		"no signature":    {func(_ *testing.T, b *builds) { delete(b.files, release.SignatureName(c)) }, ErrNoBuild},
		"wrong signature": {func(_ *testing.T, b *builds) { b.files[release.SignatureName(c)] = []byte("AAAA\n") }, release.ErrSignature},
		"signed by another key": {func(t *testing.T, b *builds) {
			_, other, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			b.files[release.SignatureName(c)] = release.Sign(b.files[release.ManifestName(c)], other)
		}, release.ErrSignature},
		"manifest of another commit": {func(t *testing.T, b *builds) {
			b.publish(t, sha("b"), "v1", "old", 1)
			b.files[release.ManifestName(c)] = b.files[release.ManifestName(sha("b"))]
			b.files[release.SignatureName(c)] = b.files[release.SignatureName(sha("b"))]
		}, release.ErrCommit},
		"cut download": {func(_ *testing.T, b *builds) { b.files[name] = b.files[name][:5] }, release.ErrSize},
		"longer file":  {func(_ *testing.T, b *builds) { b.files[name] = append(b.files[name], 0) }, release.ErrSize},
		"wrong checksum": {func(_ *testing.T, b *builds) {
			f := bytes.Clone(b.files[name])
			f[len(f)-1] ^= 1
			b.files[name] = f
		}, release.ErrChecksum},
		"missing binary": {func(_ *testing.T, b *builds) { delete(b.files, name) }, ErrNoBuild},
	}
	for label, tc := range cases {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			b := newBuilds(t)
			b.publish(t, c, "v2", "the binary", 2)
			tc.spoil(t, b)
			path := filepath.Join(t.TempDir(), "milepost")
			m, err := b.src.Manifest(t.Context(), c)
			if err == nil {
				err = b.src.Download(t.Context(), m, testPlatform, path)
			}
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if _, err := os.Stat(path); err == nil {
				t.Error("a refused file was kept")
			}
		})
	}
}

// The name of a commit becomes a part of the address.
func TestSourceRefusesANameThatIsNoCommit(t *testing.T) {
	t.Parallel()
	b := newBuilds(t)
	for _, c := range []string{"", "latest", "abc1234", "../" + sha("a")[3:], strings.ToUpper(sha("a"))} {
		if _, err := b.src.Manifest(t.Context(), c); err == nil {
			t.Errorf("%q was accepted", c)
		}
	}
	if len(b.gets) != 0 {
		t.Errorf("fetched %v", b.gets)
	}
}

func TestSourceReportsAServerError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer srv.Close()
	_, err := Source{URL: srv.URL}.Latest(t.Context())
	if err == nil || errors.Is(err, ErrNoBuild) || !strings.Contains(err.Error(), "502") {
		t.Errorf("err = %v", err)
	}
}
