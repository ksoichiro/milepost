package server

import (
	"net/http"
	"slices"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

// An agent session on a runner holds a token of its own. It must not be able to
// update the server, whatever actor it names.
func TestUpdaterRefusesASessionToken(t *testing.T) {
	e := newSessionEnv(t)
	for path, method := range map[string]string{
		"/api/v1/updater":          http.MethodGet,
		"/api/v1/updater/requests": http.MethodPost,
		"/api/v1/updater/check":    http.MethodPost,
		"/api/v1/updater/logs/x":   http.MethodGet,
	} {
		body := ""
		if method == http.MethodPost {
			body = `{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`
		}
		if code, detail := e.do(method, path, body, "X-Milepost-Actor", "ksoichiro"); code != http.StatusForbidden {
			t.Errorf("%s %s = %d %q, want 403", method, path, code, detail)
		}
	}
}

// The server serves its own protocol and the one before. The dialog names who
// falls out when an update skips one. A host says with each poll what it speaks.
func TestFillLeftBehind(t *testing.T) {
	e := newSessionEnv(t)
	s := &server{st: e.st, hasToken: true, agent: agent.NewManager(e.st, agent.ManagerConfig{})}
	r := chi.NewRouter()
	s.registerAgentHost(humachi.New(r, huma.DefaultConfig("test", "1")))
	_, err := e.st.HeartbeatRunner(t.Context(), e.runnerID, model.RunnerHeartbeat{InstanceID: "i", Starting: true, Protocol: model.RunnerProtocol})
	e.must(err)
	e.must(e.st.ClaimAgentHost(t.Context(), e.sid, "host"))
	check := func(host string, next, runners int, listed bool) {
		t.Helper()
		var info UpdaterInfo
		e.must(s.fillLeftBehind(t.Context(), &info, next))
		got := slices.ContainsFunc(info.RestartSessions, func(u UpdaterSession) bool { return u.SessionID == e.sid })
		if len(info.WaitingRunners) != runners || got != listed {
			t.Errorf("%s, protocol %d: runners %v, sessions %+v", host, next, info.WaitingRunners, info.RestartSessions)
		}
	}
	const p = model.RunnerProtocol
	unmarked := func(host string) {
		t.Helper()
		check(host, p, 0, unmarkedHostProtocol < p-1)
		check(host, p+1, 0, unmarkedHostProtocol < p)
		check(host, p+2, 1, unmarkedHostProtocol < p+1)
	}
	unmarked("a host that has not polled")

	_, err = client.NewInProcess(r, "host").WithHostToken("host").PollAgentCommands(t.Context(), e.sid, 0)
	e.must(err)
	check("a host of this build", p, 0, false)
	check("a host of this build", p+1, 0, false)
	check("a host of this build", p+2, 1, true)

	// An older host took the session over.
	_, err = client.NewInProcess(r, "host").PollAgentCommands(t.Context(), e.sid, 0)
	e.must(err)
	unmarked("a host that does not say")
}
