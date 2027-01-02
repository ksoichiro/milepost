package host

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/terminal"
)

// server is a hub behind the host's API, which a test can take away.
type server struct {
	mu   sync.Mutex
	hub  *terminal.Hub
	err  error
	exit chan model.TerminalExit
}

func (s *server) at() (*terminal.Hub, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hub, s.err
}

func (s *server) set(hub *terminal.Hub, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hub, s.err = hub, err
}

func (s *server) Poll(ctx context.Context, in model.TerminalPoll) (*model.TerminalPollReply, error) {
	hub, err := s.at()
	if err != nil {
		return nil, err
	}
	// Short, so that a poll notices a server that was replaced.
	ctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	out := hub.Poll(ctx, "t", in)
	return &out, nil
}

func (s *server) Output(_ context.Context, in model.TerminalOutput) (*model.TerminalOutputReply, error) {
	hub, err := s.at()
	if err != nil {
		return nil, err
	}
	out := hub.Output("t", in)
	return &out, nil
}

func (s *server) Exit(_ context.Context, in model.TerminalExit) error {
	s.exit <- in
	return nil
}

type session struct {
	*testing.T
	srv  *server
	dir  string
	stop context.CancelFunc
}

func start(t *testing.T, change func(*Config)) *session {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &session{T: t, srv: &server{hub: terminal.NewHub(nil), exit: make(chan model.TerminalExit, 1)}, dir: dir}
	cfg := Config{
		API: s.srv, Argv: []string{"/bin/sh"}, Dir: dir, Env: append(Env(os.Environ()), "PS1=$ ", "HISTFILE="),
		Cols: 90, Rows: 30, Retry: 10 * time.Millisecond,
	}
	if change != nil {
		change(&cfg)
	}
	var ctx context.Context
	ctx, s.stop = context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg) }()
	t.Cleanup(func() {
		s.stop()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("the host ended with %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the host did not end")
		}
	})
	return s
}

func (s *session) send(ev model.TerminalEvent) {
	s.Helper()
	hub, _ := s.srv.at()
	if err := hub.Send("t", ev); err != nil {
		s.Fatal(err)
	}
}

func (s *session) typed(line string) {
	s.Helper()
	s.send(model.TerminalEvent{Data: []byte(line + "\n")})
}

// want waits for text in the output.
func (s *session) want(text string) {
	s.Helper()
	hub, _ := s.srv.at()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out strings.Builder
	for at := int64(0); ; {
		from, data, ended := hub.Next(ctx, "t", at)
		out.Write(data)
		at = from + int64(len(data))
		if strings.Contains(out.String(), text) {
			return
		}
		if ctx.Err() != nil || (ended && len(data) == 0) {
			s.Fatalf("no %q in %q", text, out.String())
		}
	}
}

func (s *session) ended() model.TerminalExit {
	s.Helper()
	select {
	case e := <-s.srv.exit:
		return e
	case <-time.After(15 * time.Second):
		s.Fatal("the shell did not end")
		return model.TerminalExit{}
	}
}

func TestShell(t *testing.T) {
	s := start(t, nil)
	s.typed(`echo "at=$PWD" "size=$(stty size)" "term=$TERM"`)
	s.want("at=" + s.dir + " size=30 90 term=xterm-256color")
	s.send(model.TerminalEvent{Cols: 100, Rows: 40})
	s.typed(`echo "size=$(stty size)"`)
	s.want("size=40 100")
	s.typed("echo la''st; exit 3")
	if e := s.ended(); e.Code != 3 || e.Error != "" {
		t.Fatalf("exit = %+v", e)
	}
	// All output is there before the end is told.
	hub, _ := s.srv.at()
	hub.End("t")
	s.want("last")
}

func TestOutputFromBeforeARestartOfTheServer(t *testing.T) {
	s := start(t, nil)
	s.typed("echo be''fore")
	s.want("before")
	s.srv.set(nil, errors.New("connection refused"))
	time.Sleep(50 * time.Millisecond)
	s.srv.set(terminal.NewHub(nil), nil)
	s.want("before")
	s.typed("echo af''ter")
	s.want("after")
}

// gone waits until the process whose ID the shell wrote to name is over.
func (s *session) gone(name string) {
	s.Helper()
	b, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		s.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		s.Fatal(err)
	}
	for range 200 {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.Fatalf("process %d still runs", pid)
}

func TestTheProgramInTheForegroundEndsToo(t *testing.T) {
	gone := &client.APIError{Status: http.StatusGone}
	for name, end := range map[string]func(s *session){
		"closed":       func(s *session) { s.send(model.TerminalEvent{Close: true}) },
		"ended":        func(s *session) { s.srv.set(nil, gone) },
		"host stopped": func(s *session) { s.stop() },
	} {
		t.Run(name, func(t *testing.T) {
			s := start(t, nil)
			s.typed(`sh -c 'echo $$ > pid; echo run""ning; exec sleep 300'`)
			s.want("running")
			end(s)
			s.ended()
			s.gone("pid")
		})
	}
}

func TestServerAwayForTooLong(t *testing.T) {
	s := start(t, func(c *Config) { c.GiveUp = 100 * time.Millisecond })
	s.typed("echo re''ady")
	s.want("ready")
	s.srv.set(nil, errors.New("connection refused"))
	s.ended()
}

func TestShellThatDoesNotStart(t *testing.T) {
	srv := &server{hub: terminal.NewHub(nil), exit: make(chan model.TerminalExit, 1)}
	if err := Run(context.Background(), Config{API: srv, Argv: []string{"/does/not/exist"}, Dir: t.TempDir()}); err == nil {
		t.Fatal("no error")
	}
	if e := <-srv.exit; !strings.Contains(e.Error, "Start the shell") {
		t.Fatalf("exit = %+v", e)
	}
}

func TestEnv(t *testing.T) {
	got := Env([]string{"PATH=/bin", "MILEPOST_TOKEN=secret", "MILEPOST_TERMINAL_DIR=secret", "CLAUDECODE=1", "CLAUDE_CODE_X=1", "ANTHROPIC_API_KEY=k", "TERM=dumb", "TERM_PROGRAM=tmux"})
	if !slices.Contains(got, "PATH=/bin") || !slices.Contains(got, "TERM=xterm-256color") ||
		!slices.Contains(got, "TERM_PROGRAM=milepost") || slices.Contains(got, "TERM_PROGRAM=tmux") {
		t.Errorf("env = %q", got)
	}
	for _, kv := range got {
		if strings.Contains(kv, "secret") || strings.HasPrefix(kv, "CLAUDE") || strings.HasPrefix(kv, "ANTHROPIC") || kv == "TERM=dumb" {
			t.Errorf("%s is left", kv)
		}
	}
	hasCtype := func(env []string) bool {
		return slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "LC_CTYPE=") })
	}
	if !hasCtype(got) {
		t.Error("no locale")
	}
	if hasCtype(Env([]string{"LANG=ja_JP.UTF-8"})) {
		t.Error("the locale was replaced")
	}
}

func TestShellPath(t *testing.T) {
	if got := Shell(func(string) string { return "/bin/sh" }); got[0] != "/bin/sh" || got[1] != "-l" {
		t.Errorf("shell = %q", got)
	}
	if got := Shell(func(string) string { return "/does/not/exist" }); got[0] == "/does/not/exist" {
		t.Errorf("shell = %q", got)
	}
}
