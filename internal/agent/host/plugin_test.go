package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func pluginFS() fstest.MapFS {
	return fstest.MapFS{
		".claude-plugin/plugin.json": {Data: []byte(`{"name":"fuda"}`)},
		".mcp.json":                  {Data: []byte(`{"mcpServers":{}}`)},
		"hooks/hooks.json":           {Data: []byte(`{"hooks":{}}`)},
		"scripts/milepost":           {Data: []byte("#!/bin/sh\necho original\n"), Mode: 0o755},
	}
}

func TestWritePluginCopiesFilesAndReplacesWrapper(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "plugin", "s1")
	if err := WritePlugin(pluginFS(), dir, "/opt/fuda/bin/milepost", "http://127.0.0.1:3832", "tok", "S1"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		".claude-plugin/plugin.json": `{"name":"fuda"}`,
		".mcp.json":                  `{"mcpServers":{}}`,
		"hooks/hooks.json":           `{"hooks":{}}`,
	} {
		got, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
	script, err := os.ReadFile(filepath.Join(dir, "scripts", "milepost"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(script)
	for _, want := range []string{"#!/bin/sh", "MILEPOST_URL='http://127.0.0.1:3832'", "MILEPOST_TOKEN='tok'", "MILEPOST_AGENT_ID='S1'", `exec '/opt/fuda/bin/milepost' "$@"`} {
		if !strings.Contains(s, want) {
			t.Errorf("wrapper lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "original") {
		t.Errorf("the embedded wrapper was not replaced:\n%s", s)
	}
	for _, p := range []string{dir, filepath.Join(dir, "scripts"), filepath.Join(dir, "scripts", "milepost")} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Errorf("%s mode = %v, want 0700", p, fi.Mode().Perm())
		}
	}
}

func TestWritePluginNoToken(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := WritePlugin(pluginFS(), dir, "/b/milepost", "http://x", "", ""); err != nil {
		t.Fatal(err)
	}
	script, _ := os.ReadFile(filepath.Join(dir, "scripts", "milepost"))
	if strings.Contains(string(script), "MILEPOST_TOKEN") {
		t.Errorf("wrapper sets MILEPOST_TOKEN without a token:\n%s", script)
	}
}

func TestWritePluginRemovesStaleFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "stale"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WritePlugin(pluginFS(), dir, "/b/milepost", "http://x", "t", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stale")); !os.IsNotExist(err) {
		t.Errorf("stale file survived: %v", err)
	}
}

// A quote in a value must not end the shell string. Run the wrapper against a
// stub binary that prints what it received.
func TestWritePluginQuotesValues(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stub := filepath.Join(tmp, "it's milepost")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nprintf '%s|%s|%s' \"$MILEPOST_URL\" \"$MILEPOST_TOKEN\" \"$1\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(tmp, "p")
	url, token := "http://h/it's", `a'b"$c`
	if err := WritePlugin(pluginFS(), dir, stub, url, token, ""); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(filepath.Join(dir, "scripts", "milepost"), "arg1").Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := url + "|" + token + "|arg1"; string(out) != want {
		t.Errorf("wrapper output = %q, want %q", out, want)
	}
}
