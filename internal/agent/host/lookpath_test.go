package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLookPathInUsesThePATHOfTheGivenEnvironment(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := lookPathIn("codex", []string{"HOME=/h", "PATH=/nonexistent:" + dir}); got != bin {
		t.Errorf("found %q, want %q", got, bin)
	}
	// Not found, or not a bare name: left for exec to report or run.
	if got := lookPathIn("codex", []string{"PATH=/nonexistent"}); got != "codex" {
		t.Errorf("missing command = %q", got)
	}
	if got := lookPathIn("/opt/codex", []string{"PATH=" + dir}); got != "/opt/codex" {
		t.Errorf("absolute path = %q", got)
	}
	if got := lookPathIn("codex", nil); got != "codex" {
		t.Errorf("no environment = %q", got)
	}
}
