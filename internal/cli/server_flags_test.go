package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/config"
)

func TestServerRunFlagsOverrideConfig(t *testing.T) {
	cmd := newServerRunCmd()
	if err := cmd.ParseFlags([]string{"--base-path", "pv", "--instance-label", "preview"}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if err := applyServerFlags(cmd, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.BasePath != "/pv/" || cfg.InstanceLabel != "preview" {
		t.Errorf("got base %q label %q", cfg.BasePath, cfg.InstanceLabel)
	}
}

func TestServerRunFlagsUnsetKeepConfig(t *testing.T) {
	cmd := newServerRunCmd()
	if err := cmd.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{BasePath: "/env/", InstanceLabel: "env"}
	if err := applyServerFlags(cmd, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.BasePath != "/env/" || cfg.InstanceLabel != "env" {
		t.Errorf("got base %q label %q", cfg.BasePath, cfg.InstanceLabel)
	}
}

func TestServerRunRejectsInvalidBasePathFlag(t *testing.T) {
	cmd := newServerRunCmd()
	if err := cmd.ParseFlags([]string{"--base-path", "/a//b"}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if err := applyServerFlags(cmd, &cfg); err == nil {
		t.Error("want error for invalid --base-path")
	}
}

// Goes through RunE so a missing applyServerFlags call is caught. The error
// is returned before runServer, so no server starts.
func TestServerRunCommandRejectsInvalidBasePath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"MILEPOST_BASE_PATH", "MILEPOST_INSTANCE_LABEL", "MILEPOST_LISTEN", "MILEPOST_DATA_DIR"} {
		t.Setenv(k, "")
	}
	cmd := NewRootCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"server", "run", "--data-dir", t.TempDir(), "--base-path", "/a//b"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--base-path") {
		t.Errorf("err = %v, want --base-path error", err)
	}
}

// Both database names in the data directory: the server must refuse before
// it opens either, so it never starts on the wrong one.
func TestServerRunRefusesBothDatabaseNames(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"MILEPOST_BASE_PATH", "MILEPOST_INSTANCE_LABEL", "MILEPOST_LISTEN", "MILEPOST_DATA_DIR"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	for _, name := range []string{"fuda.db", "milepost.db"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := NewRootCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"server", "run", "--data-dir", dir, "--listen", "127.0.0.1:0"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "fuda.db") {
		t.Errorf("err = %v, want an error naming fuda.db", err)
	}
}
