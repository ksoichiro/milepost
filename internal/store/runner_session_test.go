package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func (e *runnerEnv) session() string {
	e.Helper()
	task, err := e.s.CreateTask(e.ctx, "test", "RUN", model.CreateTaskInput{Title: "work"})
	e.must(err)
	id, err := model.ParseDisplayID(task.DisplayID)
	e.must(err)
	a, err := e.s.CreateAgentSession(e.ctx, "test", id, model.NewAgentSession{ConversationID: "c-" + task.DisplayID, PermissionMode: "auto"})
	e.must(err)
	return a.ID
}

func (e *runnerEnv) wantToken(token string, want RunnerSession, wantErr error) {
	e.Helper()
	got, err := e.s.RunnerSessionByToken(e.ctx, token)
	if !errors.Is(err, wantErr) || got != want {
		e.Fatalf("token = %+v, %v, want %+v, %v", got, err, want, wantErr)
	}
}

func TestSessionTokenLife(t *testing.T) {
	e := newRunnerEnv(t)
	r := e.add("studio")
	sid := e.session()
	want := RunnerSession{SessionID: sid, RunnerID: r}
	issue := func() string {
		tok, err := e.s.IssueSessionToken(e.ctx, sid, r)
		e.must(err)
		return tok
	}

	first := issue()
	e.wantToken(first, want, nil)
	e.wantToken("mpst_other", RunnerSession{}, ErrNotFound)
	var n int
	e.must(e.s.db.QueryRow(`SELECT COUNT(*) FROM runner_session_tokens WHERE token_hash LIKE 'mpst%'`).Scan(&n))
	if n != 0 {
		t.Fatal("the token itself is in the database")
	}

	second := issue()
	e.wantToken(first, want, ErrSessionTokenEnded)
	e.wantToken(second, want, nil)

	e.must(e.s.EndSessionTokens(e.ctx, sid))
	e.wantToken(second, want, ErrSessionTokenEnded)

	third := issue()
	finished := model.AgentFinished
	e.must(e.s.UpdateAgentSession(e.ctx, sid, model.AgentSessionUpdate{State: &finished}))
	e.wantToken(third, want, ErrSessionTokenEnded)
}

func TestRevokingARunnerEndsItsSessionTokens(t *testing.T) {
	e := newRunnerEnv(t)
	r, other := e.add("studio"), e.add("air")
	a, b := e.session(), e.session()
	ta, err := e.s.IssueSessionToken(e.ctx, a, r)
	e.must(err)
	tb, err := e.s.IssueSessionToken(e.ctx, b, other)
	e.must(err)
	_, err = e.s.RevokeRunner(e.ctx, "studio")
	e.must(err)
	e.wantToken(ta, RunnerSession{a, r}, ErrSessionTokenEnded)
	e.wantToken(tb, RunnerSession{b, other}, nil)
	if _, err := e.s.IssueSessionToken(e.ctx, a, r); !errors.Is(err, ErrRunnerRevoked) {
		t.Fatalf("a revoked runner got a token: %v", err)
	}
}

func TestCheckRunnerWrite(t *testing.T) {
	e := newRunnerEnv(t)
	r := e.add("studio")
	_, err := e.s.CreateProject(e.ctx, "test", model.CreateProjectInput{Prefix: "OTH", Name: "Other"})
	e.must(err)
	_, err = e.s.SetProjectRunners(e.ctx, "test", "RUN", []model.ProjectRunnerInput{{Runner: "studio", RepoPath: "/work/run"}})
	e.must(err)
	ids := map[string]map[WriteTarget]string{}
	for _, p := range []string{"RUN", "OTH"} {
		task, err := e.s.CreateTask(e.ctx, "test", p, model.CreateTaskInput{Title: "work"})
		e.must(err)
		id, err := model.ParseDisplayID(task.DisplayID)
		e.must(err)
		c, err := e.s.AddComment(e.ctx, "test", id, model.CreateCommentInput{Body: "note"})
		e.must(err)
		m, err := e.s.CreateMilestone(e.ctx, "test", p, model.CreateMilestoneInput{Name: "one"})
		e.must(err)
		ids[p] = map[WriteTarget]string{TargetProject: p, TargetTask: task.DisplayID, TargetComment: c.ID, TargetMilestone: m.ID}
	}
	for target, id := range ids["RUN"] {
		if err := e.s.CheckRunnerWrite(e.ctx, r, target, id); err != nil {
			t.Errorf("%s of a listed project: %v", target, err)
		}
	}
	for target, id := range ids["OTH"] {
		if err := e.s.CheckRunnerWrite(e.ctx, r, target, id); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s of another project: %v", target, err)
		}
	}
	for _, target := range []WriteTarget{TargetProject, TargetTask, TargetComment, TargetMilestone} {
		if err := e.s.CheckRunnerWrite(e.ctx, r, target, "NONE-99"); !errors.Is(err, ErrNotFound) {
			t.Errorf("missing %s: %v", target, err)
		}
	}
}

func TestLaunchClaimBringsAToken(t *testing.T) {
	e := newRunnerEnv(t)
	r := e.online("studio")
	sid := e.session()
	earlier, err := e.s.IssueSessionToken(e.ctx, sid, r)
	e.must(err)
	e.enqueue(model.RunnerJobSpec{Key: "k", Kind: model.RunnerJobSessionLaunch, PinnedRunnerID: r,
		Payload: map[string]string{"session_id": sid, "dir": "/work"}})
	c := e.mustClaim(r)
	var got map[string]string
	e.must(json.Unmarshal(c.Payload, &got))
	if got["session_id"] != sid || got["dir"] != "/work" {
		t.Fatalf("payload = %v", got)
	}
	want := RunnerSession{SessionID: sid, RunnerID: r}
	e.wantToken(got["token"], want, nil)
	e.wantToken(earlier, want, ErrSessionTokenEnded)
	var stored, on string
	e.must(e.s.db.QueryRow(`SELECT payload FROM runner_jobs WHERE id = ?`, c.ID).Scan(&stored))
	if strings.Contains(stored, "token") {
		t.Fatalf("the queue keeps the token: %s", stored)
	}
	e.must(e.s.db.QueryRow(`SELECT runner_id FROM agent_sessions WHERE id = ?`, sid).Scan(&on))
	if on != r {
		t.Fatalf("the session is on %q", on)
	}
}

func TestLaunchOfASessionThatIsOver(t *testing.T) {
	e := newRunnerEnv(t)
	r := e.online("studio")
	over := e.session()
	finished := model.AgentFinished
	e.must(e.s.UpdateAgentSession(e.ctx, over, model.AgentSessionUpdate{State: &finished}))
	for _, sid := range []string{over, "missing"} {
		j := e.enqueue(model.RunnerJobSpec{Key: "k-" + sid, Kind: model.RunnerJobSessionLaunch, PinnedRunnerID: r, Payload: map[string]string{"session_id": sid}})
		if c := e.claim(r); c != nil {
			t.Fatalf("%s: the runner got %+v", sid, c)
		}
		e.wantState(j.ID, model.RunnerJobFailed, "The agent session is over")
	}
}

func TestHeartbeatNamesTheLiveHosts(t *testing.T) {
	e := newRunnerEnv(t)
	r, other := e.add("studio"), e.add("mini")
	named, missing, elsewhere, local := e.session(), e.session(), e.session(), e.session()
	for id, on := range map[string]string{named: r, missing: r, elsewhere: other, local: model.LocalRunnerID} {
		e.must(e.s.UpdateAgentSession(e.ctx, id, model.AgentSessionUpdate{RunnerID: &on}))
	}
	want := func(id string, n int) {
		t.Helper()
		a, err := e.s.GetAgentSession(e.ctx, id)
		e.must(err)
		if a.HostMissed != n {
			t.Fatalf("missed %d, want %d", a.HostMissed, n)
		}
	}
	beat := func(sessions *[]string) {
		t.Helper()
		e.beatWith(r, model.RunnerHeartbeat{Sessions: sessions})
	}
	beat(&[]string{named})
	beat(&[]string{named})
	want(named, 0)
	want(missing, 2)
	want(elsewhere, 0)
	want(local, 0)
	// A runner that does not say leaves the counts alone.
	beat(nil)
	want(named, 0)
	want(missing, 2)
	beat(&[]string{missing})
	want(named, 1)
	want(missing, 0)
	beat(&[]string{})
	want(missing, 1)
	starting := model.AgentStarting
	e.must(e.s.UpdateAgentSession(e.ctx, missing, model.AgentSessionUpdate{State: &starting}))
	want(missing, 0)
}

func TestAgentMessagesWaitForTheHost(t *testing.T) {
	e := newRunnerEnv(t)
	sid, other := e.session(), e.session()
	for _, id := range []string{"1", "2", "3"} {
		e.must(e.s.AddAgentMessage(e.ctx, model.AgentMessage{ID: id, SessionID: sid, Text: "t" + id, ImageIDs: []string{"i" + id}}))
	}
	e.wantErr(e.s.AddAgentMessage(e.ctx, model.AgentMessage{ID: "4", SessionID: "nope"}), ErrNotFound, "")
	open := func(want ...string) {
		t.Helper()
		list, err := e.s.OpenAgentMessages(e.ctx, sid)
		e.must(err)
		var got []string
		for _, m := range list {
			got = append(got, m.ID+m.Text+m.ImageIDs[0])
		}
		if !slices.Equal(got, want) {
			t.Fatalf("open = %v, want %v", got, want)
		}
	}
	closed := func(session, id, outcome string, want bool) {
		t.Helper()
		got, err := e.s.CloseAgentMessage(e.ctx, session, id, outcome, "")
		e.must(err)
		if got != want {
			t.Fatalf("close %s as %s = %v, want %v", id, outcome, got, want)
		}
	}
	open("1t1i1", "2t2i2", "3t3i3")
	closed(other, "1", model.MessageDelivered, false)
	closed(sid, "1", model.MessageDelivered, true)
	closed(sid, "1", model.MessageWithdrawn, false)
	closed(sid, "2", model.MessageWithdrawn, true)
	// The host had it already.
	closed(sid, "2", model.MessageDelivered, true)
	open("3t3i3")
	ids, err := e.s.SessionsWithOpenMessages(e.ctx)
	e.must(err)
	if !slices.Equal(ids, []string{sid}) {
		t.Fatalf("sessions = %v", ids)
	}
	finished := model.AgentFinished
	e.must(e.s.UpdateAgentSession(e.ctx, sid, model.AgentSessionUpdate{State: &finished}))
	open()
}

func TestRevokingARunnerStopsItsSessions(t *testing.T) {
	e := newRunnerEnv(t)
	r, other := e.add("studio"), e.add("air")
	put := func(on string, state model.AgentState) string {
		id := e.session()
		e.must(e.s.UpdateAgentSession(e.ctx, id, model.AgentSessionUpdate{RunnerID: &on, State: &state}))
		_, err := e.s.db.Exec(`UPDATE agent_sessions SET resume_at = '2026-01-01T00:00:00Z' WHERE id = ? AND state <> 'finished'`, id)
		e.must(err)
		return id
	}
	send := func(id string) error {
		return e.s.AddAgentMessage(e.ctx, model.AgentMessage{ID: "m" + id, SessionID: id, Text: "go on"})
	}
	running, failed, finished := put(r, model.AgentRunning), put(r, model.AgentFailed), put(r, model.AgentFinished)
	elsewhere := put(other, model.AgentRunning)
	e.must(send(running))
	e.must(send(elsewhere))
	_, err := e.s.RevokeRunner(e.ctx, "studio")
	e.must(err)

	for id, want := range map[string]string{running: "stopped Runner revoked", failed: "stopped Runner revoked", finished: "finished ", elsewhere: "running "} {
		a, err := e.s.GetAgentSession(e.ctx, id)
		e.must(err)
		if got := string(a.State) + " " + a.StateDetail; got != want {
			t.Errorf("session = %q, want %q", got, want)
		}
		if resumes := a.ResumeAt != nil; resumes != (id == elsewhere) {
			t.Errorf("%s: resume at %v", want, a.ResumeAt)
		}
	}
	open, err := e.s.SessionsWithOpenMessages(e.ctx)
	e.must(err)
	if !slices.Equal(open, []string{elsewhere}) {
		t.Errorf("open messages of %v", open)
	}
	e.wantErr(send(failed), ErrConflict, "runner studio was revoked")
	e.wantErr(e.s.CheckRunnerNotRevoked(e.ctx, r), ErrConflict, "cannot be continued")
	e.must(e.s.CheckRunnerNotRevoked(e.ctx, other))
	if name, err := e.s.RevokedRunner(e.ctx, r); err != nil || name != "studio" {
		t.Errorf("revoked runner = %q, %v", name, err)
	}
	if err := e.s.AddRunnerCleanup(e.ctx, model.RunnerCleanup{RunnerID: r, WorktreePath: "/w"}); !errors.Is(err, ErrRunnerRevoked) {
		t.Errorf("cleanup on a revoked runner: %v", err)
	}
}

func TestRunnerPathsKnowTheOriginOfTheLastCheck(t *testing.T) {
	e := newRunnerEnv(t)
	e.add("studio")
	_, err := e.s.SetProjectRunners(e.ctx, "test", "RUN", []model.ProjectRunnerInput{{Runner: "studio", RepoPath: "/work"}})
	e.must(err)
	for name, tc := range map[string]struct {
		check model.RunnerPathCheck
		want  string
	}{
		"found":      {model.RunnerPathCheck{Path: "/work", OriginURL: "https://example.test/r"}, "https://example.test/r"},
		"failed":     {model.RunnerPathCheck{Path: "/work", OriginURL: "https://example.test/r", Error: "no"}, ""},
		"other path": {model.RunnerPathCheck{Path: "/old", OriginURL: "https://example.test/r"}, ""},
	} {
		b, err := json.Marshal(tc.check)
		e.must(err)
		_, err = e.s.db.Exec(`UPDATE project_runners SET path_check = ?`, string(b))
		e.must(err)
		paths, err := e.s.RunnerPaths(e.ctx)
		e.must(err)
		if got := paths["RUN"]; len(got) != 1 || got[0].OriginURL != tc.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
