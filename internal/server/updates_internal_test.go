package server

import (
	"net/http"
	"testing"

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
// falls out when an update skips one.
func TestFillLeftBehind(t *testing.T) {
	e := newSessionEnv(t)
	s := &server{st: e.st}
	_, err := e.st.HeartbeatRunner(t.Context(), e.runnerID, model.RunnerHeartbeat{InstanceID: "i", Starting: true, Protocol: model.RunnerProtocol})
	e.must(err)
	for _, tc := range []struct {
		next, runners int
		sessions      bool
	}{
		{model.RunnerProtocol, 0, false},
		{model.RunnerProtocol + 1, 0, unmarkedHostProtocol < model.RunnerProtocol},
		{model.RunnerProtocol + 2, 1, unmarkedHostProtocol < model.RunnerProtocol+1},
	} {
		var info UpdaterInfo
		e.must(s.fillLeftBehind(t.Context(), &info, tc.next))
		if len(info.WaitingRunners) != tc.runners || (len(info.RestartSessions) > 0) != tc.sessions {
			t.Errorf("protocol %d: runners %v, sessions %+v", tc.next, info.WaitingRunners, info.RestartSessions)
		}
	}
}
