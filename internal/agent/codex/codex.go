// Package codex makes a `codex app-server` process look like a claude
// stream-json process. The agent host writes Claude-shaped lines to stdin and
// reads Claude-shaped lines from stdout; Wrap translates both directions to
// the app-server's JSON-RPC (JSONL over stdio), so the host, the store and
// the web UI need no second protocol.
package codex

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

// clientVersion goes into the initialize clientInfo.
const clientVersion = "1"

// Options configures Wrap.
type Options struct {
	Cwd           string
	Model, Effort string // empty = codex default
	// Mode is "workspace-write" (default when empty), "read-only",
	// "auto-review" or "full-access".
	Mode string
	// ReadOnlyChat is the Ask chat: read-only sandbox, and nothing is ever
	// asked (approval policy "never").
	ReadOnlyChat bool
	// ThreadID with Resume resumes that thread; otherwise a thread starts.
	ThreadID string
	Resume   bool
	// DeveloperInstructions is the appended system prompt; empty means none.
	DeveloperInstructions string
	Logf                  func(string, ...any)
}

// Args is the argv to append to the codex command. stdio is the default
// transport of app-server.
//
// The workspace-write sandbox blocks the network by default, which breaks
// ordinary work: pnpm cannot fetch the registry signature of the pinned pnpm
// release and refuses to run. Claude sessions reach the network, so Codex
// sessions do too. Writes stay confined to the worktree, and the read-only
// sandbox (an Ask chat, the read-only mode) ignores this setting.
func Args() []string {
	return []string{"-c", "sandbox_workspace_write.network_access=true", "app-server"}
}

// lineQueue is an unbounded FIFO of lines, so a producer never waits for the
// consumer. Read exposes it as a byte stream of newline-terminated lines.
type lineQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	lines  [][]byte
	cur    []byte
	closed bool
}

func newLineQueue() *lineQueue {
	q := &lineQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *lineQueue) push(ls ...[]byte) {
	if len(ls) == 0 {
		return
	}
	q.mu.Lock()
	for _, l := range ls {
		q.lines = append(q.lines, append(append([]byte(nil), l...), '\n'))
	}
	q.mu.Unlock()
	q.cond.Broadcast()
}

func (q *lineQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.cond.Broadcast()
}

// pop returns the next line, or false once the queue is closed and drained.
func (q *lineQueue) pop() ([]byte, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.lines) == 0 && !q.closed {
		q.cond.Wait()
	}
	if len(q.lines) == 0 {
		return nil, false
	}
	l := q.lines[0]
	q.lines = q.lines[1:]
	return l, true
}

// Read serves one reader at a time, which is how the host uses it.
func (q *lineQueue) Read(p []byte) (int, error) {
	if len(q.cur) == 0 {
		l, ok := q.pop()
		if !ok {
			return 0, io.EOF
		}
		q.cur = l
	}
	n := copy(p, q.cur)
	q.cur = q.cur[n:]
	return n, nil
}

// stdin is the writer the host gets. It splits what is written into lines and
// translates them without ever waiting for the app-server.
type stdin struct {
	w       *wrapper
	mu      sync.Mutex
	partial []byte
	closed  bool
}

// errServerGone is what a write returns once the app-server has exited, so
// the host reports the command as not delivered, as it does for claude.
var errServerGone = fmt.Errorf("codex app-server has exited: %w", io.ErrClosedPipe)

func (s *stdin) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	if s.w.serverGone.Load() {
		return 0, errServerGone
	}
	s.partial = append(s.partial, p...)
	for {
		i := bytes.IndexByte(s.partial, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimSpace(s.partial[:i])
		s.partial = s.partial[i+1:]
		if len(line) > 0 {
			s.w.handle(line, false)
		}
	}
	return len(p), nil
}

// Close ends the app-server's stdin once queued lines are written; it exits
// on EOF.
func (s *stdin) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	s.w.toServer.close()
	return nil
}

type wrapper struct {
	t        *translator
	pm       sync.Mutex // keeps the order of enqueued lines the order they were translated in
	toServer *lineQueue
	toHost   *lineQueue
	// serverGone is set once the app-server's output ended or a write to it
	// failed. Without it a write after the exit would still report success,
	// because it only lands in toServer.
	serverGone atomic.Bool
}

func (w *wrapper) handle(line []byte, fromServer bool) {
	w.pm.Lock()
	defer w.pm.Unlock()
	var out, send [][]byte
	if fromServer {
		out, send = w.t.fromServer(line)
	} else {
		out, send = w.t.fromClient(line)
	}
	w.toHost.push(out...)
	w.toServer.push(send...)
}

// Wrap connects to the app-server's stdin and stdout. Writes to the returned
// writer are Claude-shaped stdin lines and the returned reader yields
// Claude-shaped stdout lines. The handshake starts at once. Closing in closes
// srvIn, and the reader returns io.EOF when the server's output ends.
func Wrap(srvIn io.WriteCloser, srvOut io.Reader, opt Options) (in io.WriteCloser, out io.Reader) {
	w := &wrapper{t: newTranslator(opt), toServer: newLineQueue(), toHost: newLineQueue()}
	logf := w.t.logf

	// The writer goroutine owns srvIn so no caller waits on the pipe.
	go func() {
		defer func() { _ = srvIn.Close() }()
		for {
			l, ok := w.toServer.pop()
			if !ok {
				return
			}
			if _, err := srvIn.Write(l); err != nil {
				logf("codex: write to app-server: %v", err)
				w.serverGone.Store(true)
				// Keep draining so producers are never blocked on a dead process.
				for {
					if _, ok := w.toServer.pop(); !ok {
						return
					}
				}
			}
		}
	}()

	go func() {
		defer w.toHost.close()
		defer w.serverGone.Store(true)
		r := bufio.NewReaderSize(srvOut, 64<<10)
		for {
			line, err := r.ReadBytes('\n')
			if l := bytes.TrimSpace(line); len(l) > 0 {
				w.handle(l, true)
			}
			if err != nil {
				if !errors.Is(err, io.EOF) {
					logf("codex: read from app-server: %v", err)
				}
				return
			}
		}
	}()

	w.pm.Lock()
	o, s := w.t.start()
	w.toHost.push(o...)
	w.toServer.push(s...)
	w.pm.Unlock()

	return &stdin{w: w}, w.toHost
}
