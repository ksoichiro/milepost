// Package release describes the builds of main that CI publishes, and checks
// them. The names of the files, manifest format 1 and the form of the
// signature are part of the update contract: old binaries must be able to read
// what new ones publish, so they never change.
//
// It uses the standard library only, because the publish job runs it next to
// the signing key.
package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	// Tag is the one prerelease that holds the files of many commits.
	Tag = "builds"
	// Latest stands for a commit in the names of the copy of the newest manifest.
	Latest = "latest"
	// Format is the manifest format.
	Format = 1
)

// Platforms are the builds of each commit, as GOOS-GOARCH. The publish job runs
// the first one to read its version, so that has to be the platform of the job.
// Builds from before a platform was added have no file for it.
var Platforms = []string{"linux-amd64", "darwin-arm64", "linux-arm64"}

// The failures of a check, for errors.Is.
var (
	ErrSignature = errors.New("no valid signature by a known key")
	ErrCommit    = errors.New("the manifest is for another commit")
	ErrSize      = errors.New("wrong file size")
	ErrChecksum  = errors.New("wrong SHA-256")
)

// Manifest describes the build of one commit.
type Manifest struct {
	Format int    `json:"format"`
	Commit string `json:"commit"`
	// Sequence is the number of first-parent commits up to this one. It orders
	// the builds of main.
	Sequence int             `json:"sequence"`
	Version  string          `json:"version"`
	Subject  string          `json:"subject"`
	BuiltAt  string          `json:"built_at"`
	Protocol int             `json:"protocol"`
	Files    map[string]File `json:"files"`
}

// File is one compressed binary. Size and SHA256 are those of the compressed file.
type File struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// ManifestName is the file name of the manifest of a commit, or of Latest.
func ManifestName(commit string) string { return commit + ".json" }

// SignatureName is the file name of that manifest's signature.
func SignatureName(commit string) string { return ManifestName(commit) + ".sig" }

// BinaryName is the file name of a commit's compressed binary.
func BinaryName(commit, platform string) string { return commit + "-" + platform + ".gz" }

// Sign returns the signature file of a manifest: one base64 line for each key.
// While the key is being changed, both the old and the new one sign.
func Sign(manifest []byte, keys ...ed25519.PrivateKey) []byte {
	var b bytes.Buffer
	for _, k := range keys {
		b.WriteString(base64.StdEncoding.EncodeToString(ed25519.Sign(k, manifest)))
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// Open checks the signature and only then reads the manifest. One valid
// signature by any of the keys is enough.
func Open(manifest, signature []byte, keys []ed25519.PublicKey) (Manifest, error) {
	if !signed(manifest, signature, keys) {
		return Manifest{}, ErrSignature
	}
	var m Manifest
	if err := json.Unmarshal(manifest, &m); err != nil {
		return Manifest{}, fmt.Errorf("read the manifest: %w", err)
	}
	if m.Format != Format {
		return Manifest{}, fmt.Errorf("manifest format %d is not supported", m.Format)
	}
	return m, nil
}

// OpenCommit is Open for the manifest of a given commit. Without this check a
// correctly signed manifest of another commit, an older one say, would pass.
func OpenCommit(manifest, signature []byte, keys []ed25519.PublicKey, commit string) (Manifest, error) {
	m, err := Open(manifest, signature, keys)
	if err != nil {
		return Manifest{}, err
	}
	if m.Commit != commit {
		return Manifest{}, fmt.Errorf("%w: %s, want %s", ErrCommit, m.Commit, commit)
	}
	return m, nil
}

func signed(manifest, signature []byte, keys []ed25519.PublicKey) bool {
	for line := range bytes.Lines(signature) {
		sig, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(line)))
		if err != nil {
			continue
		}
		for _, k := range keys {
			if ed25519.Verify(k, manifest, sig) {
				return true
			}
		}
	}
	return false
}

// Check reads a downloaded file and compares its size, then its SHA-256. It
// reads at most one byte more than the manifest says.
func (f File) Check(r io.Reader) error {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, f.Size+1))
	if err != nil {
		return err
	}
	if n > f.Size {
		return fmt.Errorf("%w: %s has more than %d bytes", ErrSize, f.Name, f.Size)
	}
	if n < f.Size {
		return fmt.Errorf("%w: %s has %d bytes, want %d", ErrSize, f.Name, n, f.Size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != f.SHA256 {
		return fmt.Errorf("%w: %s has %s, want %s", ErrChecksum, f.Name, got, f.SHA256)
	}
	return nil
}
