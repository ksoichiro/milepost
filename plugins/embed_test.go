package plugins

import (
	"bytes"
	"io/fs"
	"os"
	"testing"
)

// The embed would silently go stale if a file under plugins/milepost were added
// or changed without a rebuild, so compare the embedded tree with the disk.
func TestEmbeddedMatchesDisk(t *testing.T) {
	disk := os.DirFS("milepost")
	emb := FS()
	seen := map[string]bool{}
	err := fs.WalkDir(disk, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		seen[p] = true
		want, err := fs.ReadFile(disk, p)
		if err != nil {
			return err
		}
		got, err := fs.ReadFile(emb, p)
		if err != nil {
			t.Errorf("%s: not embedded: %v", p, err)
			return nil
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: embedded content differs from disk", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !seen[".claude-plugin/plugin.json"] {
		t.Error("hidden .claude-plugin/plugin.json missing on disk walk")
	}
	err = fs.WalkDir(emb, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !seen[p] {
			t.Errorf("%s: embedded but not on disk", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
