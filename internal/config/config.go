// Package config resolves fuda settings: defaults, then config.toml, then environment.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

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
}

// Default returns the built-in settings (no config file, no environment).
func Default() Config {
	return Config{Listen: defaultListen, DataDir: defaultDataDir(), URL: defaultURL}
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
	} {
		if v := os.Getenv(env); v != "" {
			*dst = v
		}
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
