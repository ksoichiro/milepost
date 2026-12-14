package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigCheck(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	write := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, "milepost"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "milepost", "config.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func() (string, error) {
		cmd := NewRootCmd()
		var out strings.Builder
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"config", "check"})
		err := cmd.Execute()
		return out.String(), err
	}
	write("listen = \"127.0.0.1:1\"\n")
	if out, err := run(); err != nil || !strings.Contains(out, "config ok") {
		t.Errorf("valid file: %q, %v", out, err)
	}
	write("bogus = 1\n")
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "unknown keys") {
		t.Errorf("unknown key: err = %v, want unknown keys", err)
	}
}
