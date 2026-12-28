package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

const agentToken = "secret"

type hostEnv struct {
	st  *store.Store
	c   *client.Client
	url string
	a   *model.AgentSession
	q   *agent.Queue
}

// agentHostServer starts a server with agent sessions on and one session on
// task MOD-1 whose first prompt is "Do the thing".
func agentHostServer(t *testing.T, opts ...func(*server.Options)) hostEnv {
	t.Helper()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	q := agent.NewQueue()
	o := server.Options{Version: "test", Token: agentToken, Agent: agent.NewManager(st, agent.ManagerConfig{Queue: q})}
	for _, f := range opts {
		f(&o)
	}
	ts := httptest.NewServer(server.New(st, o))
	t.Cleanup(ts.Close)
	ctx := t.Context()
	if _, err := st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Module"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := st.CreateAgentSession(ctx, "owner", id, model.NewAgentSession{
		ConversationID: "33333333-3333-4333-8333-333333333333", WorktreePath: "/tmp/wt", Branch: "b",
		Model: "opus", Effort: "high", PermissionMode: "auto", Prompt: "Do the thing"})
	if err != nil {
		t.Fatal(err)
	}
	return hostEnv{st: st, c: client.New(ts.URL, "agent-host", o.Token).WithHTTPClient(testHTTPClient(t)), url: ts.URL, a: a, q: q}
}

func TestHostEndpointsRequireToken(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	// Without a server token the endpoints are off.
	e := agentHostServer(t, func(o *server.Options) { o.Token = "" })
	_, err := e.c.AgentHostInfo(ctx, e.a.ID, 0)
	if s := apiStatus(t, err); s != http.StatusForbidden {
		t.Errorf("host info = %d", s)
	}
	_, err = e.c.PostAgentEvents(ctx, e.a.ID, nil)
	if s := apiStatus(t, err); s != http.StatusForbidden {
		t.Errorf("events = %d", s)
	}
	_, err = e.c.PollAgentCommands(ctx, e.a.ID, 0)
	if s := apiStatus(t, err); s != http.StatusForbidden {
		t.Errorf("poll = %d", s)
	}
	if s := apiStatus(t, e.c.AckAgentCommand(ctx, e.a.ID, "x")); s != http.StatusForbidden {
		t.Errorf("ack = %d", s)
	}

	// With a token configured, a request without it is turned away.
	e = agentHostServer(t)
	if _, err := e.c.AgentHostInfo(ctx, e.a.ID, 0); err != nil {
		t.Fatalf("with token: %v", err)
	}
	_, err = client.New(e.url, "agent-host", "").WithHTTPClient(testHTTPClient(t)).AgentHostInfo(ctx, e.a.ID, 0)
	if s := apiStatus(t, err); s != http.StatusUnauthorized {
		t.Errorf("without token = %d", s)
	}

	// Stub mode works without a token.
	e = agentHostServer(t, func(o *server.Options) { o.Token = ""; o.AgentStub = true })
	if _, err := e.c.AgentHostInfo(ctx, e.a.ID, 0); err != nil {
		t.Errorf("stub host info = %v", err)
	}

	// No manager: 503.
	e = agentHostServer(t, func(o *server.Options) { o.Agent = nil })
	_, err = e.c.AgentHostInfo(ctx, e.a.ID, 0)
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusServiceUnavailable || ae.Detail != "Agent sessions are not configured" {
		t.Errorf("no manager = %v", err)
	}
}

func TestHostInfoResumeFlag(t *testing.T) {
	t.Parallel()
	e := agentHostServer(t)
	ctx := t.Context()
	info, err := e.c.AgentHostInfo(ctx, e.a.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := client.AgentHostInfo{Backend: "claude", Worktree: "/tmp/wt", ConversationID: e.a.ConversationID, Model: "opus", Effort: "high",
		PermissionMode: "auto", Resume: false, Prompt: "Do the thing", LastSeq: 0,
		AppendSystemPrompt: agent.AskInstruction, InjectPlugin: true, HostToken: info.HostToken,
		// A task session may not restart itself.
		DisallowedTools: []string{"mcp__plugin_milepost_milepost__restart_agent_session", "mcp__milepost__restart_agent_session"}}
	if info.HostToken == "" || !reflect.DeepEqual(*info, want) {
		t.Errorf("new session info = %+v", info)
	}

	// Host events alone do not make a conversation to resume.
	if _, err := e.c.PostAgentEvents(ctx, e.a.ID, []model.AgentEvent{
		{Seq: 1, Source: "host", Type: "host/start", Payload: json.RawMessage(`{"argv":["claude"]}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if info, err = e.c.AgentHostInfo(ctx, e.a.ID, 0); err != nil || info.Resume || info.LastSeq != 1 || info.Prompt == "" {
		t.Fatalf("after host event: %+v, %v", info, err)
	}

	n, err := e.c.PostAgentEvents(ctx, e.a.ID, []model.AgentEvent{
		{Seq: 2, Source: "claude", Type: "system/init", Payload: json.RawMessage(`{"type":"system","subtype":"init"}`)},
		{Seq: 2, Source: "claude", Type: "system/init", Payload: json.RawMessage(`{"type":"system","subtype":"init"}`)},
	})
	if err != nil || n != 1 {
		t.Fatalf("post = %d, %v", n, err)
	}
	info, err = e.c.AgentHostInfo(ctx, e.a.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Resume || info.Prompt != "" || info.LastSeq != 2 {
		t.Errorf("resume info = %+v", info)
	}
	evs, err := e.st.AgentEvents(ctx, e.a.ID, 0, 0)
	if err != nil || len(evs) != 2 {
		t.Errorf("stored = %+v, %v", evs, err)
	}
}

func TestPostEventsUnknownSession404(t *testing.T) {
	t.Parallel()
	e := agentHostServer(t)
	_, err := e.c.PostAgentEvents(t.Context(), "NOPE", []model.AgentEvent{
		{Seq: 1, Source: "host", Type: "host/start", Payload: json.RawMessage(`{}`)},
	})
	if s := apiStatus(t, err); s != http.StatusNotFound {
		t.Errorf("status = %d", s)
	}
	_, err = e.c.PollAgentCommands(t.Context(), "NOPE", 0)
	if s := apiStatus(t, err); s != http.StatusNotFound {
		t.Errorf("poll status = %d", s)
	}
	_, err = e.c.AgentHostInfo(t.Context(), "NOPE", 0)
	if s := apiStatus(t, err); s != http.StatusNotFound {
		t.Errorf("host info status = %d", s)
	}
}

func TestPollFinished410(t *testing.T) {
	t.Parallel()
	e := agentHostServer(t)
	finished := model.AgentFinished
	if err := e.st.UpdateAgentSession(t.Context(), e.a.ID, model.AgentSessionUpdate{State: &finished}); err != nil {
		t.Fatal(err)
	}
	_, err := e.c.PollAgentCommands(t.Context(), e.a.ID, 0)
	if s := apiStatus(t, err); s != http.StatusGone {
		t.Errorf("status = %d", s)
	}
}

func TestPollDeliversAndAcks(t *testing.T) {
	t.Parallel()
	e := agentHostServer(t)
	ctx := t.Context()
	wait := e.q.Push(e.a.ID, agent.Command{Kind: "message", Line: json.RawMessage(`{"type":"user"}`)})
	cmds, err := e.c.PollAgentCommands(ctx, e.a.ID, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 1 || cmds[0].Kind != "message" || string(cmds[0].Line) != `{"type":"user"}` {
		t.Fatalf("commands = %+v", cmds)
	}
	if err := e.c.AckAgentCommand(ctx, e.a.ID, cmds[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := wait(ctx); err != nil {
		t.Errorf("wait = %v", err)
	}
	// An unknown or already acked command is 404.
	if s := apiStatus(t, e.c.AckAgentCommand(ctx, e.a.ID, cmds[0].ID)); s != http.StatusNotFound {
		t.Errorf("second ack = %d", s)
	}
}

func TestPollMarksHostSeen(t *testing.T) {
	t.Parallel()
	e := agentHostServer(t)
	start := time.Now()
	cmds, err := e.c.PollAgentCommands(t.Context(), e.a.ID, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 0 {
		t.Errorf("commands = %+v", cmds)
	}
	if d := time.Since(start); d < 40*time.Millisecond {
		t.Errorf("poll returned after %v, it did not wait", d)
	}
	got, err := e.st.GetAgentSession(t.Context(), e.a.ID)
	if err != nil || got.HostSeenAt == nil {
		t.Errorf("host_seen_at not set: %+v, %v", got, err)
	}
}

// A host that was replaced (the server saw no poll for a while and started a
// new one) must not be able to poll, upload or answer commands any more.
func TestReplacedHostIsRejected(t *testing.T) {
	t.Parallel()
	e := agentHostServer(t)
	ctx := t.Context()
	infoA, err := e.c.AgentHostInfo(ctx, e.a.ID, 0)
	if err != nil || infoA.HostToken == "" {
		t.Fatalf("host A info = %+v, %v", infoA, err)
	}
	a := e.c.WithHostToken(infoA.HostToken)
	if _, err := a.PollAgentCommands(ctx, e.a.ID, 0); err != nil {
		t.Fatalf("host A poll before it is replaced: %v", err)
	}
	infoB, err := e.c.AgentHostInfo(ctx, e.a.ID, 0)
	if err != nil || infoB.HostToken == "" || infoB.HostToken == infoA.HostToken {
		t.Fatalf("host B token = %+v, %v", infoB, err)
	}
	b := e.c.WithHostToken(infoB.HostToken)
	if _, err := b.PollAgentCommands(ctx, e.a.ID, 0); err != nil {
		t.Fatalf("host B poll: %v", err)
	}
	evs := []model.AgentEvent{{Seq: 1, Source: "host", Type: "host/exit", Payload: []byte(`{}`)}}
	conflict := func(what string, err error) {
		t.Helper()
		var ae *client.APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusConflict {
			t.Errorf("%s from the replaced host = %v, want 409", what, err)
		}
	}
	_, err = a.PollAgentCommands(ctx, e.a.ID, 0)
	conflict("poll", err)
	_, err = a.PostAgentEvents(ctx, e.a.ID, evs)
	conflict("events", err)
	conflict("ack", a.AckAgentCommand(ctx, e.a.ID, "x"))
	conflict("fail", a.FailAgentCommand(ctx, e.a.ID, "x", "r"))
	if n, err := b.PostAgentEvents(ctx, e.a.ID, evs); err != nil || n != 1 {
		t.Errorf("host B events = %d, %v", n, err)
	}
	// A host without a token (started before this check existed) is accepted.
	if _, err := e.c.PollAgentCommands(ctx, e.a.ID, 0); err != nil {
		t.Errorf("tokenless poll: %v", err)
	}
}

// A command that a replaced host's in-flight poll picks up is failed at once,
// so its sender can resend, and the replaced host gets 409.
func TestReplacedHostInFlightPollFailsItsCommand(t *testing.T) {
	t.Parallel()
	e := agentHostServer(t)
	ctx := t.Context()
	infoA, err := e.c.AgentHostInfo(ctx, e.a.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	a := e.c.WithHostToken(infoA.HostToken)
	polled := make(chan error, 1)
	go func() {
		_, err := a.PollAgentCommands(ctx, e.a.ID, 10*time.Second)
		polled <- err
	}()
	time.Sleep(200 * time.Millisecond) // let the poll start waiting
	if _, err := e.c.AgentHostInfo(ctx, e.a.ID, 0); err != nil {
		t.Fatal(err)
	}
	wait := e.q.Push(e.a.ID, agent.Command{Kind: "message", Line: json.RawMessage(`{"type":"user"}`)})
	var ae *client.APIError
	if err := <-polled; !errors.As(err, &ae) || ae.Status != http.StatusConflict {
		t.Errorf("in-flight poll of the replaced host = %v, want 409", err)
	}
	var cf *agent.CommandFailedError
	if err := wait(ctx); !errors.As(err, &cf) {
		t.Errorf("sender got %v, want a CommandFailedError", err)
	}
}
