package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("XDG_DATA_HOME", "")
	for _, k := range []string{"FUDA_LISTEN", "FUDA_DATA_DIR", "FUDA_URL", "FUDA_ACTOR", "FUDA_TOKEN", "FUDA_MCP_REMOTE"} {
		t.Setenv(k, "")
	}
	return home
}

func TestConfigDefaults(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:3832" || c.URL != "http://127.0.0.1:3832" {
		t.Errorf("listen/url = %q %q", c.Listen, c.URL)
	}
	if want := filepath.Join(home, ".local", "share", "fuda"); c.DataDir != want {
		t.Errorf("DataDir = %q, want %q", c.DataDir, want)
	}
	if !strings.HasSuffix(c.DBPath(), filepath.Join("fuda", "fuda.db")) {
		t.Errorf("DBPath = %q", c.DBPath())
	}
}

func TestConfigEnvOverrides(t *testing.T) {
	isolate(t)
	t.Setenv("FUDA_LISTEN", "0.0.0.0:9000")
	t.Setenv("FUDA_DATA_DIR", "/data/x")
	t.Setenv("FUDA_URL", "http://example:9000")
	t.Setenv("FUDA_ACTOR", "me")
	t.Setenv("FUDA_TOKEN", "tok")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Listen: "0.0.0.0:9000", DataDir: "/data/x", URL: "http://example:9000", Actor: "me", Token: "tok"}
	if c != want {
		t.Errorf("got %+v, want %+v", c, want)
	}
}

func TestConfigFileThenEnv(t *testing.T) {
	home := isolate(t)
	dir := filepath.Join(home, "cfg", "fuda")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(file, []byte("listen = \"127.0.0.1:1\"\nactor = \"filer\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUDA_ACTOR", "envr")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:1" || c.Actor != "envr" {
		t.Errorf("got %+v", c)
	}
	if err := os.WriteFile(file, []byte("bogus = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Error("unknown key should fail")
	}
}

func TestConfigMCPRemote(t *testing.T) {
	home := isolate(t)
	if c, err := Load(); err != nil || c.MCPRemote {
		t.Fatalf("default MCPRemote = %v, err %v; want false", c.MCPRemote, err)
	}
	dir := filepath.Join(home, "cfg", "fuda")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("mcp_remote = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(); err != nil || !c.MCPRemote {
		t.Errorf("file mcp_remote = %v, err %v; want true", c.MCPRemote, err)
	}
	t.Setenv("FUDA_MCP_REMOTE", "false")
	if c, err := Load(); err != nil || c.MCPRemote {
		t.Errorf("env false over file = %v, err %v; want false", c.MCPRemote, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1", "true"} {
		t.Setenv("FUDA_MCP_REMOTE", v)
		if c, err := Load(); err != nil || !c.MCPRemote {
			t.Errorf("FUDA_MCP_REMOTE=%s: %v, err %v; want true", v, c.MCPRemote, err)
		}
	}
	t.Setenv("FUDA_MCP_REMOTE", "yes please")
	if _, err := Load(); err == nil {
		t.Error("invalid FUDA_MCP_REMOTE should fail")
	}
}
