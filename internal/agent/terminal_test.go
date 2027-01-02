package agent

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/terminal"
)

// terminalRig is a rig whose terminals are hosts without a shell. Each does
// what its token allows and ends when it is told to.
type terminalRig struct {
	*remoteRig
	m   *Manager
	mu  sync.Mutex
	got []SessionLaunch
	// deaf hosts never call the server.
	deaf bool
}

func newTerminalRig(t *testing.T) *terminalRig {
	r, m, _ := sessionRig(t)
	tr := &terminalRig{remoteRig: r, m: m}
	m.cfg.Terminals = terminal.NewHub(nil)
	m.cfg.SpawnTerminal = tr.spawn
	pids := newMachine()
	tr.exec.Terminals = pids.hosts(t)
	launch := tr.exec.Terminals.Spawn
	tr.exec.Terminals.Spawn = func(in SessionLaunch) (HostProcess, error) {
		if _, err := tr.spawn(in); err != nil {
			return HostProcess{}, err
		}
		return launch(in)
	}
	repo := canonical(newRepo(t))
	_, err := r.st.CreateProject(t.Context(), "test", model.CreateProjectInput{Prefix: "LOC", Name: "Local", RepoPath: &repo})
	r.must(err)
	return tr
}

func (r *terminalRig) spawn(in SessionLaunch) (HostProcess, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, in)
	done := make(chan struct{})
	if r.deaf {
		return HostProcess{PID: 1}, nil
	}
	ctx := context.WithoutCancel(r.Context())
	id, err := r.st.TerminalByToken(ctx, in.Token)
	if err != nil || id != in.SessionID {
		return HostProcess{}, errors.Join(err, errors.New("bad token"))
	}
	if err := r.st.StartedTerminal(ctx, id); err != nil {
		return HostProcess{}, err
	}
	go func() {
		defer close(done)
		poll := model.TerminalPoll{}
		for range 200 {
			wait, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
			rep := r.m.cfg.Terminals.Poll(wait, id, poll)
			cancel()
			poll.Epoch = rep.Epoch
			for _, ev := range rep.Events {
				if poll.After = ev.Seq; ev.Close {
					r.m.TerminalExited(ctx, id, model.TerminalExit{Code: -1})
					return
				}
			}
		}
	}()
	return HostProcess{PID: 1, Done: done}, nil
}

func (r *terminalRig) open(in model.TerminalOpen) *model.Terminal {
	r.Helper()
	got, err := r.m.OpenTerminal(r.Context(), "test", in)
	r.must(err)
	return got
}

func (r *terminalRig) state(id string) *model.Terminal {
	r.Helper()
	got, err := r.st.Terminal(r.Context(), id)
	r.must(err)
	return got
}

func TestTerminalOnTheServersMachine(t *testing.T) {
	t.Parallel()
	r := newTerminalRig(t)
	a := r.open(model.TerminalOpen{Project: "LOC", Cols: 90, Rows: 30})
	if a.State != model.TerminalRunning || a.RunnerID != model.LocalRunnerID || a.Dir != r.got[0].Dir {
		t.Fatalf("terminal = %+v", a)
	}
	list, err := r.m.OpenTerminals(t.Context())
	r.must(err)
	if len(list) != 1 || list[0].Silent {
		t.Fatalf("open = %+v", list)
	}
	r.must(r.m.CloseTerminal(t.Context(), a.ID, "Ended"))
	if got := r.state(a.ID); got.State != model.TerminalEnded || got.EndReason != "Ended" || got.ExitCode != nil {
		t.Fatalf("terminal = %+v", got)
	}
	r.must(r.m.CloseTerminal(t.Context(), a.ID, "again"))

	for name, in := range map[string]model.TerminalOpen{"nothing": {}, "both": {Project: "LOC", SessionID: "x"}} {
		if _, err := r.m.OpenTerminal(t.Context(), "test", in); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	r.m.cfg.SpawnTerminal = func(SessionLaunch) (HostProcess, error) { return HostProcess{}, errors.New("no more processes") }
	if _, err := r.m.OpenTerminal(t.Context(), "test", model.TerminalOpen{Project: "LOC"}); err == nil || !strings.Contains(err.Error(), "no more processes") {
		t.Errorf("error = %v", err)
	}
	r.m.cfg.SpawnTerminal = nil
	if _, err := r.m.OpenTerminal(t.Context(), "test", model.TerminalOpen{Project: "LOC"}); !errors.Is(err, store.ErrUnavailable) {
		t.Errorf("error = %v", err)
	}
	if list, err = r.m.OpenTerminals(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("open = %+v, %v", list, err)
	}
}

func TestTerminalProcessThatDies(t *testing.T) {
	t.Parallel()
	r := newTerminalRig(t)
	done := make(chan struct{})
	r.m.cfg.SpawnTerminal = func(SessionLaunch) (HostProcess, error) { return HostProcess{PID: 1, Done: done}, nil }
	a := r.open(model.TerminalOpen{Project: "LOC"})
	close(done)
	eventually(t, "ended", func() bool { return r.state(a.ID).State == model.TerminalEnded })
	if got := r.state(a.ID); !strings.Contains(got.EndReason, "unexpectedly") {
		t.Fatalf("reason = %q", got.EndReason)
	}
}

func TestTerminalOnARunner(t *testing.T) {
	t.Parallel()
	r := newTerminalRig(t)
	in := model.TerminalOpen{Project: "RUN"}
	if _, err := r.m.OpenTerminal(t.Context(), "test", in); !errors.Is(err, store.ErrUnavailable) || !strings.Contains(err.Error(), "studio") {
		t.Fatalf("a runner that is offline: %v", err)
	}
	r.during = once(model.RunnerJobTerminalOpen, diesAfter)
	r.start()
	a := r.open(in)
	if a.State != model.TerminalRunning || a.Runner != "studio" || a.Dir != r.repo {
		t.Fatalf("terminal = %+v", a)
	}
	r.must(r.m.CloseTerminal(t.Context(), a.ID, "Ended"))

	r.must2(r.st.SetProjectRunners(t.Context(), "test", "RUN", []model.ProjectRunnerInput{{Runner: "studio", RepoPath: "/none"}}))
	if _, err := r.m.OpenTerminal(t.Context(), "test", in); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a directory that is not there: %v", err)
	}
	r.beatAs(4)
	if _, err := r.m.OpenTerminal(t.Context(), "test", in); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("an older runner: %v", err)
	}
	if list, err := r.m.OpenTerminals(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("open = %+v, %v", list, err)
	}
}

func (r *terminalRig) must2(_ any, err error) {
	r.Helper()
	r.must(err)
}

// TestTerminalEndsBeforeItsWorktree: a shell in the worktree of a session is
// gone once the worktree is.
func TestTerminalEndsBeforeItsWorktree(t *testing.T) {
	t.Parallel()
	r := newTerminalRig(t)
	wt, err := r.exec.Worktrees.Create(t.Context(), r.repo, "RUN-1")
	r.must(err)
	sid := newSession(t, r.st, "RUN-1")
	if _, err := r.m.OpenTerminal(t.Context(), "test", model.TerminalOpen{SessionID: sid}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("without a worktree: %v", err)
	}
	other, err := r.exec.Worktrees.Create(t.Context(), r.repo, "RUN-2")
	r.must(err)
	_, err = r.st.CreateTerminal(t.Context(), "test", model.TerminalCreate{ProjectID: r.q.projectID, SessionID: sid, RunnerID: model.LocalRunnerID, Dir: other.Path})
	r.must(err)
	a, err := r.st.CreateTerminal(t.Context(), "test", model.TerminalCreate{ProjectID: r.q.projectID, SessionID: sid, RunnerID: model.LocalRunnerID, Dir: wt.Path + "/"})
	r.must(err)
	pl := r.m.here(r.repo)
	r.must(pl.worktrees.RemoveForce(t.Context(), r.repo, wt.Path, wt.Branch))
	if got := r.state(a.ID); got.State != model.TerminalEnded || !strings.Contains(got.EndReason, "worktree") {
		t.Fatalf("terminal = %+v", got)
	}
	if exists(wt.Path) {
		t.Fatal("the worktree is still there")
	}
	list, err := r.m.OpenTerminals(t.Context())
	r.must(err)
	if len(list) != 1 || filepath.Clean(list[0].Dir) != other.Path {
		t.Fatalf("open = %+v", list)
	}
}

func TestSweepTerminals(t *testing.T) {
	t.Parallel()
	r := newTerminalRig(t)
	var mu sync.Mutex
	now := time.Now()
	r.m.cfg.Terminals = terminal.NewHub(func() time.Time { mu.Lock(); defer mu.Unlock(); return now })
	pass := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
		r.must(r.m.SweepTerminals(t.Context()))
	}
	r.deaf = true
	p, err := r.st.GetProject(t.Context(), "RUN")
	r.must(err)
	quiet := r.open(model.TerminalOpen{Project: "LOC"})
	r.must(r.st.StartedTerminal(t.Context(), quiet.ID))
	away, err := r.st.CreateTerminal(t.Context(), "test", model.TerminalCreate{ProjectID: p.ID, RunnerID: r.runnerID, Dir: "/x"})
	r.must(err)
	r.must(r.st.StartedTerminal(t.Context(), away.ID))
	r.m.cfg.Terminals.Output(away.ID, model.TerminalOutput{})
	pass(time.Minute)
	if r.state(quiet.ID).State != model.TerminalRunning || !r.m.TerminalSilent(quiet.ID) {
		t.Fatal("it ended too early")
	}
	pass(90 * time.Second)
	if r.state(quiet.ID).State != model.TerminalEnded || r.state(away.ID).State != model.TerminalRunning {
		t.Fatal("only the one on the server's machine is over")
	}
	// Its host calls, but nobody looks at it.
	pass(23 * time.Hour)
	r.m.cfg.Terminals.Output(away.ID, model.TerminalOutput{})
	pass(2 * time.Hour)
	if got := r.state(away.ID); got.State != model.TerminalEnded || !strings.Contains(got.EndReason, "Nobody") {
		t.Fatalf("terminal = %+v", got)
	}
}
