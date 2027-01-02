package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func (e *runnerEnv) terminal(sessionID, runnerID string) *model.Terminal {
	e.Helper()
	var project string
	e.must(e.s.db.QueryRow(`SELECT id FROM projects WHERE prefix = 'RUN'`).Scan(&project))
	term, err := e.s.CreateTerminal(e.ctx, "test", model.TerminalCreate{ProjectID: project, SessionID: sessionID, RunnerID: runnerID, Dir: "/work"})
	e.must(err)
	return term
}

func (e *runnerEnv) wantTerminalToken(token, want string, wantErr error) {
	e.Helper()
	got, err := e.s.TerminalByToken(e.ctx, token)
	if !errors.Is(err, wantErr) || got != want {
		e.Fatalf("token = %q, %v, want %q, %v", got, err, want, wantErr)
	}
}

func TestTerminalLife(t *testing.T) {
	e := newRunnerEnv(t)
	term := e.terminal(e.session(), model.LocalRunnerID)
	if term.State != model.TerminalStarting || term.Project != "RUN" || term.TaskID != "RUN-1" || term.Runner != "local" {
		t.Fatalf("new terminal = %+v", term)
	}
	token, err := e.s.IssueTerminalToken(e.ctx, term.ID)
	e.must(err)
	e.wantTerminalToken(token, term.ID, nil)
	e.wantTerminalToken("mptt_other", "", ErrNotFound)
	var n int
	e.must(e.s.db.QueryRow(`SELECT COUNT(*) FROM terminals WHERE token_hash LIKE 'mptt%'`).Scan(&n))
	if n != 0 {
		t.Fatal("the token itself is in the database")
	}

	e.must(e.s.StartedTerminal(e.ctx, term.ID))
	_, err = e.s.IssueTerminalToken(e.ctx, term.ID)
	e.wantErr(err, ErrConflict, "running")

	code := 3
	ended, err := e.s.EndTerminal(e.ctx, term.ID, "exited", &code)
	e.must(err)
	if ended.State != model.TerminalEnded || ended.ExitCode == nil || *ended.ExitCode != 3 || ended.EndedAt == nil {
		t.Fatalf("ended terminal = %+v", ended)
	}
	if again, err := e.s.EndTerminal(e.ctx, term.ID, "closed", nil); err != nil || again.EndReason != "exited" {
		t.Fatalf("second end = %+v, %v", again, err)
	}
	e.wantTerminalToken(token, term.ID, ErrTerminalEnded)
	// A late first poll does not open it again.
	e.must(e.s.StartedTerminal(e.ctx, term.ID))
	e.wantTerminalToken(token, term.ID, ErrTerminalEnded)

	e.must(e.s.PruneTerminals(e.ctx, e.t))
	if _, err := e.s.Terminal(e.ctx, term.ID); err != nil {
		t.Fatal("pruned too early:", err)
	}
	e.must(e.s.PruneTerminals(e.ctx, e.t.Add(time.Second)))
	_, err = e.s.Terminal(e.ctx, term.ID)
	e.wantErr(err, ErrNotFound, "terminal")
}

func TestTerminalCap(t *testing.T) {
	e := newRunnerEnv(t)
	var last *model.Terminal
	for range model.MaxOpenTerminals {
		last = e.terminal("", model.LocalRunnerID)
	}
	_, err := e.s.CreateTerminal(e.ctx, "test", model.TerminalCreate{ProjectID: last.ProjectID, RunnerID: model.LocalRunnerID, Dir: "/work"})
	e.wantErr(err, ErrConflict, "10 terminals are open")
	_, err = e.s.EndTerminal(e.ctx, last.ID, "closed", nil)
	e.must(err)
	e.terminal("", model.LocalRunnerID)
	open, err := e.s.OpenTerminals(e.ctx)
	e.must(err)
	if len(open) != model.MaxOpenTerminals {
		t.Fatalf("open = %d", len(open))
	}
}

func TestRevokingARunnerEndsItsTerminals(t *testing.T) {
	e := newRunnerEnv(t)
	gone, kept := e.terminal("", e.add("studio")), e.terminal("", e.add("air"))
	_, err := e.s.RevokeRunner(e.ctx, "studio")
	e.must(err)
	open, err := e.s.OpenTerminals(e.ctx)
	e.must(err)
	if len(open) != 1 || open[0].ID != kept.ID {
		t.Fatalf("open = %+v", open)
	}
	got, err := e.s.Terminal(e.ctx, gone.ID)
	e.must(err)
	if got.EndReason != runnerRevokedReason {
		t.Fatalf("reason = %q", got.EndReason)
	}
}

func TestClaimOfATerminalCarriesItsToken(t *testing.T) {
	e := newRunnerEnv(t)
	r := e.add("studio")
	e.beatWith(r, model.RunnerHeartbeat{})
	term := e.terminal("", r)
	enqueue := func() string {
		j, _, err := e.s.EnqueueRunnerJob(e.ctx, model.RunnerJobSpec{Key: term.ID + e.t.String(), Kind: model.RunnerJobTerminalOpen, ProjectID: term.ProjectID, PinnedRunnerID: r, Payload: map[string]string{"terminal_id": term.ID, "dir": "/work"}})
		e.must(err)
		return j.ID
	}
	id := enqueue()
	job := e.mustClaim(r)
	var in struct{ Token string }
	e.must(json.Unmarshal(job.Payload, &in))
	e.wantTerminalToken(in.Token, term.ID, nil)
	var stored string
	e.must(e.s.db.QueryRow(`SELECT payload FROM runner_jobs WHERE id = ?`, id).Scan(&stored))
	if stored == string(job.Payload) {
		t.Fatal("the token is in the stored job")
	}

	_, err := e.s.EndTerminal(e.ctx, term.ID, "closed", nil)
	e.must(err)
	e.t = e.t.Add(time.Second)
	enqueue()
	if j := e.claim(r); j != nil {
		t.Fatalf("claimed the start of a terminal that is over: %+v", j)
	}
}
