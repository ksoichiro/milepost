package agent

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/store"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadWorktreeFile(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(root, "docs", "a.md"), "# Title\n")
	writeFile(t, filepath.Join(root, "bin.dat"), "ab\x00cd")
	writeFile(t, filepath.Join(root, "latin.txt"), "caf\xe9")
	writeFile(t, filepath.Join(root, "big.txt"), strings.Repeat("x", MaxFileBytes+1))
	writeFile(t, filepath.Join(root, "edge.txt"), strings.Repeat("x", MaxFileBytes))
	writeFile(t, filepath.Join(root, ".git"), "gitdir: elsewhere")
	writeFile(t, filepath.Join(outside, "target.txt"), "outside")
	if err := os.Symlink(filepath.Join(outside, "target.txt"), filepath.Join(root, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("docs/a.md", filepath.Join(root, "inside-link.md")); err != nil {
		t.Fatal(err)
	}

	// A 1x1 PNG, and a file named .png that is not one.
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	if err := os.WriteFile(filepath.Join(root, "shot.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fake.png"), []byte("\x00\x01 not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "icon.svg"), []byte("<svg><script>1</script></svg>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := readWorktreeFile(root, "shot.png"); err != nil || got.Kind != FileImage ||
		got.MediaType != "image/png" || got.Content != base64.StdEncoding.EncodeToString(png) {
		t.Errorf("png = %+v, %v", got, err)
	}
	if got, _ := readWorktreeFile(root, "fake.png"); got.Kind != FileBinary || got.MediaType != "" {
		t.Errorf("a non-image named .png = %+v, want binary", got)
	}
	if got, _ := readWorktreeFile(root, "icon.svg"); got.Kind != FileText {
		t.Errorf("svg = %+v, want text", got)
	}

	ok := []struct{ name, path, kind, content string }{
		{"text", "docs/a.md", FileText, "# Title\n"},
		{"cleaned", "./docs//a.md", FileText, "# Title\n"},
		{"inside link", "inside-link.md", FileText, "# Title\n"},
		{"binary", "bin.dat", FileBinary, ""},
		{"not utf-8", "latin.txt", FileBinary, ""},
		{"too large", "big.txt", FileTooLarge, ""},
	}
	for _, tc := range ok {
		got, err := readWorktreeFile(root, tc.path)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if got.Kind != tc.kind || got.Content != tc.content {
			t.Errorf("%s: kind %q content %q, want %q %q", tc.name, got.Kind, got.Content, tc.kind, tc.content)
		}
	}
	if got, err := readWorktreeFile(root, "edge.txt"); err != nil || got.Kind != FileText || got.Size != MaxFileBytes {
		t.Errorf("a file of exactly the limit = %+v, %v", got, err)
	}

	bad := []struct {
		name, path string
		want       error
	}{
		{"empty", "", store.ErrInvalid},
		{"absolute", filepath.Join(root, "docs", "a.md"), store.ErrInvalid},
		{"parent", "../x", store.ErrInvalid},
		{"parent inside", "docs/../../x", store.ErrInvalid},
		{"worktree itself", ".", store.ErrInvalid},
		{"git pointer", ".git", store.ErrInvalid},
		{"directory", "docs", store.ErrInvalid},
		{"missing", "nope.md", store.ErrNotFound},
		{"link out of the worktree", "escape.txt", store.ErrNotFound},
		{"link to a directory out of the worktree", "escape-dir/target.txt", store.ErrNotFound},
	}
	for _, tc := range bad {
		if _, err := readWorktreeFile(root, tc.path); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}
