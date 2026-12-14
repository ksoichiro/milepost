package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// The prompt files are what agents read about the product, so they must use
// its current name. "fuda" is the name from before the rename to milepost.
func TestPromptFilesUseProductName(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*_prompt.*")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no prompt files found")
	}
	old := regexp.MustCompile(`(?i)\bfuda\b`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if loc := old.FindIndex(b); loc != nil {
			t.Errorf("%s names the product fuda: %q", f, b[max(0, loc[0]-40):min(len(b), loc[1]+40)])
		}
	}
}
