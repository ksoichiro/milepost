package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// tokenCommandTimeout bounds token_command. It leaves room for a password
// manager that asks to unlock, yet a hung command cannot stall every CLI call.
const tokenCommandTimeout = 30 * time.Second

// resolveToken picks the bearer token: MILEPOST_TOKEN, then the file
// MILEPOST_TOKEN_FILE names (an agent session on a runner), then token_command, then the
// token file, then the deprecated "token" key of config.toml (c.Token as
// decoded from the file). A configured source that fails is an error rather
// than a fall through, because an empty token starts the server without
// authentication. Warnings never contain the token.
func resolveToken(c Config, configPath string) (string, []string, error) {
	var warnings []string
	legacy := c.Token
	if legacy != "" {
		warnings = append(warnings, fmt.Sprintf("%s: the token key is deprecated, move the token to a token file (default %s, or token_file) or token_command", configPath, defaultTokenFile(configPath)))
	}
	if v := os.Getenv("MILEPOST_TOKEN"); v != "" {
		return v, warnings, nil
	}
	if p := os.Getenv("MILEPOST_TOKEN_FILE"); p != "" {
		tok, found, warn, err := readTokenFile(p)
		switch {
		case err != nil:
			return "", nil, fmt.Errorf("MILEPOST_TOKEN_FILE: %w", err)
		case !found:
			return "", nil, fmt.Errorf("MILEPOST_TOKEN_FILE %s: %w", p, fs.ErrNotExist)
		case warn != "":
			warnings = append(warnings, warn)
		}
		return tok, warnings, nil
	}
	if cmd := strings.TrimSpace(c.TokenCommand); cmd != "" {
		tok, err := runTokenCommand(cmd)
		if err != nil {
			return "", nil, fmt.Errorf("token_command: %w", err)
		}
		return tok, warnings, nil
	}
	path, explicit := defaultTokenFile(configPath), false
	if c.TokenFile != "" {
		path, explicit = tokenFilePath(c.TokenFile, configPath), true
	}
	tok, found, warn, err := readTokenFile(path)
	switch {
	case err != nil && explicit:
		return "", nil, fmt.Errorf("token_file: %w", err)
	case err != nil:
		return "", nil, fmt.Errorf("token file: %w", err)
	case found:
		if warn != "" {
			warnings = append(warnings, warn)
		}
		return tok, warnings, nil
	case explicit:
		return "", nil, fmt.Errorf("token_file %s: %w", path, fs.ErrNotExist)
	}
	return legacy, warnings, nil
}

func defaultTokenFile(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "token")
}

// tokenFilePath expands a leading "~/" and resolves a relative path against
// the config directory, so the server under launchd and a CLI started anywhere
// read the same file.
func tokenFilePath(p, configPath string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(homeDir(), rest)
	}
	if !filepath.IsAbs(p) {
		return filepath.Join(filepath.Dir(configPath), p)
	}
	return p
}

// readTokenFile reports found=false only when the file does not exist. An
// existing but empty file is an error: it means a token was meant.
func readTokenFile(path string) (tok string, found bool, warning string, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, "", nil
	}
	if err != nil {
		return "", false, "", err
	}
	tok = strings.TrimSpace(string(b))
	if tok == "" {
		return "", false, "", fmt.Errorf("%s is empty", path)
	}
	if fi, err := os.Stat(path); err == nil && fi.Mode().Perm()&0o077 != 0 {
		warning = fmt.Sprintf("%s is readable by other users, run chmod 600 on it", path)
	}
	return tok, true, warning, nil
}

func runTokenCommand(command string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), tokenCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	var out bytes.Buffer
	cmd.Stdout = &out
	// Prompts and errors of the helper reach the user (or the server log).
	cmd.Stderr = os.Stderr
	// A child of the shell that keeps stdout open must not hold Load forever.
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("timed out after %s", tokenCommandTimeout)
		}
		return "", err
	}
	tok := strings.TrimSpace(out.String())
	if tok == "" {
		return "", errors.New("printed nothing")
	}
	return tok, nil
}
