package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/ksoichiro/milepost/internal/updater/release"
)

// check downloads a published build without a login, as a machine would, and
// verifies it. With out, it also unpacks the binaries there. A platform that the
// manifest does not name is only reported: the build can be older than the
// support for it, and the skew job runs such builds.
func check(ctx context.Context, base, commit, out string, keys []ed25519.PublicKey, log io.Writer) error {
	raw, err := download(ctx, base+release.ManifestName(commit), 1<<20)
	if err != nil {
		return err
	}
	sig, err := download(ctx, base+release.SignatureName(commit), 1<<20)
	if err != nil {
		return err
	}
	var m release.Manifest
	if commit == release.Latest {
		m, err = release.Open(raw, sig, keys)
	} else {
		m, err = release.OpenCommit(raw, sig, keys, commit)
	}
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(log, "%s\nsequence %d, version %s, protocol %d, built %s\n%s\n", m.Commit, m.Sequence, m.Version, m.Protocol, m.BuiltAt, m.Subject)
	found := false
	for _, platform := range release.Platforms {
		f, ok := m.Files[platform]
		if !ok {
			_, _ = fmt.Fprintf(log, "%s: not in this build\n", platform)
			continue
		}
		found = true
		// One byte more than expected, so that Check sees a file that is too long.
		gz, err := download(ctx, base+f.Name, f.Size+1)
		if err != nil {
			return err
		}
		if err := f.Check(bytes.NewReader(gz)); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(log, "%s: ok\n", f.Name)
		if out != "" {
			if err := unpack(gz, filepath.Join(out, "milepost-"+platform)); err != nil {
				return err
			}
		}
	}
	if !found {
		return errors.New("the manifest has no file for any known platform")
	}
	return nil
}

func download(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, limit))
}

func unpack(gz []byte, path string) error {
	r, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return err
	}
	content, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o755)
}
