package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store/storetest"
	"github.com/ksoichiro/milepost/internal/terminal"
)

// terminalEnv is a server with the project TRM, whose terminal hosts do not run
// but leave their token in tokens.
type terminalEnv struct {
	*testing.T
	url    string
	tokens chan string
}

func newTerminalEnv(t *testing.T, token string) *terminalEnv {
	t.Helper()
	st, err := storetest.Open(t.Context(), filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := &terminalEnv{T: t, tokens: make(chan string, 9)}
	m := agent.NewManager(st, agent.ManagerConfig{Terminals: terminal.NewHub(nil),
		SpawnTerminal: func(in agent.SessionLaunch) (agent.HostProcess, error) {
			e.tokens <- in.Token
			return agent.HostProcess{}, nil
		}})
	srv := httptest.NewServer(New(st, Options{Version: "test", Token: token, Agent: m}))
	t.Cleanup(srv.Close)
	e.url = srv.URL
	repo := t.TempDir()
	if _, err := st.CreateProject(t.Context(), "owner", model.CreateProjectInput{Prefix: "TRM", Name: "Terminals", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	return e
}

// call sends a request of the web UI.
func (e *terminalEnv) call(method, path, body string, out any, header ...string) int {
	e.Helper()
	req, err := http.NewRequestWithContext(e.Context(), method, e.url+"/api/v1"+path, strings.NewReader(body))
	if err != nil {
		e.Fatal(err)
	}
	for _, h := range append([]string{"Content-Type: application/json", "Authorization: Bearer secret", "X-Milepost-Actor: web"}, header...) {
		k, v, _ := strings.Cut(h, ": ")
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			e.Fatal(err)
		}
	}
	return res.StatusCode
}

// stream returns a function that gives the next event, skipping pings.
func (e *terminalEnv) stream(id string, offset int) func(out any) string {
	e.Helper()
	req, err := http.NewRequestWithContext(e.Context(), http.MethodGet, fmt.Sprintf("%s/api/v1/terminals/%s/stream?offset=%d", e.url, id, offset), nil)
	if err != nil {
		e.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.Fatal(err)
	}
	e.Cleanup(func() { _ = res.Body.Close() })
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
		e.Fatalf("stream: %d %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	lines := bufio.NewScanner(res.Body)
	return func(out any) string {
		e.Helper()
		kind := ""
		for lines.Scan() {
			if v, ok := strings.CutPrefix(lines.Text(), "event: "); ok {
				kind = v
			}
			if v, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				if err := json.Unmarshal([]byte(v), out); err != nil {
					e.Fatal(err)
				}
				return kind
			}
		}
		return "closed"
	}
}

type printed struct {
	Offset int64
	Old    bool
	Data   []byte
}

func TestTerminalOverHTTP(t *testing.T) {
	t.Parallel()
	e := newTerminalEnv(t, "secret")
	var term model.Terminal
	if code := e.call("POST", "/terminals", `{"project":"TRM","cols":90,"rows":20}`, &term); code != http.StatusCreated || term.State != model.TerminalStarting {
		t.Fatalf("open: %d %+v", code, term)
	}
	host := client.NewTerminal(e.url, <-e.tokens)
	hello, err := host.Poll(t.Context(), model.TerminalPoll{})
	if err != nil || len(hello.Events) != 1 || hello.Events[0].Cols != 90 {
		t.Fatalf("first poll: %+v, %v", hello, err)
	}

	next := e.stream(term.ID, 0)
	var state model.Terminal
	if kind := next(&state); kind != "terminal" || state.State != model.TerminalRunning || state.Silent {
		t.Fatalf("first event %s %+v", kind, state)
	}
	if _, err := host.Output(t.Context(), model.TerminalOutput{Epoch: hello.Epoch, Data: []byte("héllo")}); err != nil {
		t.Fatal(err)
	}
	var out printed
	if kind := next(&out); kind != "output" || out.Offset != 0 || string(out.Data) != "héllo" || out.Old {
		t.Fatalf("output %s %+v", kind, out)
	}
	again := e.stream(term.ID, 2)
	again(&state)
	if again(&out); out.Offset != 2 || len(out.Data) != 4 || !out.Old {
		t.Errorf("a browser that comes back gets %+v, want what is after offset 2, marked as old", out)
	}

	// "ls\r" in base64.
	if code := e.call("POST", "/terminals/"+term.ID+"/input", `{"data":"bHMN"}`, nil); code != http.StatusNoContent {
		t.Fatalf("input: %d", code)
	}
	typed, err := host.Poll(t.Context(), model.TerminalPoll{Epoch: hello.Epoch, After: hello.Events[0].Seq, Wait: 5})
	if err != nil || len(typed.Events) != 1 || string(typed.Events[0].Data) != "ls\r" {
		t.Fatalf("typed: %+v, %v", typed, err)
	}
	if code := e.call("POST", "/terminals/"+term.ID+"/input", `{}`, nil); code != http.StatusUnprocessableEntity {
		t.Errorf("empty input: %d", code)
	}
	var list terminalList
	if e.call("GET", "/terminals", "", &list); !list.Available || len(list.Terminals) != 1 {
		t.Errorf("list: %+v", list)
	}

	if err := host.Exit(t.Context(), model.TerminalExit{Code: 3}); err != nil {
		t.Fatal(err)
	}
	if kind := next(&state); kind != "terminal" || state.State != model.TerminalEnded || state.ExitCode == nil || *state.ExitCode != 3 {
		t.Errorf("end: %s %+v", kind, state)
	}
	if kind := next(&state); kind != "closed" {
		t.Errorf("after the end came %s", kind)
	}
	if kind := e.stream(term.ID, 0)(&state); kind != "terminal" || state.State != model.TerminalEnded {
		t.Errorf("stream of an ended one: %s %+v", kind, state)
	}
	if code := e.call("POST", "/terminals/"+term.ID+"/input", `{"data":"bHMN"}`, nil); code != http.StatusConflict {
		t.Errorf("input after the end: %d", code)
	}
	_, err = host.Poll(t.Context(), model.TerminalPoll{})
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusGone {
		t.Errorf("poll after the end: %v, want 410", err)
	}
}

func TestEndTerminalOverHTTP(t *testing.T) {
	t.Parallel()
	e := newTerminalEnv(t, "secret")
	var term model.Terminal
	e.call("POST", "/terminals", `{"project":"TRM"}`, &term)
	if code := e.call("DELETE", "/terminals/"+term.ID, "", nil); code != http.StatusNoContent {
		t.Fatalf("end: %d", code)
	}
	var list terminalList
	if e.call("GET", "/terminals", "", &list); len(list.Terminals) != 0 {
		t.Errorf("still open: %+v", list)
	}
}

func TestTerminalRefusals(t *testing.T) {
	t.Parallel()
	t.Run("without a server token", func(t *testing.T) {
		t.Parallel()
		e := newTerminalEnv(t, "")
		var list terminalList
		if code := e.call("GET", "/terminals", "", &list); code != http.StatusOK || list.Available || list.Reason != terminalTokenReason {
			t.Errorf("list: %d %+v", code, list)
		}
		for _, r := range [][3]string{{"POST", "/terminals", `{"project":"TRM"}`}, {"POST", "/terminals/x/input", `{"data":"bHMN"}`}, {"DELETE", "/terminals/x"}, {"GET", "/terminals/x/stream"}} {
			if code := e.call(r[0], r[1], r[2], nil); code != http.StatusForbidden {
				t.Errorf("%s %s: %d, want 403", r[0], r[1], code)
			}
		}
		if len(e.tokens) != 0 {
			t.Error("a terminal was started")
		}
	})
	t.Run("agents", func(t *testing.T) {
		t.Parallel()
		e := newTerminalEnv(t, "secret")
		for _, h := range []string{"X-Milepost-Actor: claude-code", "X-Milepost-Agent: s1"} {
			if code := e.call("POST", "/terminals", `{"project":"TRM"}`, nil, h); code != http.StatusForbidden {
				t.Errorf("%s: %d, want 403", h, code)
			}
		}
	})
	t.Run("bad requests", func(t *testing.T) {
		t.Parallel()
		e := newTerminalEnv(t, "secret")
		for path, want := range map[string]int{"/terminals/none/stream": 404, "/terminals/none/stream?offset=-1": 422} {
			if code := e.call("GET", path, "", nil); code != want {
				t.Errorf("%s: %d, want %d", path, code, want)
			}
		}
		if code := e.call("POST", "/terminals", `{}`, nil); code != http.StatusUnprocessableEntity {
			t.Errorf("no place: %d", code)
		}
	})
}

// The MCP tools call the API behind the authentication.
func TestTerminalHostEndpointsRefuseWithoutATerminal(t *testing.T) {
	t.Parallel()
	e := newTerminalEnv(t, "secret")
	for _, token := range []string{"secret", model.TerminalTokenPrefix + "made-up"} {
		if code := e.call("POST", "/terminal-host/poll", `{}`, nil, "Authorization: Bearer "+token); code != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", token, code)
		}
	}
}
