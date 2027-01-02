// Package host runs the shell of one terminal and connects it to the server.
package host

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/terminal"
)

const (
	// giveUp is how long the server may be away. A deploy takes a minute, and
	// without a limit a shell whose server is gone for good would never end.
	giveUp = 30 * time.Minute
	// gather is how long output is collected, so that a program that prints
	// byte by byte does not cost a request for each.
	gather = 5 * time.Millisecond
	// hangUp is how long the shell may take to end after a hang-up.
	hangUp = 2 * time.Second
	// pollWait is in seconds.
	pollWait  = 25
	maxOutput = 64 << 10
)

// API is what the host calls, client.Terminal outside tests.
type API interface {
	Poll(ctx context.Context, in model.TerminalPoll) (*model.TerminalPollReply, error)
	Output(ctx context.Context, in model.TerminalOutput) (*model.TerminalOutputReply, error)
	Exit(ctx context.Context, in model.TerminalExit) error
}

// Config is what Run needs.
type Config struct {
	API API
	// Argv is the shell, which starts in Dir with Env.
	Argv       []string
	Dir        string
	Env        []string
	Cols, Rows int
	// GiveUp and Retry replace giveUp and the first pause after an error.
	GiveUp, Retry time.Duration
}

type run struct {
	cfg  Config
	tty  *os.File
	stop context.CancelFunc

	mu    sync.Mutex
	out   terminal.Buffer
	epoch string
	sent  int64
	// reached is when the server last answered.
	reached time.Time
	// changed has room for one note that there is something to send.
	changed chan struct{}
}

// Run starts the shell and returns once it is over. It ends the shell when ctx
// ends, when the server says that the terminal is over, and when the server was
// away for too long.
func Run(ctx context.Context, cfg Config) error {
	if cfg.GiveUp <= 0 {
		cfg.GiveUp = giveUp
	}
	if cfg.Retry <= 0 {
		cfg.Retry = 200 * time.Millisecond
	}
	cmd := exec.Command(cfg.Argv[0], cfg.Argv[1:]...) //nolint:gosec // the owner's shell
	cmd.Dir, cmd.Env = cfg.Dir, cfg.Env
	tty, err := pty.StartWithSize(cmd, size(cfg.Cols, cfg.Rows))
	if err != nil {
		_ = cfg.API.Exit(ctx, model.TerminalExit{Code: -1, Error: "Start the shell: " + err.Error()})
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	r := &run{cfg: cfg, tty: tty, stop: stop, reached: time.Now(), changed: make(chan struct{}, 1)}

	read := make(chan struct{})
	go func() { defer close(read); r.read() }()
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	var calls sync.WaitGroup
	calls.Go(func() { r.poll(ctx) })
	calls.Go(func() { r.send(ctx) })

	select {
	case <-exited:
	case <-ctx.Done():
		r.end(cmd, exited)
	}
	// What the shell left running can hold the terminal open.
	select {
	case <-read:
	case <-time.After(hangUp / 4):
	}
	_ = tty.Close()
	<-read

	exit := model.TerminalExit{Code: cmd.ProcessState.ExitCode()}
	if r.flushed(ctx) {
		_ = r.try(ctx, func(ctx context.Context) error { return cfg.API.Exit(ctx, exit) })
	} else {
		// Told once: the server may be the one that asked for it.
		last, cancel := context.WithTimeout(context.WithoutCancel(ctx), hangUp)
		_ = cfg.API.Exit(last, exit)
		cancel()
	}
	stop()
	calls.Wait()
	return nil
}

func size(cols, rows int) *pty.Winsize {
	if cols <= 0 || rows <= 0 {
		cols, rows = 80, 24
	}
	return &pty.Winsize{Cols: uint16(min(cols, 1000)), Rows: uint16(min(rows, 1000))} //nolint:gosec // bounded
}

// end hangs up like a terminal app that is closed: the shell passes the signal
// on to its jobs.
func (r *run) end(cmd *exec.Cmd, exited <-chan struct{}) {
	// The program in the foreground has a process group of its own.
	if group := foreground(r.tty); group > 0 && group != cmd.Process.Pid {
		_ = syscall.Kill(-group, syscall.SIGHUP)
		defer func() { _ = syscall.Kill(-group, syscall.SIGKILL) }()
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
	select {
	case <-exited:
	case <-time.After(hangUp):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-exited
	}
}

// read collects the output. It goes on without the server, so a program is
// never held up. What does not fit is lost from the front.
func (r *run) read() {
	buf := make([]byte, 32<<10)
	for {
		n, err := r.tty.Read(buf)
		if n > 0 {
			r.mu.Lock()
			r.out.Put(r.out.End(), buf[:n])
			r.mu.Unlock()
			r.note()
		}
		if err != nil {
			return
		}
	}
}

func (r *run) note() {
	select {
	case r.changed <- struct{}{}:
	default:
	}
}

// try repeats call until it works. It stops the shell when the server says that
// the terminal is over or was away for too long.
func (r *run) try(ctx context.Context, call func(context.Context) error) error {
	pause := r.cfg.Retry
	for {
		err := call(ctx)
		r.mu.Lock()
		if err == nil {
			r.reached = time.Now()
		}
		away := time.Since(r.reached)
		r.mu.Unlock()
		if err == nil || ctx.Err() != nil {
			return err
		}
		if over(err) || away > r.cfg.GiveUp {
			r.stop()
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
		pause = min(2*pause, 5*time.Second)
	}
}

func over(err error) bool {
	var api *client.APIError
	return errors.As(err, &api) && (api.Status == http.StatusGone || api.Status == http.StatusUnauthorized)
}

// heard takes over what a server process that is new to the host has.
func (r *run) heard(epoch string, next int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if epoch != r.epoch {
		r.epoch, r.sent = epoch, next
		r.note()
	}
}

func (r *run) poll(ctx context.Context) {
	in := model.TerminalPoll{Wait: pollWait}
	for ctx.Err() == nil {
		var reply *model.TerminalPollReply
		if r.try(ctx, func(ctx context.Context) (err error) {
			reply, err = r.cfg.API.Poll(ctx, in)
			return err
		}) != nil {
			return
		}
		r.heard(reply.Epoch, reply.Next)
		if reply.Epoch != in.Epoch {
			in.Epoch, in.After = reply.Epoch, 0
		}
		for _, ev := range reply.Events {
			in.After = ev.Seq
			if ev.Close {
				r.stop()
				return
			}
			if ev.Cols > 0 && ev.Rows > 0 {
				_ = pty.Setsize(r.tty, size(ev.Cols, ev.Rows))
			}
			if len(ev.Data) > 0 {
				// The shell can be gone, which is seen elsewhere.
				_, _ = r.tty.Write(ev.Data)
			}
		}
	}
}

// send hands over the output.
func (r *run) send(ctx context.Context) {
	for ctx.Err() == nil {
		r.mu.Lock()
		in := model.TerminalOutput{Epoch: r.epoch}
		in.Offset, in.Data = r.out.From(r.sent, maxOutput)
		r.mu.Unlock()
		if len(in.Data) == 0 || in.Epoch == "" {
			select {
			case <-ctx.Done():
				return
			case <-r.changed:
				time.Sleep(gather)
			}
			continue
		}
		var reply *model.TerminalOutputReply
		if r.try(ctx, func(ctx context.Context) (err error) {
			reply, err = r.cfg.API.Output(ctx, in)
			return err
		}) != nil {
			return
		}
		if reply.Epoch != in.Epoch {
			r.heard(reply.Epoch, reply.Next)
			continue
		}
		r.mu.Lock()
		if r.epoch == in.Epoch {
			r.sent = reply.Next
		}
		r.mu.Unlock()
	}
}

// flushed waits until the server has all output. False means that ctx ended.
func (r *run) flushed(ctx context.Context) bool {
	for ctx.Err() == nil {
		r.mu.Lock()
		all := r.sent >= r.out.End()
		r.mu.Unlock()
		if all {
			return true
		}
		select {
		case <-ctx.Done():
		case <-time.After(gather):
		}
	}
	return false
}
