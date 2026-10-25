// Package config resolves fuda settings: defaults, then config.toml, then environment.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	defaultListen = "127.0.0.1:3832"
	defaultURL    = "http://127.0.0.1:3832"
)

// Config holds the settings shared by the server, CLI and MCP bridge.
type Config struct {
	Listen  string `toml:"listen"`
	DataDir string `toml:"data_dir"`
	URL     string `toml:"url"`
	Actor   string `toml:"actor"`
	Token   string `toml:"token"`
	// MCPRemote lets /mcp answer requests forwarded with a non-loopback Host,
	// as Tailscale Serve does. Off by default (DNS rebinding protection).
	MCPRemote bool   `toml:"mcp_remote"`
	Refine    Refine `toml:"refine"`
}

// Refine configures the refine feature (claude -p runs on tasks).
type Refine struct {
	// ClaudePath is the claude binary. Empty means look it up at startup.
	ClaudePath    string   `toml:"claude_path"`
	Timeout       Duration `toml:"timeout"`
	MaxConcurrent int      `toml:"max_concurrent"`
	// Language is used when a project has no refine language of its own.
	Language string `toml:"language"`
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
		Listen: defaultListen, DataDir: defaultDataDir(), URL: defaultURL,
		Refine: Refine{Timeout: Duration(5 * time.Minute), MaxConcurrent: 2, Language: "Japanese"},
	}
}

// DBPath is the SQLite database file inside DataDir.
func (c Config) DBPath() string { return filepath.Join(c.DataDir, "fuda.db") }

// Load applies defaults, then the config file if present, then FUDA_* env vars.
func Load() (Config, error) {
	c := Default()
	path := configFilePath()
	md, err := toml.DecodeFile(path, &c)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return Config{}, fmt.Errorf("read %s: %w", path, err)
	default:
		if u := md.Undecoded(); len(u) > 0 {
			return Config{}, fmt.Errorf("%s: unknown keys: %v", path, u)
		}
	}
	for env, dst := range map[string]*string{
		"FUDA_LISTEN":   &c.Listen,
		"FUDA_DATA_DIR": &c.DataDir,
		"FUDA_URL":      &c.URL,
		"FUDA_ACTOR":    &c.Actor,
		"FUDA_TOKEN":    &c.Token,

		"FUDA_REFINE_CLAUDE_PATH": &c.Refine.ClaudePath,
		"FUDA_REFINE_LANGUAGE":    &c.Refine.Language,
	} {
		if v := os.Getenv(env); v != "" {
			*dst = v
		}
	}
	if v := os.Getenv("FUDA_MCP_REMOTE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("FUDA_MCP_REMOTE=%q: want 1, true, 0 or false", v)
		}
		c.MCPRemote = b
	}
	if v := os.Getenv("FUDA_REFINE_TIMEOUT"); v != "" {
		if err := c.Refine.Timeout.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("FUDA_REFINE_TIMEOUT=%q: want a duration such as 5m", v)
		}
	}
	if v := os.Getenv("FUDA_REFINE_MAX_CONCURRENT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("FUDA_REFINE_MAX_CONCURRENT=%q: want an integer", v)
		}
		c.Refine.MaxConcurrent = n
	}
	// Checked after the env pass so the message names whichever source was wrong.
	if c.Refine.Timeout <= 0 {
		return Config{}, errors.New("refine timeout (config key refine.timeout or FUDA_REFINE_TIMEOUT) must be positive")
	}
	if c.Refine.MaxConcurrent < 1 {
		return Config{}, errors.New("refine max_concurrent (config key refine.max_concurrent or FUDA_REFINE_MAX_CONCURRENT) must be at least 1")
	}
	return c, nil
}

func configFilePath() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "fuda", "config.toml")
	}
	return filepath.Join(homeDir(), ".config", "fuda", "config.toml")
}

func defaultDataDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "fuda")
	}
	return filepath.Join(homeDir(), ".local", "share", "fuda")
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "."
}
