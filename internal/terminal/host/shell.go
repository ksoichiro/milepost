package host

import (
	"os"
	"runtime"
	"strings"
)

// Shell returns the argv of the login shell. A service may run without SHELL.
func Shell(getenv func(string) string) []string {
	for _, path := range []string{getenv("SHELL"), "/bin/zsh", "/bin/bash"} {
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); err == nil {
			return []string{path, "-l"}
		}
	}
	return []string{"/bin/sh", "-l"}
}

// Env returns base as the shell of a terminal gets it. What belongs to milepost
// or to an agent that started the server is left out, above all the token. The
// login shell sets the rest up itself, as in a terminal app.
func Env(base []string) []string {
	out := make([]string, 0, len(base)+3)
	hasLocale := false
	for _, kv := range base {
		k, v, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(k, "MILEPOST_"), strings.HasPrefix(k, "CLAUDE_CODE_"), k == "CLAUDECODE",
			k == "ANTHROPIC_API_KEY", k == "ANTHROPIC_AUTH_TOKEN", k == "ANTHROPIC_BASE_URL",
			k == "TERM", k == "COLORTERM", k == "TERM_PROGRAM", k == "TMUX", k == "NO_COLOR":
			continue
		case k == "LANG", k == "LC_ALL", k == "LC_CTYPE":
			hasLocale = hasLocale || v != ""
		}
		out = append(out, kv)
	}
	// A startup file that goes into tmux, say, can tell this terminal from others
	// by TERM_PROGRAM and leave it in its directory.
	out = append(out, "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=milepost")
	if !hasLocale {
		// launchd and systemd set none, and then text that is not ASCII breaks.
		ctype := "C.UTF-8"
		if runtime.GOOS == "darwin" {
			ctype = "UTF-8"
		}
		out = append(out, "LC_CTYPE="+ctype)
	}
	return out
}
