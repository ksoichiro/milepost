package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"github.com/ksoichiro/milepost/internal/model"
)

// Runner is runner.toml, which `milepost runner register` writes on a machine
// that runs work for a server elsewhere.
type Runner struct {
	URL   string `toml:"url"`
	Name  string `toml:"name"`
	Token string `toml:"token"`
	// MaxAI and MaxOps are how many jobs of each class run at a time.
	MaxAI  int `toml:"max_ai"`
	MaxOps int `toml:"max_ops"`
}

// RunnerFilePath is runner.toml next to config.toml.
func RunnerFilePath() string { return filepath.Join(filepath.Dir(configFilePath()), "runner.toml") }

// LoadRunner reads runner.toml.
func LoadRunner() (Runner, error) {
	path := RunnerFilePath()
	r := Runner{MaxAI: model.DefaultRunnerMaxAI, MaxOps: model.DefaultRunnerMaxOps}
	if _, err := toml.DecodeFile(path, &r); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Runner{}, fmt.Errorf("%s does not exist, run `milepost runner register` first", path)
		}
		return Runner{}, fmt.Errorf("read %s: %w", path, err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return Runner{}, err
	}
	switch {
	case fi.Mode().Perm()&0o077 != 0:
		return Runner{}, fmt.Errorf("%s holds a token and can be read by others, run `chmod 600` on it", path)
	case r.Token == "":
		return Runner{}, fmt.Errorf("%s: token is empty, run `milepost runner register` again", path)
	case r.MaxAI < 1 || r.MaxOps < 1 || r.MaxAI > 100 || r.MaxOps > 100:
		return Runner{}, fmt.Errorf("%s: max_ai and max_ops must be between 1 and 100", path)
	}
	if err := CheckRunnerURL(r.URL); err != nil {
		return Runner{}, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// SaveRunner replaces runner.toml, readable by its owner only.
func SaveRunner(r Runner) error {
	path := RunnerFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// CreateTemp makes the file 0600, so the token is never readable by others.
	f, err := os.CreateTemp(filepath.Dir(path), ".runner-*.toml")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	err = toml.NewEncoder(f).Encode(r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return os.Rename(f.Name(), path)
}

// CheckRunnerURL refuses a server a runner must not talk to: its token and the
// contents of repositories would cross the network unencrypted.
func CheckRunnerURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("server URL %q is not valid", raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme == "http" && (u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())) {
		return nil
	}
	return fmt.Errorf("server URL %s must use https, or http on this machine", raw)
}
