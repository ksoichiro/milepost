package host

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/stream"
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

// repeat hands out a message under an ID it had before, as the server does
// when it never heard that the message was taken.
func (f *fakeServer) repeat(id, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = append(f.pending, model.AgentCommand{ID: id, Kind: "message", Line: stream.UserMessage(text)})
	f.kick()
}

// TestRemoteHostTakesAMessageOnce repeats a message to the host that took it
// and to the one after it.
func TestRemoteHostTakesAMessageOnce(t *testing.T) {
	t.Parallel()
	f, c := newFakeServer(t, newInfo("hello"))
	spool := t.TempDir()
	mod := func(cfg *Config) { cfg.Token, cfg.SpoolDir = testSessionToken, spool }
	written := func() (n int) {
		for _, e := range f.sorted() {
			if e.Source == "owner" && strings.Contains(string(e.Payload), "stored text") {
				n++
			}
		}
		return n
	}
	acks := func(n int) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			got := 0
			for _, id := range f.ackedIDs() {
				if id == "M1" {
					got++
				}
			}
			if got == n {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%d acks of the message, want %d", got, n)
			}
		}
	}
	r := startHost(t, c, mod)
	f.waitEvent(isState("idle"))
	f.repeat("M1", "stored text")
	acks(1)
	f.repeat("M1", "stored text")
	acks(2)
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	r = startHost(t, c, mod)
	f.repeat("M1", "stored text")
	acks(3)
	f.push("stop", nil)
	if err := r.wait(t, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	if n := written(); n != 1 {
		t.Fatalf("claude got the message %d times", n)
	}
}

func TestRemoteHostGivesAChatWithoutARepositoryAnEmptyDirectory(t *testing.T) {
	t.Parallel()
	for _, help := range []bool{true, false} {
		info := newInfo("hello")
		info.Worktree = ""
		if !help {
			info.ProjectPrefix = "INB"
		}
		_, c := newFakeServer(t, info)
		spool, out, session := t.TempDir(), filepath.Join(t.TempDir(), "pwd"), ""
		r := startHost(t, c, func(cfg *Config) {
			cfg.Token, cfg.URL, cfg.SpoolDir, cfg.Binary = testSessionToken, "https://example.test", spool, "/b/milepost"
			cfg.ClaudeArgv = []string{"/bin/sh", "-c", "pwd -P > '" + out + "'"}
			session = cfg.SessionID
		})
		_ = r.wait(t, 15*time.Second)
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(spool, "ask-chat", session)
		if help {
			dir = filepath.Join(spool, "help-chat")
		}
		want, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(b)); got != want {
			t.Errorf("help %v: the agent runs in %s, want %s", help, got, want)
		}
	}
}
