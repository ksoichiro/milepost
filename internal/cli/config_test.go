package cli

import (
	"io"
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

func TestConfigRequireLocal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("MILEPOST_URL", "")
	if err := os.MkdirAll(filepath.Join(dir, "milepost"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(body string) error {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "milepost", "config.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := NewRootCmd()
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs([]string{"config", "require-local"})
		return cmd.Execute()
	}
	for _, body := range []string{
		"",
		"url = \"http://127.0.0.1:3832\"\n",
		"url = \"http://localhost:3832\"\n",
		"url = \"http://[::1]:3832\"\n",
		// Neither may stop the recovery of a server on this machine.
		"bogus = 1\n",
		"token_command = \"exit 1\"\n",
	} {
		if err := run(body); err != nil {
			t.Errorf("%q: %v", body, err)
		}
	}
	for _, u := range []string{"https://vps.example.ts.net", "http://100.64.0.1:3832", "http://localhost.example.com", "127.0.0.1:3832"} {
		err := run("url = \"" + u + "\"\n")
		if err == nil || !strings.Contains(err.Error(), "make deploy-vps") {
			t.Errorf("%s: err = %v, want a pointer to make deploy-vps", u, err)
		}
	}
	if err := run("url = \n"); err == nil {
		t.Error("a file that cannot be read must not count as local")
	}
	t.Setenv("MILEPOST_URL", "http://127.0.0.1:3832")
	if err := run("url = \"https://vps.example.ts.net\"\n"); err != nil {
		t.Errorf("the environment wins over the file: %v", err)
	}
}
