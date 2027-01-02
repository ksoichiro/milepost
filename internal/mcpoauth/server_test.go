package mcpoauth_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/ksoichiro/milepost/internal/mcpoauth"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

const (
	origin   = "https://milepost.example"
	resource = origin + "/mcp"
	owner    = "fixture-owner"
	callback = "http://127.0.0.1:49152/callback"
	verifier = "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG"
	formType = "application/x-www-form-urlencoded"
	jsonType = "application/json"
)

type fixture struct {
	router    http.Handler
	projectID string
}

func setup(t *testing.T) fixture {
	t.Helper()
	st, err := storetest.Open(t.Context(), filepath.Join(t.TempDir(), "oauth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	project, err := st.CreateProject(t.Context(), "owner", model.CreateProjectInput{Prefix: "DEMO", Name: "Demo"})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := mcpoauth.New(st, origin+"/", owner)
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	srv.Mount(r)
	r.Handle("/mcp", srv.Protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mcpoauth.ScopedTasks(r.Context()) != nil {
			w.Header().Set("X-Test-Scoped", "yes")
		}
		w.WriteHeader(http.StatusNoContent)
	})))
	return fixture{router: r, projectID: project.ID}
}

func (f fixture) call(t *testing.T, method, path, body, contentType, bearer, requestOrigin string, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, origin+path, strings.NewReader(body)).WithContext(t.Context())
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Origin", requestOrigin)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s %s: got status %d, want %d", method, strings.SplitN(path, "?", 2)[0], w.Code, want)
	}
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var result T
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("invalid response JSON: %v", err)
	}
	return result
}

func (f fixture) register(t *testing.T) string {
	t.Helper()
	w := f.call(t, "POST", "/oauth/register", `{"redirect_uris":["`+callback+`"]}`, jsonType, "", "", 201)
	res := decode[struct {
		ID   string `json:"client_id"`
		Name string `json:"client_name"`
	}](t, w)
	if res.ID == "" || res.Name != "Native MCP client" {
		t.Fatal("missing client identity or default display name")
	}
	return res.ID
}

func authorization(client string) url.Values {
	sum := sha256.Sum256([]byte(verifier))
	return url.Values{
		"client_id": {client}, "redirect_uri": {callback}, "resource": {resource},
		"response_type": {"code"}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
		"state":          {"test-state"}, "scope": {"tasks:read tasks:write"},
	}
}

func (f fixture) authorize(t *testing.T, params, form url.Values) string {
	t.Helper()
	w := f.call(t, "POST", "/oauth/authorize?"+params.Encode(), form.Encode(), formType, "", origin, 302)
	if w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("authorization redirect must not disclose a referrer")
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), callback+"?") || loc.Query().Get("state") != "test-state" || loc.Query().Get("code") == "" {
		t.Fatal("unexpected authorization redirect")
	}
	return loc.Query().Get("code")
}

type tokens struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Scope   string `json:"scope"`
	Expires int    `json:"expires_in"`
}

func (f fixture) exchange(t *testing.T, params url.Values) tokens {
	t.Helper()
	res := decode[tokens](t, f.call(t, "POST", "/oauth/token", params.Encode(), formType, "", "", 200))
	if res.Access == "" || res.Refresh == "" || res.Expires != 3600 {
		t.Fatal("missing credential or unexpected access lifetime")
	}
	return res
}

func TestOAuthDiscovery(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for _, tc := range []struct{ path, key, value string }{
		{"/.well-known/oauth-protected-resource/mcp", "resource", resource},
		{"/.well-known/oauth-authorization-server", "issuer", origin},
	} {
		w := f.call(t, "GET", tc.path, "", "", "", "", 200)
		body := decode[map[string]any](t, w)
		if body[tc.key] != tc.value || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: incorrect metadata or cache policy", tc.path)
		}
	}
	w := f.call(t, "GET", "/mcp", "", "", "", "", 401)
	if !strings.Contains(w.Header().Get("WWW-Authenticate"), "oauth-protected-resource") {
		t.Error("MCP bearer challenge does not advertise discovery")
	}
	if mcpoauth.ScopedTasks(t.Context()) != nil {
		t.Error("an unauthenticated context should not expose scoped tasks")
	}
}

func TestOAuthGrantLifecycle(t *testing.T) {
	t.Parallel()
	f := setup(t)
	client := f.register(t)
	params := authorization(client)

	w := f.call(t, "GET", "/oauth/authorize?"+params.Encode(), "", "", "", "", 200)
	if !strings.Contains(w.Body.String(), "Native MCP client") || w.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatal("incorrect consent page")
	}
	if got := w.Header().Get("Content-Security-Policy"); !strings.HasSuffix(got, "form-action 'self' http://127.0.0.1:49152") {
		t.Fatalf("consent form-action does not allow only the registered loopback origin: %q", got)
	}
	approval := url.Values{"owner": {owner}, "projects": {"demo, DEMO"}, "write": {"yes"}}
	code := f.authorize(t, params, approval)
	exchange := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {client}, "resource": {resource},
		"redirect_uri": {callback}, "code": {code}, "code_verifier": {verifier},
	}
	first := f.exchange(t, exchange)
	if first.Scope != "tasks:read tasks:write" {
		t.Fatalf("unexpected write grant scope: %q", first.Scope)
	}
	f.call(t, "POST", "/oauth/token", exchange.Encode(), formType, "", "", 400)
	w = f.call(t, "GET", "/mcp", "", "", first.Access, "", 204)
	if w.Header().Get("X-Test-Scoped") != "yes" {
		t.Fatal("access token did not attach scoped tasks")
	}
	grants := decode[[]store.OAuthGrant](t, f.call(t, "GET", "/oauth/grants", "", "", owner, "", 200))
	if len(grants) != 1 || !grants[0].Write || len(grants[0].ProjectIDs) != 1 || grants[0].ProjectIDs[0] != f.projectID {
		t.Fatal("grant did not retain the one approved project")
	}

	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {client}, "resource": {resource}, "refresh_token": {first.Refresh}}
	next := f.exchange(t, refresh)
	if next.Access == first.Access || next.Refresh == first.Refresh || next.Scope != first.Scope {
		t.Fatal("refresh did not rotate both tokens and preserve scope")
	}
	f.call(t, "GET", "/mcp", "", "", first.Access, "", 401)
	f.call(t, "GET", "/mcp", "", "", next.Access, "", 204)
	f.call(t, "POST", "/oauth/token", refresh.Encode(), formType, "", "", 400)
	f.call(t, "GET", "/mcp", "", "", next.Access, "", 401)

	approval.Del("write")
	exchange.Set("code", f.authorize(t, params, approval))
	readOnly := f.exchange(t, exchange)
	if readOnly.Scope != "tasks:read" {
		t.Fatalf("unexpected read-only grant scope: %q", readOnly.Scope)
	}
	revoke := url.Values{"client_id": {client}, "token": {readOnly.Access}}
	f.call(t, "POST", "/oauth/revoke", revoke.Encode(), formType, "", "", 200)
	f.call(t, "POST", "/oauth/revoke", revoke.Encode(), formType, "", "", 200)
	f.call(t, "GET", "/mcp", "", "", readOnly.Access, "", 401)

	exchange.Set("code", f.authorize(t, params, approval))
	admin := f.exchange(t, exchange)
	grants = decode[[]store.OAuthGrant](t, f.call(t, "GET", "/oauth/grants", "", "", owner, "", 200))
	if len(grants) != 1 {
		t.Fatal("expected just the remaining active grant")
	}
	f.call(t, "DELETE", "/oauth/grants/"+grants[0].ID, "", "", admin.Access, "", 401)
	f.call(t, "DELETE", "/oauth/grants/"+grants[0].ID, "", "", owner, "", 204)
	f.call(t, "GET", "/mcp", "", "", admin.Access, "", 401)
}

func TestOAuthInputValidation(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for _, raw := range []string{"http://milepost.example", "https://milepost.example/subpath", "https://milepost.example?query", "https://milepost.example#fragment"} {
		if _, err := mcpoauth.New(nil, raw, owner); err == nil {
			t.Errorf("accepted invalid origin %q", raw)
		}
	}
	if _, err := mcpoauth.New(nil, origin, ""); err == nil {
		t.Error("accepted missing owner credential")
	}
	f.call(t, "POST", "/oauth/register", `{"redirect_uris":["http://other.example:49152/callback"]}`, jsonType, "", "", 400)
	params := authorization(f.register(t))
	query := "/oauth/authorize?" + params.Encode()
	for _, tc := range []struct {
		project, requestOrigin, credential string
		status                             int
	}{
		{"DEMO", "https://other.example", owner, 403}, {"DEMO", origin, "wrong", 403},
		{"", origin, owner, 400}, {"UNKNOWN", origin, owner, 400},
	} {
		form := url.Values{"owner": {tc.credential}, "projects": {tc.project}}
		f.call(t, "POST", query, form.Encode(), formType, "", tc.requestOrigin, tc.status)
	}
	params.Set("scope", "tasks:read")
	write := url.Values{"owner": {owner}, "projects": {"DEMO"}, "write": {"yes"}}
	f.call(t, "POST", "/oauth/authorize?"+params.Encode(), write.Encode(), formType, "", origin, 400)
	params.Set("scope", "outside")
	f.call(t, "GET", "/oauth/authorize?"+params.Encode(), "", "", "", "", 400)
	params.Set("state", "")
	f.call(t, "GET", "/oauth/authorize?"+params.Encode(), "", "", "", "", 400)
	for _, body := range []string{
		"resource=https%3A%2F%2Fother.example%2Fmcp",
		url.Values{"resource": {resource}}.Encode(),
		url.Values{"resource": {resource}, "client_id": {"native"}, "grant_type": {"client_credentials"}}.Encode(),
		url.Values{"resource": {resource}, "client_id": {"native"}, "grant_type": {"authorization_code"}}.Encode(),
		url.Values{"resource": {resource}, "client_id": {"native"}, "grant_type": {"refresh_token"}, "scope": {"tasks:write"}}.Encode(),
		url.Values{"resource": {resource}, "client_id": {"native"}, "grant_type": {"refresh_token"}}.Encode(),
	} {
		f.call(t, "POST", "/oauth/token", body, formType, "", "", 400)
	}
	f.call(t, "POST", "/oauth/revoke", "", formType, "", "", 400)
	f.call(t, "GET", "/oauth/grants", "", "", "", "", 401)
}

// The hosted callback must work through every step, and nothing near it may.
func TestOAuthHostedCallback(t *testing.T) {
	t.Parallel()
	f := setup(t)
	const hosted = "https://claude.ai/api/mcp/auth_callback"
	for _, raw := range []string{
		"http://claude.ai/api/mcp/auth_callback", hosted + "/", hosted + "?x=1", hosted + "#x",
		"https://claude.ai:8443/api/mcp/auth_callback", "https://x.claude.ai/api/mcp/auth_callback",
		"https://claude.ai.example/api/mcp/auth_callback", "https://u@claude.ai/api/mcp/auth_callback",
		"https://claude.ai/other",
	} {
		f.call(t, "POST", "/oauth/register", `{"redirect_uris":["`+raw+`"]}`, jsonType, "", "", 400)
	}
	w := f.call(t, "POST", "/oauth/register", `{"client_name":"Claude","redirect_uris":["`+hosted+`"]}`, jsonType, "", "", 201)
	client := decode[struct {
		ID string `json:"client_id"`
	}](t, w).ID
	params := authorization(client)
	params.Set("redirect_uri", hosted)
	w = f.call(t, "GET", "/oauth/authorize?"+params.Encode(), "", "", "", "", 200)
	if got := w.Header().Get("Content-Security-Policy"); !strings.HasSuffix(got, "form-action 'self' https://claude.ai") {
		t.Fatalf("consent form-action does not allow the hosted origin: %q", got)
	}
	approval := url.Values{"owner": {owner}, "projects": {"DEMO"}, "write": {"yes"}}
	w = f.call(t, "POST", "/oauth/authorize?"+params.Encode(), approval.Encode(), formType, "", origin, 302)
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), hosted+"?") || loc.Query().Get("code") == "" {
		t.Fatal("unexpected authorization redirect")
	}
	got := f.exchange(t, url.Values{
		"grant_type": {"authorization_code"}, "client_id": {client}, "resource": {resource},
		"redirect_uri": {hosted}, "code": {loc.Query().Get("code")}, "code_verifier": {verifier},
	})
	f.call(t, "GET", "/mcp", "", "", got.Access, "", 204)
}
