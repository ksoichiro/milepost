package host

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

const testSessionToken = model.SessionTokenPrefix + "abc"

// The server refuses a host on a runner whose session is over. The host has to
// end, or it would go on forever with nobody able to reach it.
func TestRemoteHostEndsWhenItsTokenIsRefused(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusGone, http.StatusUnauthorized} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			f, c := newFakeServer(t, newInfo("hello"))
			r := startHost(t, c, func(cfg *Config) { cfg.Token = testSessionToken })
			f.waitEvent(isState("idle"))
			f.setRefuse(status)
			if err := r.wait(t, 15*time.Second); err != nil {
				t.Fatalf("Run = %v, want nil", err)
			}
		})
	}
}

// A 401 that passes must not end a host on a runner, and a host on the server's
// own machine never ends for one.
func TestHostOutlivesAPassingUnauthorized(t *testing.T) {
	t.Parallel()
	h := &host{remote: true}
	refused := &client.APIError{Status: http.StatusUnauthorized}
	for range 3 {
		for range maxUnauthorized - 1 {
			if h.tokenEnded(refused) {
				t.Fatal("ended before the limit")
			}
		}
		h.tokenEnded(nil)
	}
	if h.gone.Load() {
		t.Fatal("gone after passing 401 answers")
	}
	local := &host{}
	for range 3 * maxUnauthorized {
		if local.tokenEnded(refused) || local.tokenEnded(&client.APIError{Status: http.StatusGone}) {
			t.Fatal("a local host ended")
		}
	}
}

func TestRemoteHostGivesTheAgentATokenFile(t *testing.T) {
	t.Parallel()
	info := newInfo("hello")
	info.Worktree = t.TempDir()
	info.InjectPlugin = true
	info.ProjectPrefix, info.InstructionPaths = "MOD", []string{"RULES.md"}
	_, c := newFakeServer(t, info)
	spool, envFile := t.TempDir(), filepath.Join(t.TempDir(), "env")
	r := startHost(t, c, func(cfg *Config) {
		cfg.Token, cfg.URL, cfg.SpoolDir, cfg.Binary = testSessionToken, "https://example.test", spool, "/b/milepost"
		cfg.ClaudeArgv = []string{"/bin/sh", "-c", "env > '" + envFile + "'"}
	})
	_ = r.wait(t, 15*time.Second)
	b, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(spool, "plugin", "S1", "session-token")
	env := strings.Split(string(b), "\n")
	for _, want := range []string{"MILEPOST_TOKEN_FILE=" + tokenFile, "MILEPOST_URL=https://example.test"} {
		if !slices.Contains(env, want) {
			t.Errorf("the agent's environment lacks %s", want)
		}
	}
	if strings.Contains(string(b), testSessionToken) {
		t.Error("the token is in the agent's environment")
	}
	tok, err := os.ReadFile(tokenFile)
	if err != nil || strings.TrimSpace(string(tok)) != testSessionToken {
		t.Errorf("token file = %q, %v", tok, err)
	}
	if fi, err := os.Stat(tokenFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("token file mode = %v, %v", fi, err)
	}
	wrapper, err := os.ReadFile(filepath.Join(spool, "plugin", "S1", "scripts", "milepost"))
	if err != nil || strings.Contains(string(wrapper), testSessionToken) || !strings.Contains(string(wrapper), "MILEPOST_TOKEN_FILE='"+tokenFile+"'") {
		t.Errorf("wrapper = %s, %v", wrapper, err)
	}
	facts, err := ReadProjectFacts(tokenFile)
	if err != nil || facts.Prefix != "MOD" || facts.Worktree != info.Worktree || !slices.Equal(facts.InstructionPaths, info.InstructionPaths) {
		t.Errorf("facts = %+v, %v", facts, err)
	}
}
