package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("XDG_DATA_HOME", "")
	for _, key := range []string{"MILEPOST_REFINE_LIGHT_MODEL", "MILEPOST_REFINE_CODEX_LIGHT_MODEL"} {
		value, exists := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if exists {
				_ = os.Setenv(key, value)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
	for _, k := range []string{"MILEPOST_LISTEN", "MILEPOST_DATA_DIR", "MILEPOST_URL", "MILEPOST_ACTOR", "MILEPOST_TOKEN", "MILEPOST_TOKEN_FILE", "MILEPOST_MCP_REMOTE", "MILEPOST_BASE_PATH", "MILEPOST_INSTANCE_LABEL", "MILEPOST_REFINE_CLAUDE_PATH", "MILEPOST_REFINE_BACKEND", "MILEPOST_REFINE_CODEX_PATH", "MILEPOST_REFINE_TIMEOUT", "MILEPOST_REFINE_MAX_CONCURRENT", "MILEPOST_REFINE_LANGUAGE", "MILEPOST_LANGUAGE", "MILEPOST_REFINE_MODEL", "MILEPOST_AGENT_IDLE_TIMEOUT", "MILEPOST_AGENT_LOG_RETENTION", "MILEPOST_AGENT_WORKTREE_DIR", "MILEPOST_REPOS_DIR", "MILEPOST_AGENT_STUB", "MILEPOST_AGENT_HOST_URL", "MILEPOST_AGENT_AUTO_RESUME", "MILEPOST_RUNNER_AUTO_UPDATE", "MILEPOST_AGENT_MODEL", "MILEPOST_AGENT_EFFORT", "MILEPOST_AGENT_MODE", "MILEPOST_AGENT_BACKEND", "MILEPOST_AGENT_CODEX_MODEL", "MILEPOST_AGENT_CODEX_EFFORT", "MILEPOST_AGENT_CODEX_MODE", "MILEPOST_GH_PATH"} {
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
	if want := filepath.Join(home, ".local", "share", "milepost"); c.DataDir != want {
		t.Errorf("DataDir = %q, want %q", c.DataDir, want)
	}
	if !strings.HasSuffix(c.DBPath(), filepath.Join("milepost", "milepost.db")) {
		t.Errorf("DBPath = %q", c.DBPath())
	}
}

func TestConfigEnvOverrides(t *testing.T) {
	isolate(t)
	t.Setenv("MILEPOST_LISTEN", "0.0.0.0:9000")
	t.Setenv("MILEPOST_DATA_DIR", "/data/x")
	t.Setenv("MILEPOST_URL", "http://example:9000")
	t.Setenv("MILEPOST_ACTOR", "me")
	t.Setenv("MILEPOST_TOKEN", "tok")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Listen: "0.0.0.0:9000", DataDir: "/data/x", URL: "http://example:9000", Actor: "me", Token: "tok", BasePath: "/", Language: "English", Refine: Default().Refine, Agent: Default().Agent, Push: Default().Push, Updater: Default().Updater, Runner: Default().Runner, Repos: Default().Repos, Sort: Default().Sort, Backup: Default().Backup}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, want %+v", c, want)
	}
}

func TestConfigFileThenEnv(t *testing.T) {
	home := isolate(t)
	dir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(file, []byte("listen = \"127.0.0.1:1\"\nactor = \"filer\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MILEPOST_ACTOR", "envr")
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
	// A key from a newer build must not stop an older one from starting.
	c, err = Load()
	if err != nil {
		t.Fatalf("unknown key should only warn: %v", err)
	}
	if c.Listen != "127.0.0.1:3832" {
		t.Errorf("defaults not kept: %+v", c)
	}
}

func TestCheckReportsUnknownKeys(t *testing.T) {
	home := isolate(t)
	dir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(file, []byte("listen = \"127.0.0.1:1\"\n[updater]\nrepo_path = \"/x\"\nnope = 1\n[future]\nk = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, unknown, _, err := Check()
	if err != nil {
		t.Fatal(err)
	}
	if path != file {
		t.Errorf("path = %q, want %q", path, file)
	}
	slices.Sort(unknown)
	if got := strings.Join(unknown, ","); got != "future,future.k,updater.nope" {
		t.Errorf("unknown = %v", unknown)
	}
	// Syntax errors still fail Load: there is nothing to start from.
	if err := os.WriteFile(file, []byte("listen = \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Error("invalid TOML should fail")
	}
	if _, _, _, err := Check(); err == nil {
		t.Error("Check should fail on invalid TOML")
	}
}

func TestConfigMCPRemote(t *testing.T) {
	home := isolate(t)
	if c, err := Load(); err != nil || c.MCPRemote {
		t.Fatalf("default MCPRemote = %v, err %v; want false", c.MCPRemote, err)
	}
	dir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("mcp_remote = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(); err != nil || !c.MCPRemote {
		t.Errorf("file mcp_remote = %v, err %v; want true", c.MCPRemote, err)
	}
	t.Setenv("MILEPOST_MCP_REMOTE", "false")
	if c, err := Load(); err != nil || c.MCPRemote {
		t.Errorf("env false over file = %v, err %v; want false", c.MCPRemote, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1", "true"} {
		t.Setenv("MILEPOST_MCP_REMOTE", v)
		if c, err := Load(); err != nil || !c.MCPRemote {
			t.Errorf("MILEPOST_MCP_REMOTE=%s: %v, err %v; want true", v, c.MCPRemote, err)
		}
	}
	t.Setenv("MILEPOST_MCP_REMOTE", "yes please")
	if _, err := Load(); err == nil {
		t.Error("invalid MILEPOST_MCP_REMOTE should fail")
	}
}

func TestLoadRefineDefaultsAndEnv(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Language != "English" {
		t.Errorf("default language = %q, want English", c.Language)
	}
	want := Refine{LightModel: "haiku", Timeout: Duration(5 * time.Minute), MaxConcurrent: 2, AutoStartDelay: Duration(5 * time.Minute), AutoStartLimit: 1}
	if c.Refine != want {
		t.Errorf("defaults = %+v, want %+v", c.Refine, want)
	}

	dir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := "[refine]\nclaude_path = \"/x/claude\"\ntimeout = \"90s\"\nmax_concurrent = 4\nlanguage = \"German\"\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	want = Refine{LightModel: "haiku", ClaudePath: "/x/claude", Timeout: Duration(90 * time.Second), MaxConcurrent: 4, Language: "German", AutoStartDelay: Duration(5 * time.Minute), AutoStartLimit: 1}
	if c.Refine != want {
		t.Errorf("file = %+v, want %+v", c.Refine, want)
	}
	if c.Language != "German" {
		t.Errorf("legacy refine.language: language = %q, want German", c.Language)
	}

	t.Setenv("MILEPOST_REFINE_CLAUDE_PATH", "/y/claude")
	t.Setenv("MILEPOST_REFINE_TIMEOUT", "2m")
	t.Setenv("MILEPOST_REFINE_MAX_CONCURRENT", "1")
	t.Setenv("MILEPOST_REFINE_LANGUAGE", "French")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	want = Refine{LightModel: "haiku", ClaudePath: "/y/claude", Timeout: Duration(2 * time.Minute), MaxConcurrent: 1, Language: "French", AutoStartDelay: Duration(5 * time.Minute), AutoStartLimit: 1}
	if c.Refine != want {
		t.Errorf("env = %+v, want %+v", c.Refine, want)
	}
	if c.Language != "French" {
		t.Errorf("legacy env: language = %q, want French", c.Language)
	}
}

func TestLoadLanguagePrecedence(t *testing.T) {
	home := isolate(t)
	dir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := "language = \"Spanish\"\n[refine]\nlanguage = \"German\"\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Language != "Spanish" {
		t.Errorf("file: language = %q, want the new key to win", c.Language)
	}
	t.Setenv("MILEPOST_LANGUAGE", "Korean")
	t.Setenv("MILEPOST_REFINE_LANGUAGE", "French")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Language != "Korean" {
		t.Errorf("env: language = %q, want MILEPOST_LANGUAGE to win", c.Language)
	}
	_, unknown, _, err := Check()
	if err != nil || len(unknown) != 0 {
		t.Errorf("Check = %v, %v; the deprecated key must not count as unknown", unknown, err)
	}
}

func TestLoadRefineInvalidIsError(t *testing.T) {
	for _, tc := range []struct{ name, val string }{
		{"MILEPOST_REFINE_TIMEOUT", "abc"},
		{"MILEPOST_REFINE_TIMEOUT", "0s"},
		{"MILEPOST_REFINE_TIMEOUT", "-1m"},
		{"MILEPOST_REFINE_MAX_CONCURRENT", "x"},
		{"MILEPOST_REFINE_MAX_CONCURRENT", "0"},
	} {
		t.Run(tc.name+"="+tc.val, func(t *testing.T) {
			isolate(t)
			t.Setenv(tc.name, tc.val)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.name) {
				t.Errorf("err = %v, want one naming %s", err, tc.name)
			}
		})
	}
}

func TestLoadRefineInvalidFileIsError(t *testing.T) {
	home := isolate(t)
	dir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[refine]\nmax_concurrent = 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "refine.max_concurrent") {
		t.Errorf("err = %v", err)
	}
}

func TestNormalizeBasePath(t *testing.T) {
	ok := map[string]string{"": "/", "/": "/", "pv": "/pv/", "/pv": "/pv/", "/a/b/": "/a/b/", "/A.b_c~d-1/": "/A.b_c~d-1/"}
	for in, want := range ok {
		got, err := NormalizeBasePath(in)
		if err != nil || got != want {
			t.Errorf("NormalizeBasePath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"/a//b/", "/../", "/./", "/a b/", "/a?b/", "/a_/b%/"} {
		if got, err := NormalizeBasePath(in); err == nil {
			t.Errorf("NormalizeBasePath(%q) = %q, want error", in, got)
		}
	}
}

func TestLoadReadsBasePathAndLabelFromEnv(t *testing.T) {
	isolate(t)
	c, err := Load()
	if err != nil || c.BasePath != "/" || c.InstanceLabel != "" {
		t.Fatalf("defaults = %q %q, err %v", c.BasePath, c.InstanceLabel, err)
	}
	t.Setenv("MILEPOST_BASE_PATH", "pv")
	t.Setenv("MILEPOST_INSTANCE_LABEL", "pv")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.BasePath != "/pv/" || c.InstanceLabel != "pv" {
		t.Errorf("got %q %q", c.BasePath, c.InstanceLabel)
	}
}

func TestLoadRejectsInvalidBasePath(t *testing.T) {
	isolate(t)
	t.Setenv("MILEPOST_BASE_PATH", "/a//b")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "base_path") {
		t.Errorf("err = %v, want mention of base_path", err)
	}
}

func writeConfig(t *testing.T, home, body string) {
	t.Helper()
	dir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRefineModel(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil || c.Refine.Model != "" {
		t.Fatalf("default = %q, %v", c.Refine.Model, err)
	}
	writeConfig(t, home, "[refine]\nmodel = \"sonnet\"\n")
	if c, err = Load(); err != nil || c.Refine.Model != "sonnet" {
		t.Fatalf("file = %q, %v", c.Refine.Model, err)
	}
	t.Setenv("MILEPOST_REFINE_MODEL", "opus")
	if c, err = Load(); err != nil || c.Refine.Model != "opus" {
		t.Fatalf("env = %q, %v", c.Refine.Model, err)
	}
}

func TestLoadRefineModelInvalidIsError(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, "[refine]\nmodel = \"-x\"\n")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "refine.model") || !strings.Contains(err.Error(), "MILEPOST_REFINE_MODEL") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadRefineModelInvalidEnvIsError(t *testing.T) {
	isolate(t)
	t.Setenv("MILEPOST_REFINE_MODEL", "-x")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "refine.model") || !strings.Contains(err.Error(), "MILEPOST_REFINE_MODEL") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadRefineCheckModel(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil || c.Refine.CheckModel != "" {
		t.Fatalf("default = %q, %v", c.Refine.CheckModel, err)
	}
	writeConfig(t, home, "[refine]\ncheck_model = \"sonnet\"\n")
	if c, err = Load(); err != nil || c.Refine.CheckModel != "sonnet" {
		t.Fatalf("file = %q, %v", c.Refine.CheckModel, err)
	}
	t.Setenv("MILEPOST_REFINE_CHECK_MODEL", "opus")
	if c, err = Load(); err != nil || c.Refine.CheckModel != "opus" {
		t.Fatalf("env = %q, %v", c.Refine.CheckModel, err)
	}
}

func TestLoadRefineCheckModelInvalidIsError(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, "[refine]\ncheck_model = \"-x\"\n")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "refine.check_model or MILEPOST_REFINE_CHECK_MODEL") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadAgentChoiceDefaults(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil || c.Agent.Model != "" || c.Agent.Effort != "" || c.Agent.Mode != "" {
		t.Fatalf("default = %+v, %v", c.Agent, err)
	}
	writeConfig(t, home, "[agent]\nmodel = \"sonnet\"\neffort = \"high\"\nmode = \"plan\"\n")
	if c, err = Load(); err != nil || c.Agent.Model != "sonnet" || c.Agent.Effort != "high" || c.Agent.Mode != "plan" {
		t.Fatalf("file = %+v, %v", c.Agent, err)
	}
	t.Setenv("MILEPOST_AGENT_MODEL", "opus")
	t.Setenv("MILEPOST_AGENT_EFFORT", "max")
	t.Setenv("MILEPOST_AGENT_MODE", "manual")
	if c, err = Load(); err != nil || c.Agent.Model != "opus" || c.Agent.Effort != "max" || c.Agent.Mode != "manual" {
		t.Fatalf("env = %+v, %v", c.Agent, err)
	}
}

func TestLoadAgentBackendAndCodexChoices(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, "[agent]\nbackend = \"codex\"\ncodex_model = \"gpt-5.5\"\ncodex_effort = \"high\"\ncodex_mode = \"read-only\"\n")
	c, err := Load()
	if err != nil || c.Agent.Backend != "codex" || c.Agent.CodexModel != "gpt-5.5" || c.Agent.CodexEffort != "high" || c.Agent.CodexMode != "read-only" {
		t.Fatalf("file = %+v, %v", c.Agent, err)
	}
	t.Setenv("MILEPOST_AGENT_BACKEND", "claude")
	t.Setenv("MILEPOST_AGENT_CODEX_MODE", "full-access")
	if c, err = Load(); err != nil || c.Agent.Backend != "claude" || c.Agent.CodexMode != "full-access" || c.Agent.CodexModel != "gpt-5.5" {
		t.Fatalf("env = %+v, %v", c.Agent, err)
	}
}

func TestLoadAgentChoiceInvalidIsError(t *testing.T) {
	for _, tc := range []struct{ name, env string }{
		{"model", "MILEPOST_AGENT_MODEL"},
		{"effort", "MILEPOST_AGENT_EFFORT"},
		{"mode", "MILEPOST_AGENT_MODE"},
		{"backend", "MILEPOST_AGENT_BACKEND"},
		{"codex_model", "MILEPOST_AGENT_CODEX_MODEL"},
		{"codex_effort", "MILEPOST_AGENT_CODEX_EFFORT"},
		{"codex_mode", "MILEPOST_AGENT_CODEX_MODE"},
	} {
		home := isolate(t)
		writeConfig(t, home, "[agent]\n"+tc.name+" = \"nope\"\n")
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "agent."+tc.name) || !strings.Contains(err.Error(), tc.env) {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
}

func TestAgentDefaults(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(c.Agent.IdleTimeout) != 12*time.Hour {
		t.Errorf("IdleTimeout = %v", time.Duration(c.Agent.IdleTimeout))
	}
	if want := filepath.Join(home, ".milepost", "worktrees"); c.Agent.WorktreeDir != want {
		t.Errorf("WorktreeDir = %q, want %q", c.Agent.WorktreeDir, want)
	}
	if c.Agent.Stub || c.GitHub.GhPath != "" {
		t.Errorf("stub = %v, gh = %q", c.Agent.Stub, c.GitHub.GhPath)
	}
}

func TestAgentEnv(t *testing.T) {
	home := isolate(t)
	t.Setenv("MILEPOST_AGENT_IDLE_TIMEOUT", "90m")
	t.Setenv("MILEPOST_AGENT_WORKTREE_DIR", "/srv/wt")
	t.Setenv("MILEPOST_AGENT_STUB", "true")
	t.Setenv("MILEPOST_GH_PATH", "/opt/gh")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(c.Agent.IdleTimeout) != 90*time.Minute || c.Agent.WorktreeDir != "/srv/wt" || !c.Agent.Stub || c.GitHub.GhPath != "/opt/gh" {
		t.Errorf("agent = %+v, github = %+v", c.Agent, c.GitHub)
	}

	// A file value with ~/ is expanded; a bad duration is refused.
	t.Setenv("MILEPOST_AGENT_WORKTREE_DIR", "")
	t.Setenv("MILEPOST_AGENT_IDLE_TIMEOUT", "")
	cfgDir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("[agent]\nworktree_dir = \"~/wt\"\nidle_timeout = \"1h\"\n[github]\ngh_path = \"/x/gh\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MILEPOST_GH_PATH", "")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Agent.WorktreeDir != filepath.Join(home, "wt") || time.Duration(c.Agent.IdleTimeout) != time.Hour || c.GitHub.GhPath != "/x/gh" {
		t.Errorf("agent = %+v, github = %+v", c.Agent, c.GitHub)
	}
	t.Setenv("MILEPOST_AGENT_IDLE_TIMEOUT", "soon")
	if _, err := Load(); err == nil {
		t.Error("bad idle timeout accepted")
	}
}

func TestReposDir(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".milepost", "repos"); c.Repos.Dir != want {
		t.Errorf("default Repos.Dir = %q, want %q", c.Repos.Dir, want)
	}

	cfgDir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("[repos]\ndir = \"~/records\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "records"); c.Repos.Dir != want {
		t.Errorf("file Repos.Dir = %q, want %q", c.Repos.Dir, want)
	}

	// The env wins, and a relative path is made absolute because it is stored
	// in repo_path.
	t.Setenv("MILEPOST_REPOS_DIR", "rel/repos")
	if c, err = Load(); err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(c.Repos.Dir) || !strings.HasSuffix(c.Repos.Dir, filepath.Join("rel", "repos")) {
		t.Errorf("env Repos.Dir = %q", c.Repos.Dir)
	}
}

func TestAgentWorktreeDirIsAbsolute(t *testing.T) {
	isolate(t)
	t.Setenv("MILEPOST_AGENT_WORKTREE_DIR", "rel/wt")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(c.Agent.WorktreeDir) || !strings.HasSuffix(c.Agent.WorktreeDir, filepath.Join("rel", "wt")) {
		t.Errorf("WorktreeDir = %q", c.Agent.WorktreeDir)
	}
}

func TestAgentLogRetention(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(c.Agent.LogRetention) != 7*24*time.Hour {
		t.Errorf("default LogRetention = %v", time.Duration(c.Agent.LogRetention))
	}
	cfgDir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("[agent]\nlog_retention = \"48h\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(); err != nil || time.Duration(c.Agent.LogRetention) != 48*time.Hour {
		t.Errorf("file LogRetention = %v, %v", time.Duration(c.Agent.LogRetention), err)
	}
	t.Setenv("MILEPOST_AGENT_LOG_RETENTION", "720h")
	if c, err = Load(); err != nil || time.Duration(c.Agent.LogRetention) != 720*time.Hour {
		t.Errorf("env LogRetention = %v, %v", time.Duration(c.Agent.LogRetention), err)
	}
	for _, bad := range []string{"later", "0s", "-1h"} {
		t.Setenv("MILEPOST_AGENT_LOG_RETENTION", bad)
		if _, err := Load(); err == nil {
			t.Errorf("log retention %q accepted", bad)
		}
	}
}

func TestLoadRefineAutoStartDelay(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil || time.Duration(c.Refine.AutoStartDelay) != 5*time.Minute {
		t.Fatalf("default = %v, %v", c.Refine.AutoStartDelay, err)
	}
	writeConfig(t, home, "[refine]\nauto_start_delay = \"20m\"\n")
	if c, err = Load(); err != nil || time.Duration(c.Refine.AutoStartDelay) != 20*time.Minute {
		t.Fatalf("file = %v, %v", c.Refine.AutoStartDelay, err)
	}
	t.Setenv("MILEPOST_REFINE_AUTO_START_DELAY", "10m")
	if c, err = Load(); err != nil || time.Duration(c.Refine.AutoStartDelay) != 10*time.Minute {
		t.Fatalf("env = %v, %v", c.Refine.AutoStartDelay, err)
	}
}

func TestLoadRefineAutoStartDelayInvalidIsError(t *testing.T) {
	for _, v := range []string{"soon", "30s", "0s", "-5m"} {
		t.Run(v, func(t *testing.T) {
			isolate(t)
			t.Setenv("MILEPOST_REFINE_AUTO_START_DELAY", v)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "MILEPOST_REFINE_AUTO_START_DELAY") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestLoadSortDelay(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil || time.Duration(c.Sort.Delay) != time.Minute {
		t.Fatalf("default = %v, %v", c.Sort.Delay, err)
	}
	writeConfig(t, home, "[sort]\ndelay = \"3m\"\n")
	if c, err = Load(); err != nil || time.Duration(c.Sort.Delay) != 3*time.Minute {
		t.Fatalf("file = %v, %v", c.Sort.Delay, err)
	}
	t.Setenv("MILEPOST_SORT_DELAY", "2m")
	if c, err = Load(); err != nil || time.Duration(c.Sort.Delay) != 2*time.Minute {
		t.Fatalf("env = %v, %v", c.Sort.Delay, err)
	}
}

func TestLoadSortDelayInvalidIsError(t *testing.T) {
	for _, v := range []string{"soon", "30s", "0s", "-5m"} {
		t.Run(v, func(t *testing.T) {
			isolate(t)
			t.Setenv("MILEPOST_SORT_DELAY", v)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "MILEPOST_SORT_DELAY") {
				t.Fatalf("err = %v", err)
			}
		})
	}
	// A bad file value names the key.
	home := isolate(t)
	writeConfig(t, home, "[sort]\ndelay = \"10s\"\n")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "sort.delay") {
		t.Fatalf("file err = %v", err)
	}
}

func TestLoadRefineAutoStartLimit(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil || c.Refine.AutoStartLimit != 1 {
		t.Fatalf("default = %v, %v", c.Refine.AutoStartLimit, err)
	}
	writeConfig(t, home, "[refine]\nauto_start_limit = 3\n")
	if c, err = Load(); err != nil || c.Refine.AutoStartLimit != 3 {
		t.Fatalf("file = %v, %v", c.Refine.AutoStartLimit, err)
	}
	t.Setenv("MILEPOST_REFINE_AUTO_START_LIMIT", "4")
	if c, err = Load(); err != nil || c.Refine.AutoStartLimit != 4 {
		t.Fatalf("env = %v, %v", c.Refine.AutoStartLimit, err)
	}
}

func TestLoadRefineAutoStartLimitInvalidIsError(t *testing.T) {
	for _, v := range []string{"many", "0", "-1", "21"} {
		t.Run(v, func(t *testing.T) {
			isolate(t)
			t.Setenv("MILEPOST_REFINE_AUTO_START_LIMIT", v)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "MILEPOST_REFINE_AUTO_START_LIMIT") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestPushSubjectEnvOverride(t *testing.T) {
	isolate(t)
	t.Setenv("MILEPOST_PUSH_SUBJECT", "mailto:me@example.com")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Push.Subject != "mailto:me@example.com" {
		t.Errorf("Push.Subject = %q", c.Push.Subject)
	}
}

func TestAgentAutoResumeConfig(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil || !c.Agent.AutoResume {
		t.Fatalf("default = %v, %v, want true", c.Agent.AutoResume, err)
	}

	writeConfig(t, home, "[agent]\nauto_resume = false\n")
	if c, err = Load(); err != nil || c.Agent.AutoResume {
		t.Fatalf("file false = %v, %v", c.Agent.AutoResume, err)
	}

	// The environment wins over the file.
	writeConfig(t, home, "[agent]\nauto_resume = true\n")
	t.Setenv("MILEPOST_AGENT_AUTO_RESUME", "0")
	if c, err = Load(); err != nil || c.Agent.AutoResume {
		t.Fatalf("env 0 over true file = %v, %v", c.Agent.AutoResume, err)
	}

	t.Setenv("MILEPOST_AGENT_AUTO_RESUME", "maybe")
	if _, err = Load(); err == nil || !strings.Contains(err.Error(), "MILEPOST_AGENT_AUTO_RESUME") {
		t.Fatalf("env maybe error = %v", err)
	}
}

func TestLoadAgentHostURL(t *testing.T) {
	isolate(t)
	if c, err := Load(); err != nil || c.Agent.HostURL != "" {
		t.Fatalf("default = %q, %v", c.Agent.HostURL, err)
	}
	t.Setenv("MILEPOST_AGENT_HOST_URL", "http://127.0.0.1:3833/pv")
	if c, err := Load(); err != nil || c.Agent.HostURL != "http://127.0.0.1:3833/pv" {
		t.Fatalf("env = %q, %v", c.Agent.HostURL, err)
	}
}

func TestLoadRefineBackend(t *testing.T) {
	isolate(t)
	c, err := Load()
	if err != nil || c.Refine.Backend != "" || c.Refine.CodexPath != "" {
		t.Fatalf("defaults = %+v, %v", c.Refine, err)
	}
	t.Setenv("MILEPOST_REFINE_BACKEND", " codex ")
	t.Setenv("MILEPOST_REFINE_CODEX_PATH", "/x/codex")
	c, err = Load()
	if err != nil || c.Refine.Backend != "codex" || c.Refine.CodexPath != "/x/codex" {
		t.Fatalf("env = %+v, %v", c.Refine, err)
	}
	t.Setenv("MILEPOST_REFINE_CODEX_MODEL", "gpt-5.5")
	t.Setenv("MILEPOST_REFINE_CODEX_CHECK_MODEL", "gpt-5.4-mini")
	c, err = Load()
	if err != nil || c.Refine.CodexModel != "gpt-5.5" || c.Refine.CodexCheckModel != "gpt-5.4-mini" || c.Refine.Model != "" {
		t.Fatalf("codex models = %+v, %v", c.Refine, err)
	}
	t.Setenv("MILEPOST_REFINE_BACKEND", "gemini")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "refine.backend") {
		t.Errorf("an unknown backend must be an error naming the key, got %v", err)
	}
}

func TestUpdaterEnv(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MILEPOST_DATA_DIR", "/data/x")
	t.Setenv("MILEPOST_UPDATER_ENABLED", "true")
	t.Setenv("MILEPOST_UPDATER_PLIST", "/p/fuda.plist")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.Updater.Enabled || c.Updater.Plist != "/p/fuda.plist" {
		t.Errorf("Updater = %+v", c.Updater)
	}
	if c.UpdaterDir() != "/data/x/updater" {
		t.Errorf("UpdaterDir = %q", c.UpdaterDir())
	}
}

func TestUpdaterEnabledMustBeABool(t *testing.T) {
	isolate(t)
	t.Setenv("MILEPOST_UPDATER_ENABLED", "maybe")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "MILEPOST_UPDATER_ENABLED") {
		t.Errorf("err = %v, want one that names the variable", err)
	}
}

// A config from the time updates were built on the machine keeps loading, and
// says what to change. It does not turn the update on by itself.
func TestUpdaterBuildKeysWarn(t *testing.T) {
	home := isolate(t)
	dir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config.toml")
	for body, want := range map[string]string{
		"[updater]\nrepo_path = \"/x\"\n":                 "updater.enabled = true",
		"[updater]\nrepo_path = \"/x\"\nenabled = true\n": "updater.repo_path is not used",
		"[updater]\npath = \"/bin\"\nenabled = true\n":    "updater.path is not used",
	} {
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, unknown, warnings, err := Check()
		if err != nil || len(unknown) != 0 || len(warnings) != 1 || !strings.Contains(warnings[0], want) {
			t.Errorf("%q: unknown %v, warnings %v, err %v; want a warning with %q", body, unknown, warnings, err, want)
		}
	}
	if err := os.WriteFile(file, []byte("[updater]\nenabled = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, warnings, err := Check(); err != nil || len(warnings) != 0 {
		t.Errorf("warnings = %v, %v; want none", warnings, err)
	}
	t.Setenv("MILEPOST_UPDATER_REPO_PATH", "/x")
	t.Setenv("MILEPOST_UPDATER_PATH", "/bin")
	if _, _, warnings, err := Check(); err != nil || len(warnings) != 2 {
		t.Errorf("warnings = %v, %v; want one for each variable", warnings, err)
	}
}

func TestSortSection(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Sort.ReadTools) != 0 || c.Sort.CodexRead {
		t.Errorf("default Sort = %+v, want no read step", c.Sort)
	}
	cfgDir := filepath.Join(home, "cfg", "milepost")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	text := "[sort]\nread_tools = [\"mcp__slack__get_thread\", \"WebFetch(domain:docs.google.com)\"]\ncodex_read = true\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(); err != nil {
		t.Fatal(err)
	}
	if len(c.Sort.ReadTools) != 2 || c.Sort.ReadTools[1] != "WebFetch(domain:docs.google.com)" || !c.Sort.CodexRead {
		t.Errorf("Sort = %+v", c.Sort)
	}
}

func TestRefineLightModelConfig(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil || c.Refine.LightModel != "haiku" || c.Refine.CodexLightModel != "" {
		t.Fatalf("defaults: %+v, %v", c.Refine, err)
	}
	writeConfig(t, home, "[refine]\nlight_model = \"\"\ncodex_light_model = \"mini\"\n")
	c, err = Load()
	if err != nil || c.Refine.LightModel != "" || c.Refine.CodexLightModel != "mini" {
		t.Fatalf("file: %+v, %v", c.Refine, err)
	}
	t.Setenv("MILEPOST_REFINE_LIGHT_MODEL", "sonnet")
	t.Setenv("MILEPOST_REFINE_CODEX_LIGHT_MODEL", "")
	c, err = Load()
	if err != nil || c.Refine.LightModel != "sonnet" || c.Refine.CodexLightModel != "" {
		t.Fatalf("env: %+v, %v", c.Refine, err)
	}
}

func TestBackupSection(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil || c.Backup.Daily != 14 || c.Backup.Weekly != 8 || c.Backup.Monthly != 12 {
		t.Fatalf("default = %+v, %v", c.Backup, err)
	}
	writeConfig(t, home, "[backup]\ndaily = 3\nweekly = 0\nmonthly = 2\nreplaced_retention = \"48h\"\n")
	c, err = Load()
	if err != nil || c.Backup.Daily != 3 || c.Backup.Weekly != 0 || c.Backup.Monthly != 2 || time.Duration(c.Backup.ReplacedRetention) != 48*time.Hour {
		t.Fatalf("file = %+v, %v", c.Backup, err)
	}
}

func TestBackupSectionInvalidIsError(t *testing.T) {
	for _, body := range []string{"daily = 0\nweekly = 0\nmonthly = 0", "daily = -1"} {
		home := isolate(t)
		writeConfig(t, home, "[backup]\n"+body+"\n")
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "backup") {
			t.Errorf("%q: err = %v", body, err)
		}
	}
}

func TestPushSubjectDefault(t *testing.T) {
	isolate(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Push.Subject != "mailto:milepost@localhost" {
		t.Errorf("Push.Subject = %q", c.Push.Subject)
	}
}

func TestRunnerAutoUpdateConfig(t *testing.T) {
	home := isolate(t)
	c, err := Load()
	if err != nil || !c.Runner.AutoUpdate {
		t.Fatalf("default = %v, %v, want true", c.Runner.AutoUpdate, err)
	}
	writeConfig(t, home, "[runner]\nauto_update = false\n")
	if c, err = Load(); err != nil || c.Runner.AutoUpdate {
		t.Fatalf("file false = %v, %v", c.Runner.AutoUpdate, err)
	}
	t.Setenv("MILEPOST_RUNNER_AUTO_UPDATE", "1")
	if c, err = Load(); err != nil || !c.Runner.AutoUpdate {
		t.Fatalf("env 1 over false file = %v, %v", c.Runner.AutoUpdate, err)
	}
	t.Setenv("MILEPOST_RUNNER_AUTO_UPDATE", "maybe")
	if _, err = Load(); err == nil || !strings.Contains(err.Error(), "MILEPOST_RUNNER_AUTO_UPDATE") {
		t.Fatalf("bad env = %v", err)
	}
}
