package updater

import (
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/updater/release"
)

// Repository is the page of the project on GitHub. Its releases hold the builds.
const Repository = "https://github.com/ksoichiro/milepost"

const (
	manifestTimeout = 30 * time.Second
	// A build is about 15 MB, so this is enough for a slow line and still ends a
	// download that hangs.
	downloadTimeout = 10 * time.Minute
	manifestLimit   = 64 << 10
)

// ErrNoBuild means that the commit has no published build.
var ErrNoBuild = errors.New("there is no published build")

// Source is where the published builds come from.
type Source struct {
	// URL is the folder of the files.
	URL string
	// Keys are the keys a build may be signed with.
	Keys   []ed25519.PublicKey
	Client *http.Client
}

// PublishedBuilds is the source of the builds that CI publishes.
func PublishedBuilds() Source {
	return Source{URL: Repository + "/releases/download/" + release.Tag, Keys: release.PublicKeys()}
}

// Latest returns the verified manifest of the newest build.
func (s Source) Latest(ctx context.Context) (release.Manifest, error) {
	m, sig, err := s.manifest(ctx, release.Latest)
	if err != nil {
		return release.Manifest{}, err
	}
	return release.Open(m, sig, s.Keys)
}

// Manifest returns the verified manifest of a commit.
func (s Source) Manifest(ctx context.Context, commit string) (release.Manifest, error) {
	if !FullSHA(commit) {
		return release.Manifest{}, fmt.Errorf("%q is not a full commit SHA", commit)
	}
	m, sig, err := s.manifest(ctx, commit)
	if err != nil {
		return release.Manifest{}, err
	}
	return release.OpenCommit(m, sig, s.Keys, commit)
}

func (s Source) manifest(ctx context.Context, name string) (manifest, signature []byte, err error) {
	ctx, cancel := context.WithTimeout(ctx, manifestTimeout)
	defer cancel()
	if manifest, err = s.small(ctx, release.ManifestName(name)); err != nil {
		return nil, nil, err
	}
	signature, err = s.small(ctx, release.SignatureName(name))
	return manifest, signature, err
}

// Download puts the checked and unpacked binary of a build at path. The
// compressed file stays next to it only while this runs.
func (s Source) Download(ctx context.Context, m release.Manifest, platform, path string) error {
	f, ok := m.Files[platform]
	if !ok {
		return fmt.Errorf("the build of %s has no file for %s", m.Commit, platform)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	// The name follows from the commit, so nothing in the manifest chooses what
	// is fetched.
	body, err := s.get(ctx, release.BinaryName(m.Commit, platform))
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()

	gz := path + ".gz"
	defer func() { _ = os.Remove(gz) }()
	// One byte more than expected is enough to see that the file is too long.
	if err := writeFile(gz, 0o644, io.LimitReader(body, f.Size+1)); err != nil {
		return fmt.Errorf("download %s: %w", f.Name, err)
	}
	in, err := os.Open(gz)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := f.Check(in); err != nil {
		return err
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return err
	}
	content, err := gzip.NewReader(in)
	if err != nil {
		return fmt.Errorf("unpack %s: %w", f.Name, err)
	}
	if err := writeFile(path, 0o755, content); err != nil {
		return fmt.Errorf("unpack %s: %w", f.Name, err)
	}
	return nil
}

func (s Source) small(ctx context.Context, name string) ([]byte, error) {
	body, err := s.get(ctx, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	b, err := io.ReadAll(io.LimitReader(body, manifestLimit+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", name, err)
	}
	if len(b) > manifestLimit {
		return nil, fmt.Errorf("download %s: larger than %d bytes", name, manifestLimit)
	}
	return b, nil
}

func (s Source) get(ctx context.Context, name string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	c := s.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", name, err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp.Body, nil
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %s", ErrNoBuild, name)
	}
	return nil, fmt.Errorf("download %s: %s", name, resp.Status)
}

// writeFile writes a new file and reports a full disk, which only shows when
// the file is closed or synced.
func writeFile(path string, mode os.FileMode, from io.Reader) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, from)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		// The mode above applies only to a new file, and the umask cuts it.
		err = os.Chmod(path, mode)
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

// FullSHA reports whether s is a full commit SHA, the only form that names a
// build.
func FullSHA(s string) bool {
	return len(s) == 40 && strings.Trim(s, "0123456789abcdef") == ""
}
