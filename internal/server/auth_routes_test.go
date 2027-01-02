package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// opens names the token that opens a route.
type opens string

const (
	byNobody   opens = "open"
	byServer   opens = "server"
	byRunner   opens = "runner"
	byTerminal opens = "terminal"
)

// notServerToken lists the routes that need another token than the server's, or
// none. Every other route has to be in ownerRoutes, so a new one fails the test
// below until someone decides who may use it.
var notServerToken = map[string]opens{
	"GET /api/v1/health":                   byNobody,
	"GET /schemas/{}":                      byNobody, // the shapes of the public API, no data
	"POST /api/v1/runner/register":         byNobody, // its one-time code is the credential
	"POST /api/v1/runner/heartbeat":        byRunner,
	"POST /api/v1/runner/claim":            byRunner,
	"POST /api/v1/runner/jobs/{}/log":      byRunner,
	"GET /api/v1/runner/jobs/{}/images/{}": byRunner,
	"POST /api/v1/runner/jobs/{}/result":   byRunner,
	"POST /api/v1/terminal-host/poll":      byTerminal,
	"POST /api/v1/terminal-host/output":    byTerminal,
	"POST /api/v1/terminal-host/exit":      byTerminal,
}

func TestEveryRouteHasItsToken(t *testing.T) {
	t.Parallel()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e, err := st.AddRunner(t.Context(), "studio")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := st.RegisterRunner(t.Context(), e.Code)
	if err != nil {
		t.Fatal(err)
	}

	p, err := st.CreateProject(t.Context(), "owner", model.CreateProjectInput{Prefix: "TRM", Name: "Terminals"})
	if err != nil {
		t.Fatal(err)
	}
	term, err := st.CreateTerminal(t.Context(), "owner", model.TerminalCreate{ProjectID: p.ID, RunnerID: model.LocalRunnerID, Dir: "/work"})
	if err != nil {
		t.Fatal(err)
	}
	termToken, err := st.IssueTerminalToken(t.Context(), term.ID)
	if err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	registerAPI(r, st, Options{Token: "secret"})
	// Only the authentication is under test, so a request that passes it stops
	// here instead of running the operation.
	h := apiAuth(st, "secret", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	passes := func(method, path, token string) bool {
		req := httptest.NewRequest(method, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code == http.StatusTeapot
	}

	seen, unlisted := map[string]bool{}, []string{}
	err = chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		path := pathParam.ReplaceAllString(route, "{}")
		key := method + " " + path
		seen[key] = true
		want, listed := notServerToken[key]
		if !listed {
			want = byServer
			if !ownerRoutes[key] {
				unlisted = append(unlisted, key)
			}
		}
		url := strings.ReplaceAll(path, "{}", "x")
		for token, allowed := range map[string]bool{
			"":        want == byNobody,
			"secret":  want == byNobody || want == byServer,
			reg.Token: want == byNobody || want == byRunner,
			termToken: want == byNobody || want == byTerminal,
			"wrong":   want == byNobody,
		} {
			if got := passes(method, url, token); got != allowed {
				name := map[string]string{"": "no", "secret": "the server", reg.Token: "the runner", termToken: "the terminal", "wrong": "a wrong"}[token]
				t.Errorf("%s with %s token: passes = %v, want %v", key, name, got, allowed)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(unlisted)
	if len(unlisted) > 0 {
		t.Errorf("routes nobody listed. Decide which token opens each one, then add it to ownerRoutes or notServerToken:\n\t%s", strings.Join(unlisted, "\n\t"))
	}
	for key := range notServerToken {
		if !seen[key] {
			t.Errorf("notServerToken lists %q, which does not exist", key)
		}
	}
	for key := range ownerRoutes {
		if !seen[key] {
			t.Errorf("ownerRoutes lists %q, which does not exist", key)
		}
	}
}

// The MCP tools call the API behind the authentication, so the runner endpoints
// must refuse a request that has no runner themselves.
func TestRunnerEndpointsRefuseWithoutARunner(t *testing.T) {
	t.Parallel()
	r := chi.NewRouter()
	registerAPI(r, nil, Options{Token: "secret"})
	claim := `{"instance_id":"i","class":"ops","slots":1}`
	for path, body := range map[string]string{
		"heartbeat":     `{"instance_id":"i","protocol":1,"version":"","os":"","arch":"","capabilities":{}}`,
		"claim":         claim,
		"jobs/x/log":    `{"claim_token":"t","offset":0,"data":""}`,
		"jobs/x/result": `{"claim_token":"t","outcome":"` + model.RunnerOutcomeSuccess + `"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, runnerPrefix+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d %s", path, rec.Code, rec.Body)
		}
	}
}
