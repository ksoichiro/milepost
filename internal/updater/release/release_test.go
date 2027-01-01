package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const (
	commitA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	commitB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func manifestOf(t *testing.T, commit string) []byte {
	t.Helper()
	b, err := json.Marshal(Manifest{Format: Format, Commit: commit, Sequence: 7})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOpenCommit(t *testing.T) {
	pub, priv := newKey(t)
	otherPub, otherPriv := newKey(t)
	raw := manifestOf(t, commitA)
	rawB := manifestOf(t, commitB)
	tests := []struct {
		name string
		raw  []byte
		sig  []byte
		keys []ed25519.PublicKey
		want error
	}{
		{"valid", raw, Sign(raw, priv), []ed25519.PublicKey{pub}, nil},
		{"signed by an unknown key", raw, Sign(raw, otherPriv), []ed25519.PublicKey{pub}, ErrSignature},
		{"changed after signing", bytes.Replace(raw, []byte("7"), []byte("8"), 1), Sign(raw, priv), []ed25519.PublicKey{pub}, ErrSignature},
		{"no signature", raw, nil, []ed25519.PublicKey{pub}, ErrSignature},
		{"garbage signature", raw, []byte("<html>\n"), []ed25519.PublicKey{pub}, ErrSignature},
		{"no keys", raw, Sign(raw, priv), nil, ErrSignature},
		{"signed manifest of another commit", rawB, Sign(rawB, priv), []ed25519.PublicKey{pub}, ErrCommit},
		// A change of the key: a machine that knows only one of the two keys
		// has to accept a build that both signed.
		{"both sign, old key known", raw, Sign(raw, priv, otherPriv), []ed25519.PublicKey{pub}, nil},
		{"both sign, new key known", raw, Sign(raw, priv, otherPriv), []ed25519.PublicKey{otherPub}, nil},
		{"second of the known keys", raw, Sign(raw, otherPriv), []ed25519.PublicKey{pub, otherPub}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := OpenCommit(tt.raw, tt.sig, tt.keys, commitA)
			if !errors.Is(err, tt.want) {
				t.Fatalf("OpenCommit() error = %v, want %v", err, tt.want)
			}
			if err == nil && m.Sequence != 7 {
				t.Errorf("sequence = %d, want 7", m.Sequence)
			}
		})
	}
}

func TestOpenRefusesWhatItCannotRead(t *testing.T) {
	pub, priv := newKey(t)
	for _, raw := range []string{`{"format": 2}`, `{}`, `not json`} {
		if _, err := Open([]byte(raw), Sign([]byte(raw), priv), []ed25519.PublicKey{pub}); err == nil {
			t.Errorf("Open(%s) succeeded", raw)
		}
	}
}

func TestFileCheck(t *testing.T) {
	sum := sha256.Sum256([]byte("binary"))
	f := File{Name: "x.gz", Size: 6, SHA256: hex.EncodeToString(sum[:])}
	tests := []struct {
		name, content string
		want          error
	}{
		{"valid", "binary", nil},
		{"wrong checksum", "BINARY", ErrChecksum},
		{"cut download", "bina", ErrSize},
		{"too long", "binary and more", ErrSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := f.Check(strings.NewReader(tt.content)); !errors.Is(err, tt.want) {
				t.Errorf("Check() = %v, want %v", err, tt.want)
			}
		})
	}
}

// Machines in the field look for these names, so they must not change.
func TestNames(t *testing.T) {
	got := []string{ManifestName(commitA), SignatureName(commitA), BinaryName(commitA, Platforms[0]), SignatureName(Latest)}
	want := []string{commitA + ".json", commitA + ".json.sig", commitA + "-linux-amd64.gz", "latest.json.sig"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("name %d = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestPublicKeysAreValid(t *testing.T) {
	if len(PublicKeys()) == 0 {
		t.Error("no public key: every published build would be refused")
	}
}
