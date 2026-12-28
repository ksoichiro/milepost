package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func configDir(home string) string { return filepath.Join(home, "cfg", "milepost") }

func writeTokenFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func loadWarnings(t *testing.T) (Config, []string) {
	t.Helper()
	c, n, err := load()
	if err != nil {
		t.Fatal(err)
	}
	return c, n.warnings
}

func TestTokenNoneLeavesAuthOff(t *testing.T) {
	isolate(t)
	c, warnings := loadWarnings(t)
	if c.Token != "" || len(warnings) != 0 {
		t.Errorf("Token = %q, warnings = %v; want none", c.Token, warnings)
	}
}

func TestTokenDefaultFile(t *testing.T) {
	home := isolate(t)
	writeTokenFile(t, filepath.Join(home, "cfg", "milepost", "token"), "from-file\n")
	c, warnings := loadWarnings(t)
	if c.Token != "from-file" {
		t.Errorf("Token = %q, want the default token file with the newline trimmed", c.Token)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings = %v", warnings)
	}
}

func TestTokenDefaultFileFollowsHomeWithoutXDG(t *testing.T) {
	home := isolate(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	writeTokenFile(t, filepath.Join(home, ".config", "milepost", "token"), "home-token")
	c, _ := loadWarnings(t)
	if c.Token != "home-token" {
		t.Errorf("Token = %q, want ~/.config/fuda/token", c.Token)
	}
}

func TestTokenFileKey(t *testing.T) {
	home := isolate(t)
	dir := configDir(home)
	writeConfig(t, home, "token_file = \"~/secrets/milepost\"\n")
	writeTokenFile(t, filepath.Join(home, "secrets", "milepost"), "custom\n")
	// The default file is not read once token_file names another.
	writeTokenFile(t, filepath.Join(dir, "token"), "default")
	c, _ := loadWarnings(t)
	if c.Token != "custom" {
		t.Errorf("Token = %q, want the file named by token_file", c.Token)
	}
	// A relative path is relative to the config directory, not the working one.
	writeConfig(t, home, "token_file = \"rel-token\"\n")
	writeTokenFile(t, filepath.Join(dir, "rel-token"), "relative")
	if c, _ = loadWarnings(t); c.Token != "relative" {
		t.Errorf("Token = %q, want the file next to config.toml", c.Token)
	}
}

func TestTokenFileExplicitMissingIsError(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, "token_file = \"/nonexistent/fuda-token\"\n")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "token_file") {
		t.Errorf("Load error = %v, want a token_file error rather than no token", err)
	}
	if _, _, _, err := Check(); err == nil {
		t.Error("Check should report the unreadable token_file")
	}
}

func TestTokenFileEmptyIsError(t *testing.T) {
	home := isolate(t)
	writeTokenFile(t, filepath.Join(home, "cfg", "milepost", "token"), "\n")
	if _, err := Load(); err == nil {
		t.Error("an empty token file must not start the server without a token")
	}
}

func TestTokenFileReadableByOthersWarns(t *testing.T) {
	home := isolate(t)
	path := filepath.Join(home, "cfg", "milepost", "token")
	writeTokenFile(t, path, "tok")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	c, warnings := loadWarnings(t)
	if c.Token != "tok" {
		t.Errorf("Token = %q", c.Token)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "chmod 600") {
		t.Errorf("warnings = %v, want a chmod 600 hint", warnings)
	}
}

func TestTokenCommand(t *testing.T) {
	home := isolate(t)
	dir := configDir(home)
	writeConfig(t, home, "token_command = \"printf 'from-cmd\\\\n'\"\n")
	writeTokenFile(t, filepath.Join(dir, "token"), "from-file")
	c, warnings := loadWarnings(t)
	if c.Token != "from-cmd" {
		t.Errorf("Token = %q, want token_command to win over the token file", c.Token)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings = %v", warnings)
	}
}

func TestTokenCommandFailureIsError(t *testing.T) {
	home := isolate(t)
	dir := configDir(home)
	writeConfig(t, home, "token_command = \"exit 3\"\n")
	writeTokenFile(t, filepath.Join(dir, "token"), "from-file")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "token_command") {
		t.Errorf("Load error = %v, want a token_command error, not a fall back to the file", err)
	}
	writeConfig(t, home, "token_command = \"true\"\n")
	if _, err := Load(); err == nil {
		t.Error("empty token_command output must be an error")
	}
	if _, _, _, err := Check(); err == nil {
		t.Error("Check should report the failing token_command")
	}
}

func TestTokenEnvWinsAndSkipsCommand(t *testing.T) {
	home := isolate(t)
	marker := filepath.Join(home, "ran")
	writeConfig(t, home, "token_command = \"touch '"+marker+"'; echo cmd\"\ntoken = \"legacy\"\n")
	t.Setenv("MILEPOST_TOKEN", "from-env")
	c, _ := loadWarnings(t)
	if c.Token != "from-env" {
		t.Errorf("Token = %q, want MILEPOST_TOKEN first", c.Token)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("token_command ran although MILEPOST_TOKEN was set")
	}
}

func TestTokenLegacyKeyWarns(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, "token = \"legacy\"\n")
	c, warnings := loadWarnings(t)
	if c.Token != "legacy" {
		t.Errorf("Token = %q, want the deprecated key still read", c.Token)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "token_file") || strings.Contains(warnings[0], "legacy") {
		t.Errorf("warnings = %v, want one move hint that does not echo the token", warnings)
	}
	_, unknown, checkWarnings, err := Check()
	if err != nil || len(unknown) != 0 || len(checkWarnings) != 1 {
		t.Errorf("Check = %v, %v, %v; want the deprecation as a warning only", unknown, checkWarnings, err)
	}
}

func TestTokenFileWinsOverLegacyKey(t *testing.T) {
	home := isolate(t)
	dir := configDir(home)
	writeConfig(t, home, "token = \"legacy\"\n")
	writeTokenFile(t, filepath.Join(dir, "token"), "from-file")
	c, warnings := loadWarnings(t)
	if c.Token != "from-file" {
		t.Errorf("Token = %q, want the token file over the deprecated key", c.Token)
	}
	if len(warnings) != 1 {
		t.Errorf("warnings = %v, want the deprecation still reported", warnings)
	}
}

// An agent session on a runner names its token this way. The machine's own
// config belongs to its owner and must not be used in its place.
func TestTokenFileEnvComesBeforeTheConfig(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, "token_command = \"echo cmd\"\n")
	writeTokenFile(t, filepath.Join(configDir(home), "token"), "default")
	path := filepath.Join(t.TempDir(), "session-token")
	t.Setenv("MILEPOST_TOKEN_FILE", path)
	if _, _, err := load(); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("a missing file: err = %v, want one that names it", err)
	}
	writeTokenFile(t, path, "mpst_x\n")
	if c, _ := loadWarnings(t); c.Token != "mpst_x" {
		t.Errorf("Token = %q, want the session token", c.Token)
	}
	t.Setenv("MILEPOST_TOKEN", "from-env")
	if c, _ := loadWarnings(t); c.Token != "from-env" {
		t.Errorf("Token = %q, want MILEPOST_TOKEN first", c.Token)
	}
}
