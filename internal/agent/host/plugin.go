package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
)

// WritePlugin writes the milepost Claude Code plugin from src to dir, replacing
// whatever was there, so a session always runs the plugin that matches this
// binary. scripts/milepost is replaced by a wrapper that carries the server URL,
// the token, the session ID and the absolute path of this binary: the plugin's MCP server and
// hook both run that script, and claude's own environment has no token on
// purpose (AgentEnv), so the wrapper is the only place that holds it. That is
// also why every path here is 0700.
//
// A session token on a runner is not in the wrapper but in the file
// WriteTokenFile makes, which the wrapper names.
func WritePlugin(src fs.FS, dir, binary, url, token, sessionID string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		if p == "scripts/milepost" {
			return nil
		}
		data, err := fs.ReadFile(src, p)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o600)
		if fi, err := d.Info(); err == nil && fi.Mode().Perm()&0o100 != 0 {
			mode = 0o700
		}
		return os.WriteFile(dst, data, mode)
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o700); err != nil {
		return err
	}
	env := "MILEPOST_URL=" + shellQuote(url)
	// Set here as well as inherited from the agent process: Codex may filter the
	// environment it gives an MCP server, and MILEPOST_AGENT_ID is what ties the
	// tasks, pull requests and branches this server writes to the session.
	if sessionID != "" {
		env += " MILEPOST_AGENT_ID=" + shellQuote(sessionID)
	}
	if model.IsSessionToken(token) {
		env += " MILEPOST_TOKEN_FILE=" + shellQuote(filepath.Join(dir, tokenFileName))
	} else if token != "" {
		env += " MILEPOST_TOKEN=" + shellQuote(token)
	}
	script := fmt.Sprintf("#!/bin/sh\n%s exec %s \"$@\"\n", env, shellQuote(binary))
	return os.WriteFile(filepath.Join(dir, "scripts", "milepost"), []byte(script), 0o700)
}

const (
	tokenFileName = "session-token"
	factsFileName = "project.json"
)

// ProjectFacts is what `milepost agent guard` needs when the server does not
// answer. Without it a lost connection would switch the guard off.
type ProjectFacts struct {
	Prefix           string   `json:"prefix"`
	InstructionPaths []string `json:"instruction_paths,omitempty"`
	Worktree         string   `json:"worktree"`
}

// WriteTokenFile keeps a session token and the project's facts in dir, readable
// by the owner only, and returns the path for MILEPOST_TOKEN_FILE. The commands
// an agent types find the token there, since its environment has none.
func WriteTokenFile(dir, token string, facts ProjectFacts) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	b, err := json.Marshal(facts)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, tokenFileName)
	for p, data := range map[string][]byte{path: []byte(token + "\n"), filepath.Join(dir, factsFileName): b} {
		// A file that exists would keep its mode.
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			return "", err
		}
	}
	return path, nil
}

// ReadProjectFacts reads the facts written beside a session's token file.
func ReadProjectFacts(tokenFile string) (ProjectFacts, error) {
	var f ProjectFacts
	b, err := os.ReadFile(filepath.Join(filepath.Dir(tokenFile), factsFileName))
	if err != nil {
		return f, err
	}
	return f, json.Unmarshal(b, &f)
}

// shellQuote quotes s for /bin/sh. A single quote cannot appear inside single
// quotes, so it closes the string, adds an escaped quote and reopens it.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
