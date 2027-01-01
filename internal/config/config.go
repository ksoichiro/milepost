// Package config resolves milepost settings: defaults, then config.toml, then environment.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	defaultListen = "127.0.0.1:3832"
	defaultURL    = "http://127.0.0.1:3832"
	// defaultLanguage matches the English default launch template.
	defaultLanguage = "English"
)

// Config holds the settings shared by the server, CLI and MCP bridge.
type Config struct {
	Listen  string `toml:"listen"`
	DataDir string `toml:"data_dir"`
	URL     string `toml:"url"`
	Actor   string `toml:"actor"`
	// Token is the resolved bearer token. Load fills it from MILEPOST_TOKEN,
	// TokenCommand, the token file, then the deprecated config key "token".
	Token string `toml:"token"`
	// TokenCommand is a shell command whose standard output is the token, so
	// that config.toml holds no secret (a keychain or password manager lookup).
	TokenCommand string `toml:"token_command"`
	// TokenFile is the file holding the token. Empty means "token" next to
	// config.toml, which may be absent.
	TokenFile string `toml:"token_file"`
	// MCPRemote lets /mcp answer requests forwarded with a non-loopback Host,
	// as Tailscale Serve does. Off by default (DNS rebinding protection).
	MCPRemote bool `toml:"mcp_remote"`
	// MCPOAuthOrigin opts in to OAuth on a configured HTTPS origin.
	MCPOAuthOrigin string `toml:"mcp_oauth_origin"`
	// BasePath is the URL prefix the server lives under behind a proxy. Load
	// normalizes it to start and end with "/"; "/" means no prefix.
	BasePath string `toml:"base_path"`
	// InstanceLabel names this server in the web UI (shown by preview servers).
	InstanceLabel string `toml:"instance_label"`
	// Language is the server-wide default language of agent sessions, Refine,
	// chat and MCP instructions, used when a project has none of its own.
	// Load fills it from the deprecated refine.language when unset, then with
	// defaultLanguage.
	Language string        `toml:"language"`
	Refine   Refine        `toml:"refine"`
	Agent    Agent         `toml:"agent"`
	GitHub   GitHub        `toml:"github"`
	Push     Push          `toml:"push"`
	Updater  Updater       `toml:"updater"`
	Runner   RunnerOptions `toml:"runner"`
	Repos    Repos         `toml:"repos"`
	Sort     Sort          `toml:"sort"`
	Backup   Backup        `toml:"backup"`
}

// Backup is the retention of database backups (backups/milepost-*.db and the
// milepost.db.replaced-* files that "milepost data restore" leaves). The
// server prunes after each backup and "milepost data prune" does it on demand.
type Backup struct {
	// Daily, Weekly and Monthly are how many days, ISO weeks and months that
	// have a backup keep their newest one.
	Daily   int `toml:"daily"`
	Weekly  int `toml:"weekly"`
	Monthly int `toml:"monthly"`
	// ReplacedRetention is how long a milepost.db.replaced-* file is kept.
	ReplacedRetention Duration `toml:"replaced_retention"`
}

// Sort configures how inbox sorting reads the links of a task (design:
// fuda-inbox, section 6.1).
type Sort struct {
	// ReadTools are the tools, in claude's own syntax, the read step may call,
	// for example "mcp__slack__get_thread" or "WebFetch(domain:docs.google.com)".
	// Empty means no read step with claude.
	ReadTools []string `toml:"read_tools"`
	// CodexRead lets the read step run with codex, with the owner's whole Codex
	// configuration (its MCP servers and network access).
	CodexRead bool `toml:"codex_read"`
	// Delay is how long an inbox task must stay unedited before the server
	// sorts it on its own. It has no Preferences setting: it applies to the
	// one inbox project.
	Delay Duration `toml:"delay"`
}

// Repos configures the repositories milepost creates and clones for projects
// (design: fuda-inbox, section 8).
type Repos struct {
	// Dir holds one directory per managed repository. A leading "~/" is
	// expanded at load.
	Dir string `toml:"dir"`
}

// DefaultLaunchdLabel is the label of the server's launchd agent, the default
// of LAUNCHD_LABEL in the Makefile.
const DefaultLaunchdLabel = "com.ksoichiro.milepost"

// Updater configures the remote update (design: milepost-web-update). The
// server offers it, and the updater serves it, only with Enabled.
type Updater struct {
	Enabled bool `toml:"enabled"`
	// Label is the launchd label of the production agent. The updater agent
	// is Label+"-updater". It follows the label the plists were installed with
	// (LAUNCHD_LABEL of make install-plists).
	Label string `toml:"label"`
	// Plist is the production agent's plist, loaded again after the swap.
	// Empty means ~/Library/LaunchAgents/<Label>.plist.
	Plist string `toml:"plist"`
	// RepoPath and Path were the checkout an update built from and the PATH of
	// the build. Updates install the published binaries now, so both are only
	// read to say that they have no effect. They stay defined because an unknown
	// key fails `milepost config check`, and with it every update.
	RepoPath string `toml:"repo_path"`
	Path     string `toml:"path"`
}

// RunnerOptions configures this machine as a runner. What it is registered with
// is in runner.toml instead, which milepost writes itself.
type RunnerOptions struct {
	// AutoUpdate lets the runner replace its binary by the signed build of the
	// commit its server runs (design: milepost-web-update, section 5).
	AutoUpdate bool `toml:"auto_update"`
}

// UpdaterDir is where the server and the updater agent exchange requests and
// status.
func (c Config) UpdaterDir() string { return filepath.Join(c.DataDir, "updater") }

// Push configures Web Push.
type Push struct {
	// Subject is the VAPID contact (a mailto: or https: URL) that push
	// services may use to reach the operator.
	Subject string `toml:"subject"`
}

// Agent configures agent sessions (design 4.15).
type Agent struct {
	// IdleTimeout ends a session's claude after this long waiting for the owner.
	IdleTimeout Duration `toml:"idle_timeout"`
	// LogRetention is how long the host spool and log of a finished session
	// are kept before the server removes them.
	LogRetention Duration `toml:"log_retention"`
	// WorktreeDir is the root of session worktrees, outside the repository.
	// A leading "~/" is expanded at load.
	WorktreeDir string `toml:"worktree_dir"`
	// Stub runs the stub claude instead of a real one (previews, e2e) and
	// lets the agent endpoints work without a server token.
	Stub bool `toml:"stub"`
	// HostURL overrides the URL hosts reach the server at, which defaults to
	// the listen address. A preview sets it to its proxy URL: hosts outlive
	// the server, and the port it listens on changes at every restart.
	HostURL string `toml:"host_url"`
	// AutoResume is the default for resuming a session stopped by the usage
	// limit once it resets. The Preferences value wins.
	AutoResume bool `toml:"auto_resume"`
	// Model, Effort and Mode prefill the Start agent dialog when Preferences
	// sets none (the web UI value wins). Empty means unset.
	Model  string `toml:"model"`
	Effort string `toml:"effort"`
	Mode   string `toml:"mode"`
	// Backend ("claude" or "codex") and the CodexModel, CodexEffort and
	// CodexMode choices prefill the dialog the same way, apart from the
	// Claude ones because the choices differ.
	Backend     string `toml:"backend"`
	CodexModel  string `toml:"codex_model"`
	CodexEffort string `toml:"codex_effort"`
	CodexMode   string `toml:"codex_mode"`
}

// GitHub configures the gh CLI used for pull request status.
type GitHub struct {
	// GhPath is the gh binary. Empty means look it up at startup.
	GhPath string `toml:"gh_path"`
}

// Refine configures the refine feature (claude -p or codex exec runs on tasks).
type Refine struct {
	// Backend is the CLI a refine run uses when the start does not name one:
	// "claude" or "codex". Empty means claude. The server resolves both CLIs and
	// each run picks one, so the model settings are per CLI.
	Backend string `toml:"backend"`
	// CodexPath is the codex binary. Empty means look it up at startup.
	CodexPath string `toml:"codex_path"`
	// ClaudePath is the claude binary. Empty means look it up at startup.
	ClaudePath    string   `toml:"claude_path"`
	Timeout       Duration `toml:"timeout"`
	MaxConcurrent int      `toml:"max_concurrent"`
	// Language is the deprecated spelling of Config.Language. It is still read
	// so that an existing config does not silently fall back to the default.
	Language string `toml:"language"`
	// Model is passed to claude --model when no model is set in Preferences
	// (the web UI value wins). Empty means the Claude Code default.
	Model string `toml:"model"`
	// CheckModel runs the blank-label check of a claude run when no model is set
	// in Preferences. Empty means the built-in default.
	CheckModel string `toml:"check_model"`
	// CodexModel and CodexCheckModel are the same for codex runs. Empty leaves
	// the choice to Codex, as Claude aliases such as sonnet mean nothing to it.
	CodexModel      string `toml:"codex_model"`
	CodexCheckModel string `toml:"codex_check_model"`
	LightModel      string `toml:"light_model"`
	CodexLightModel string `toml:"codex_light_model"`
	// AutoStartDelay is how long a task must stay unedited before automatic
	// refine starts on it, when no delay is set in Preferences.
	AutoStartDelay Duration `toml:"auto_start_delay"`
	// AutoStartLimit is how many runs one tick may start, when no limit is
	// set in Preferences.
	AutoStartLimit int `toml:"auto_start_limit"`
}

// Duration is a time.Duration that TOML reads from a string such as "5m".
type Duration time.Duration

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

// Default returns the built-in settings (no config file, no environment).
func Default() Config {
	return Config{
		Listen: defaultListen, DataDir: defaultDataDir(), URL: defaultURL, BasePath: "/",
		Updater: Updater{Label: DefaultLaunchdLabel},
		Runner:  RunnerOptions{AutoUpdate: true},
		Refine:  Refine{LightModel: model.DefaultLightModel, Timeout: Duration(5 * time.Minute), MaxConcurrent: 2, AutoStartDelay: Duration(model.DefaultRefineAutoStartDelay), AutoStartLimit: model.DefaultRefineAutoStartLimit},
		Push:    Push{Subject: "mailto:milepost@localhost"},
		Agent:   Agent{IdleTimeout: Duration(12 * time.Hour), LogRetention: Duration(7 * 24 * time.Hour), WorktreeDir: filepath.Join(stateDir(), "worktrees"), AutoResume: true},
		Repos:   Repos{Dir: filepath.Join(stateDir(), "repos")},
		Sort:    Sort{Delay: Duration(model.DefaultSortDelay)},
		Backup:  Backup{Daily: 14, Weekly: 8, Monthly: 12, ReplacedRetention: Duration(30 * 24 * time.Hour)},
	}
}

// DBPath is the SQLite database file inside DataDir.
func (c Config) DBPath() string { return filepath.Join(c.DataDir, dbFileName) }

// LocalURL reports whether URL names this machine by a loopback address. The
// machine's own tailnet name counts as remote: nothing here can tell it from the
// name of another machine.
func (c Config) LocalURL() bool {
	u, err := url.Parse(c.URL)
	if err != nil {
		return false
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback())
}

// Load applies defaults, then the config file if present, then MILEPOST_* env vars.
// Keys this build does not know are ignored with a warning on stderr: the file
// is shared by every binary, so a newer one may have added keys that an older
// one (after a rollback, or before a deploy) must still start with. Typos are
// caught by Check instead.
func Load() (Config, error) { return loadWarn(true) }

// LoadWithoutToken is Load for a machine that only runs work for a server
// elsewhere. The server token is not needed there, so a token_command is not
// run and Token stays empty.
func LoadWithoutToken() (Config, error) { return loadWarn(false) }

func loadWarn(token bool) (Config, error) {
	c, n, err := loadWith(token)
	if len(n.unknown) > 0 {
		fmt.Fprintf(os.Stderr, "warning: %s: ignoring unknown keys %v\n", configFilePath(), n.unknown)
	}
	for _, w := range n.warnings {
		fmt.Fprintln(os.Stderr, "warning: "+w)
	}
	// Still honored, but a note is needed so that the old name gets replaced.
	if err == nil && c.Refine.Language != "" {
		fmt.Fprintln(os.Stderr, "warning: refine.language / MILEPOST_REFINE_LANGUAGE is deprecated, use language / MILEPOST_LANGUAGE (the new key wins when both are set)")
	}
	return c, err
}

// Check loads the configuration like Load and returns the config file's
// unknown keys instead of ignoring them, for `milepost config check`. Warnings are
// the notes Load prints that do not stop a start.
func Check() (path string, unknown, warnings []string, err error) {
	_, n, err := load()
	return configFilePath(), n.unknown, n.warnings, err
}

// loadNotes are what load finds besides errors.
type loadNotes struct {
	unknown  []string
	warnings []string
}

func load() (Config, loadNotes, error) { return loadWith(true) }

func loadWith(token bool) (Config, loadNotes, error) {
	var n loadNotes
	c, err := loadInto(&n, token)
	return c, n, err
}

// loadInto records its notes in n, so that the many error returns below stay
// two-valued.
func loadInto(n *loadNotes, token bool) (Config, error) {
	c := Default()
	path := configFilePath()
	md, err := toml.DecodeFile(path, &c)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return Config{}, fmt.Errorf("read %s: %w", path, err)
	default:
		for _, k := range md.Undecoded() {
			n.unknown = append(n.unknown, k.String())
		}
	}
	if token {
		tok, warnings, err := resolveToken(c, path)
		if err != nil {
			return Config{}, err
		}
		c.Token = tok
		n.warnings = append(n.warnings, warnings...)
	} else {
		c.Token = ""
	}
	for env, dst := range map[string]*string{
		"MILEPOST_BASE_PATH":      &c.BasePath,
		"MILEPOST_INSTANCE_LABEL": &c.InstanceLabel,
		"MILEPOST_LISTEN":         &c.Listen,
		"MILEPOST_DATA_DIR":       &c.DataDir,
		"MILEPOST_URL":            &c.URL,
		"MILEPOST_ACTOR":          &c.Actor,

		"MILEPOST_REFINE_BACKEND":     &c.Refine.Backend,
		"MILEPOST_REFINE_CODEX_PATH":  &c.Refine.CodexPath,
		"MILEPOST_REFINE_CLAUDE_PATH": &c.Refine.ClaudePath,
		"MILEPOST_LANGUAGE":           &c.Language,
		"MILEPOST_REFINE_LANGUAGE":    &c.Refine.Language,
		"MILEPOST_REFINE_MODEL":       &c.Refine.Model,
		"MILEPOST_REFINE_CHECK_MODEL": &c.Refine.CheckModel,

		"MILEPOST_REFINE_CODEX_MODEL":       &c.Refine.CodexModel,
		"MILEPOST_REFINE_CODEX_CHECK_MODEL": &c.Refine.CodexCheckModel,

		"MILEPOST_AGENT_WORKTREE_DIR": &c.Agent.WorktreeDir,
		"MILEPOST_REPOS_DIR":          &c.Repos.Dir,
		"MILEPOST_AGENT_MODEL":        &c.Agent.Model,
		"MILEPOST_AGENT_EFFORT":       &c.Agent.Effort,
		"MILEPOST_AGENT_MODE":         &c.Agent.Mode,
		"MILEPOST_AGENT_BACKEND":      &c.Agent.Backend,
		"MILEPOST_AGENT_CODEX_MODEL":  &c.Agent.CodexModel,
		"MILEPOST_AGENT_CODEX_EFFORT": &c.Agent.CodexEffort,
		"MILEPOST_AGENT_CODEX_MODE":   &c.Agent.CodexMode,
		"MILEPOST_GH_PATH":            &c.GitHub.GhPath,
		"MILEPOST_PUSH_SUBJECT":       &c.Push.Subject,
	} {
		if v := os.Getenv(env); v != "" {
			*dst = v
		}
	}
	for env, dst := range map[string]*string{"MILEPOST_REFINE_LIGHT_MODEL": &c.Refine.LightModel, "MILEPOST_REFINE_CODEX_LIGHT_MODEL": &c.Refine.CodexLightModel} {
		if v, ok := os.LookupEnv(env); ok {
			*dst = v
		}
	}
	if v, ok := os.LookupEnv("MILEPOST_MCP_OAUTH_ORIGIN"); ok {
		c.MCPOAuthOrigin = v
	}
	if v := os.Getenv("MILEPOST_MCP_REMOTE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("MILEPOST_MCP_REMOTE=%q: want 1, true, 0 or false", v)
		}
		c.MCPRemote = b
	}
	if v := os.Getenv("MILEPOST_REFINE_TIMEOUT"); v != "" {
		if err := c.Refine.Timeout.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("MILEPOST_REFINE_TIMEOUT=%q: want a duration such as 5m", v)
		}
	}
	if v := os.Getenv("MILEPOST_REFINE_AUTO_START_DELAY"); v != "" {
		if err := c.Refine.AutoStartDelay.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("MILEPOST_REFINE_AUTO_START_DELAY=%q: want a duration such as 5m", v)
		}
	}
	if v := os.Getenv("MILEPOST_SORT_DELAY"); v != "" {
		if err := c.Sort.Delay.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("MILEPOST_SORT_DELAY=%q: want a duration such as 1m", v)
		}
	}
	if v := os.Getenv("MILEPOST_REFINE_AUTO_START_LIMIT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("MILEPOST_REFINE_AUTO_START_LIMIT=%q: want an integer", v)
		}
		c.Refine.AutoStartLimit = n
	}
	if v := os.Getenv("MILEPOST_REFINE_MAX_CONCURRENT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("MILEPOST_REFINE_MAX_CONCURRENT=%q: want an integer", v)
		}
		c.Refine.MaxConcurrent = n
	}
	if v := os.Getenv("MILEPOST_AGENT_IDLE_TIMEOUT"); v != "" {
		if err := c.Agent.IdleTimeout.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("MILEPOST_AGENT_IDLE_TIMEOUT=%q: want a duration such as 12h", v)
		}
	}
	if v := os.Getenv("MILEPOST_AGENT_LOG_RETENTION"); v != "" {
		if err := c.Agent.LogRetention.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("MILEPOST_AGENT_LOG_RETENTION=%q: want a duration such as 168h", v)
		}
	}
	if v := os.Getenv("MILEPOST_AGENT_STUB"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("MILEPOST_AGENT_STUB=%q: want 1, true, 0 or false", v)
		}
		c.Agent.Stub = b
	}
	if v := os.Getenv("MILEPOST_UPDATER_ENABLED"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("MILEPOST_UPDATER_ENABLED=%q: want 1, true, 0 or false", v)
		}
		c.Updater.Enabled = b
	}
	if v := os.Getenv("MILEPOST_UPDATER_REPO_PATH"); v != "" {
		c.Updater.RepoPath = v
	}
	if c.Updater.RepoPath != "" {
		w := "updater.repo_path is not used any more, because updates install the published binaries: remove it"
		if !c.Updater.Enabled {
			w += " and set updater.enabled = true to keep the update from the web UI"
		}
		n.warnings = append(n.warnings, w)
	}
	if v := os.Getenv("MILEPOST_UPDATER_PATH"); v != "" {
		c.Updater.Path = v
	}
	if c.Updater.Path != "" {
		n.warnings = append(n.warnings, "updater.path is not used any more, because updates build nothing: remove it")
	}
	if v := os.Getenv("MILEPOST_UPDATER_LABEL"); v != "" {
		c.Updater.Label = v
	}
	if v := os.Getenv("MILEPOST_UPDATER_PLIST"); v != "" {
		c.Updater.Plist = v
	}
	if v := os.Getenv("MILEPOST_AGENT_HOST_URL"); v != "" {
		c.Agent.HostURL = v
	}
	if v := os.Getenv("MILEPOST_RUNNER_AUTO_UPDATE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("MILEPOST_RUNNER_AUTO_UPDATE=%q: want 1, true, 0 or false", v)
		}
		c.Runner.AutoUpdate = b
	}
	if v := os.Getenv("MILEPOST_AGENT_AUTO_RESUME"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("MILEPOST_AGENT_AUTO_RESUME=%q: want 1, true, 0 or false", v)
		}
		c.Agent.AutoResume = b
	}
	if c.Agent.IdleTimeout <= 0 {
		return Config{}, errors.New("agent idle_timeout (config key agent.idle_timeout or MILEPOST_AGENT_IDLE_TIMEOUT) must be positive")
	}
	if c.Agent.LogRetention <= 0 {
		return Config{}, errors.New("agent log_retention (config key agent.log_retention or MILEPOST_AGENT_LOG_RETENTION) must be positive")
	}
	// A relative root would resolve against the repository in git -C, which
	// puts worktrees inside it.
	abs, err := absDir(c.Agent.WorktreeDir)
	if err != nil {
		return Config{}, fmt.Errorf("agent worktree_dir %q: %w", c.Agent.WorktreeDir, err)
	}
	c.Agent.WorktreeDir = abs
	// Stored in projects.repo_path, which must be absolute.
	if c.Repos.Dir, err = absDir(c.Repos.Dir); err != nil {
		return Config{}, fmt.Errorf("repos dir %q: %w", c.Repos.Dir, err)
	}
	if c.Backup.Daily < 0 || c.Backup.Weekly < 0 || c.Backup.Monthly < 0 || c.Backup.ReplacedRetention < 0 {
		return Config{}, errors.New("backup daily, weekly, monthly and replaced_retention must not be negative")
	}
	if c.Backup.Daily+c.Backup.Weekly+c.Backup.Monthly == 0 {
		return Config{}, errors.New("backup needs at least one of daily, weekly and monthly above zero, or every backup would be deleted")
	}
	// Checked after the env pass so the message names whichever source was wrong.
	if c.Refine.Timeout <= 0 {
		return Config{}, errors.New("refine timeout (config key refine.timeout or MILEPOST_REFINE_TIMEOUT) must be positive")
	}
	if c.Refine.MaxConcurrent < 1 {
		return Config{}, errors.New("refine max_concurrent (config key refine.max_concurrent or MILEPOST_REFINE_MAX_CONCURRENT) must be at least 1")
	}
	if _, err := model.ParseRefineAutoStartDelay(time.Duration(c.Refine.AutoStartDelay).String()); err != nil {
		return Config{}, fmt.Errorf("refine auto_start_delay (config key refine.auto_start_delay or MILEPOST_REFINE_AUTO_START_DELAY): %w", err)
	}
	if _, err := model.ParseSortDelay(time.Duration(c.Sort.Delay).String()); err != nil {
		return Config{}, fmt.Errorf("sort delay (config key sort.delay or MILEPOST_SORT_DELAY): %w", err)
	}
	if err := model.ValidateRefineAutoStartLimit(c.Refine.AutoStartLimit); err != nil {
		return Config{}, fmt.Errorf("refine auto_start_limit (config key refine.auto_start_limit or MILEPOST_REFINE_AUTO_START_LIMIT): %w", err)
	}
	switch c.Refine.Backend = strings.TrimSpace(c.Refine.Backend); c.Refine.Backend {
	case "", model.RefineBackendClaude, model.RefineBackendCodex:
	default:
		return Config{}, fmt.Errorf("refine backend %q (config key refine.backend or MILEPOST_REFINE_BACKEND) must be %q or %q", c.Refine.Backend, model.RefineBackendClaude, model.RefineBackendCodex)
	}
	m, err := model.NormalizeRefineModel(c.Refine.Model)
	if err != nil {
		return Config{}, fmt.Errorf("refine model (config key refine.model or MILEPOST_REFINE_MODEL): %w", err)
	}
	c.Refine.Model = m
	cm, err := model.NormalizeRefineModel(c.Refine.CheckModel)
	if err != nil {
		return Config{}, fmt.Errorf("refine check_model (config key refine.check_model or MILEPOST_REFINE_CHECK_MODEL): %w", err)
	}
	c.Refine.CheckModel = cm
	for _, f := range []struct {
		name string
		dst  *string
	}{{"refine.light_model / MILEPOST_REFINE_LIGHT_MODEL", &c.Refine.LightModel}, {"refine.codex_light_model / MILEPOST_REFINE_CODEX_LIGHT_MODEL", &c.Refine.CodexLightModel}} {
		v, err := model.NormalizeRefineModel(*f.dst)
		if err != nil {
			return Config{}, fmt.Errorf("%s: %w", f.name, err)
		}
		*f.dst = v
	}
	for _, f := range []struct {
		name, env string
		dst       *string
		norm      func(string) (string, error)
	}{
		{"model", "MILEPOST_AGENT_MODEL", &c.Agent.Model, model.NormalizeAgentModel},
		{"effort", "MILEPOST_AGENT_EFFORT", &c.Agent.Effort, model.NormalizeAgentEffort},
		{"mode", "MILEPOST_AGENT_MODE", &c.Agent.Mode, model.NormalizeAgentMode},
		{"backend", "MILEPOST_AGENT_BACKEND", &c.Agent.Backend, model.NormalizeAgentBackend},
		{"codex_model", "MILEPOST_AGENT_CODEX_MODEL", &c.Agent.CodexModel, model.NormalizeCodexModel},
		{"codex_effort", "MILEPOST_AGENT_CODEX_EFFORT", &c.Agent.CodexEffort, model.NormalizeCodexEffort},
		{"codex_mode", "MILEPOST_AGENT_CODEX_MODE", &c.Agent.CodexMode, model.NormalizeCodexMode},
	} {
		v, err := f.norm(*f.dst)
		if err != nil {
			return Config{}, fmt.Errorf("agent %s (config key agent.%s or %s): %w", f.name, f.name, f.env, err)
		}
		*f.dst = v
	}
	// Normalize after env is applied so every source gets the same checks.
	bp, err := NormalizeBasePath(c.BasePath)
	if err != nil {
		return Config{}, fmt.Errorf("base_path / MILEPOST_BASE_PATH: %w", err)
	}
	c.BasePath = bp
	// The deprecated refine.language only fills in when the new key is unset.
	if c.Language == "" {
		c.Language = c.Refine.Language
	}
	if c.Language == "" {
		c.Language = defaultLanguage
	}
	return c, nil
}

// NormalizeBasePath returns s as a URL path prefix that starts and ends with
// "/". Segments are limited to unreserved URL characters, and "." and ".."
// are refused, so the result is safe to embed in routes and HTML unescaped.
func NormalizeBasePath(s string) (string, error) {
	t := strings.Trim(s, "/")
	if t == "" {
		return "/", nil
	}
	for _, seg := range strings.Split(t, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid base path %q: empty, . or .. segment", s)
		}
		for _, r := range seg {
			if !isSegmentChar(r) {
				return "", fmt.Errorf("invalid base path %q: character %q not allowed", s, r)
			}
		}
	}
	return "/" + t + "/", nil
}

func isSegmentChar(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
		r == '.' || r == '_' || r == '~' || r == '-'
}

// absDir expands a leading "~/" and makes p absolute.
func absDir(p string) (string, error) {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		p = filepath.Join(homeDir(), rest)
	}
	return filepath.Abs(p)
}

// configFilePath is config.toml in the milepost config dir.
func configFilePath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(homeDir(), ".config")
	}
	return filepath.Join(base, "milepost", "config.toml")
}

func defaultDataDir() string {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		base = filepath.Join(homeDir(), ".local", "share")
	}
	return filepath.Join(base, "milepost")
}

// stateDir holds worktrees and clones the server creates.
func stateDir() string {
	return filepath.Join(homeDir(), ".milepost")
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "."
}
