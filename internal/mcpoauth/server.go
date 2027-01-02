// Package mcpoauth serves the owner-approved OAuth flow for remote MCP.
package mcpoauth

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	oauth "github.com/go-oauth2/oauth2/v4"
	"github.com/go-oauth2/oauth2/v4/manage"
	oauthserver "github.com/go-oauth2/oauth2/v4/server"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/ksoichiro/milepost/internal/store"
)

const (
	readScope        = "tasks:read"
	writeScope       = "tasks:write"
	accessLifetime   = time.Hour
	refreshLifetime  = 30 * 24 * time.Hour
	resourceMetadata = "/.well-known/oauth-protected-resource/mcp"
	issuerMetadata   = "/.well-known/oauth-authorization-server"
)

type Server struct {
	store                        *store.Store
	issuer, resource, ownerToken string
	server                       *oauthserver.Server
	manager                      *manage.Manager
}

// New requires an explicit externally used HTTPS origin and existing owner
// authentication. The application still binds on its original local listener.
func New(s *store.Store, origin, ownerToken string) (*Server, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || ownerToken == "" {
		return nil, errors.New("MCP OAuth requires an explicit HTTPS origin and owner token")
	}
	origin = strings.TrimSuffix(origin, "/")
	out := &Server{store: s, issuer: origin, resource: origin + "/mcp", ownerToken: ownerToken}
	m := manage.NewManager()
	m.MapAuthorizeGenerate(codeGenerator{})
	m.MapAccessGenerate(tokenGenerator{})
	m.MapClientStorage(persistence{})
	m.MapTokenStorage(persistence{})
	m.SetAuthorizeCodeExp(5 * time.Minute)
	m.SetAuthorizeCodeTokenCfg(&manage.Config{AccessTokenExp: accessLifetime, RefreshTokenExp: refreshLifetime, IsGenerateRefresh: true})
	m.SetRefreshTokenCfg(&manage.RefreshingConfig{AccessTokenExp: accessLifetime, RefreshTokenExp: refreshLifetime, IsGenerateRefresh: true, IsRemoveAccess: true, IsRemoveRefreshing: true})
	m.SetValidateURIHandler(func(base, callback string) error {
		if base != callback || !allowedCallback(callback) {
			return errors.New("invalid redirect URI")
		}
		return nil
	})
	cfg := oauthserver.NewConfig()
	cfg.AllowedResponseTypes = []oauth.ResponseType{oauth.Code}
	cfg.AllowedGrantTypes = []oauth.GrantType{oauth.AuthorizationCode, oauth.Refreshing}
	cfg.AllowedCodeChallengeMethods = []oauth.CodeChallengeMethod{oauth.CodeChallengeS256}
	cfg.ForcePKCE = true
	srv := oauthserver.NewServer(cfg, m)
	srv.SetClientInfoHandler(oauthserver.ClientFormHandler)
	srv.SetUserAuthorizationHandler(func(_ http.ResponseWriter, r *http.Request) (string, error) {
		return r.Context().Value(grantContextKey{}).(string), nil
	})
	out.server, out.manager = srv, m
	return out, nil
}

func (s *Server) Mount(r chi.Router) {
	r.Get(resourceMetadata, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, oauthex.ProtectedResourceMetadata{Resource: s.resource, AuthorizationServers: []string{s.issuer}, ScopesSupported: []string{readScope, writeScope}, BearerMethodsSupported: []string{"header"}, ResourceName: "Milepost"})
	})
	r.Get(issuerMetadata, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"issuer": s.issuer, "authorization_endpoint": s.issuer + "/oauth/authorize", "token_endpoint": s.issuer + "/oauth/token",
			"registration_endpoint": s.issuer + "/oauth/register", "revocation_endpoint": s.issuer + "/oauth/revoke", "revocation_endpoint_auth_methods_supported": []string{"none"}, "response_types_supported": []string{"code"},
			"grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"none"}, "scopes_supported": []string{readScope, writeScope},
		})
	})
	r.Get("/oauth/authorize", s.authorize)
	r.Post("/oauth/authorize", s.authorize)
	r.Post("/oauth/token", s.exchange)
	r.Post("/oauth/register", s.register)
	r.Post("/oauth/revoke", s.revoke)
	r.Get("/oauth/grants", s.grants)
	r.Delete("/oauth/grants/{id}", s.grants)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func invalid(w http.ResponseWriter, code string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": code})
}

// hostedCallback is where claude.ai receives the authorization code. It is the
// only callback outside loopback, and it is compared as an exact string.
const hostedCallback = "https://claude.ai/api/mcp/auth_callback"

func allowedCallback(raw string) bool {
	return raw == hostedCallback || localCallback(raw)
}

func localCallback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || u.Path == "" || u.Opaque != "" {
		return false
	}
	host := u.Hostname()
	n, e := strconv.Atoi(u.Port())
	return e == nil && n > 0 && n <= 65535 && (host == "localhost" || net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback())
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	var in struct {
		Name     string   `json:"client_name"`
		Redirect []string `json:"redirect_uris"`
		Auth     string   `json:"token_endpoint_auth_method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Redirect) != 1 || !allowedCallback(in.Redirect[0]) || len(in.Name) > 120 || (in.Auth != "" && in.Auth != "none") {
		invalid(w, "invalid_client_metadata")
		return
	}
	if in.Name == "" {
		in.Name = "Native MCP client"
	}
	id := newSecret()
	err := s.store.OAuthWrite(r.Context(), func(q *store.OAuthQueries) error {
		now := time.Now().Unix()
		if err := q.Prune(now); err != nil {
			return err
		}
		return q.Register(id, in.Name, in.Redirect[0], now)
	})
	if err != nil {
		invalid(w, "invalid_client_metadata")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"client_id": id, "client_name": in.Name, "redirect_uris": in.Redirect, "token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}})
}

var consent = template.Must(template.New("consent").Parse(`<!doctype html>
<meta charset="utf-8"><title>Authorize Milepost MCP</title>
<h1>Authorize Milepost MCP</h1>
<p>Client: {{.Client.Name}} (client-supplied label). Callback: {{.Client.RedirectURI}}</p>
<p>Continue only if you started this sign-in yourself. Keep the owner token on this page; never give it to the MCP client.</p>
<form method="post">
<label>Owner token <input name="owner" type="password" autocomplete="off" required></label>
<label>Project prefixes (comma separated) <input name="projects" maxlength="500" required></label>
<label><input type="checkbox" name="write" value="yes"> Also allow creating and updating tasks and adding comments</label>
<button type="submit">Authorize</button>
</form>`))

type grantContextKey struct{}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	qv := r.URL.Query()
	var c store.OAuthClient
	err := s.store.OAuthRead(r.Context(), func(q *store.OAuthQueries) error {
		var e error
		c, e = q.Client(qv.Get("client_id"))
		return e
	})
	challenge := qv.Get("code_challenge")
	state := qv.Get("state")
	if err != nil || c.RedirectURI != qv.Get("redirect_uri") || qv.Get("resource") != s.resource || qv.Get("response_type") != "code" ||
		qv.Get("code_challenge_method") != "S256" || !validChallenge(challenge) || state == "" || len(state) > 1024 {
		invalid(w, "invalid_request")
		return
	}
	for _, scope := range strings.Fields(qv.Get("scope")) {
		if scope != readScope && scope != writeScope {
			invalid(w, "invalid_scope")
			return
		}
	}
	if r.Method == http.MethodGet {
		if !allowedCallback(c.RedirectURI) {
			invalid(w, "invalid_request")
			return
		}
		// Chromium applies form-action to the redirect too. Allow only this
		// client's registered callback origin in addition to the form's origin.
		callback, _ := url.Parse(c.RedirectURI) // Validated by allowedCallback.
		callbackOrigin := callback.Scheme + "://" + callback.Host
		w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self' "+callbackOrigin)
		// no-referrer serializes Origin as null on the browser's form POST.
		// Keep the expected Origin without sending a referrer to other sites.
		// The POST response still uses no-referrer for the client redirect.
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = consent.Execute(w, struct{ Client store.OAuthClient }{c})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if r.Header.Get("Origin") != s.issuer || r.ParseForm() != nil || !equalSecret(r.PostForm.Get("owner"), s.ownerToken) {
		http.Error(w, "Owner authorization required", http.StatusForbidden)
		return
	}
	input := strings.FieldsFunc(strings.ToUpper(r.PostForm.Get("projects")), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
	if len(input) == 0 || len(input) > 100 {
		invalid(w, "invalid_request")
		return
	}
	all, err := s.store.ListProjects(r.Context(), false)
	if err != nil {
		http.Error(w, "Authorization unavailable", http.StatusServiceUnavailable)
		return
	}
	known := map[string]string{}
	for _, p := range all {
		known[p.Prefix] = p.ID
	}
	var ids []string
	used := map[string]bool{}
	for _, p := range input {
		id, ok := known[p]
		if !ok {
			invalid(w, "invalid_request")
			return
		}
		if !used[id] {
			ids = append(ids, id)
			used[id] = true
		}
	}
	write := r.PostForm.Get("write") == "yes"
	if write && qv.Get("scope") != "" && !hasScope(qv.Get("scope"), writeScope) {
		invalid(w, "invalid_scope")
		return
	}
	g := store.OAuthGrant{ID: newSecret(), ClientID: c.ID, Resource: s.resource, ProjectIDs: ids, Write: write, ExpiresAt: time.Now().Add(refreshLifetime).Unix()}
	qv.Set("scope", readScope)
	if write {
		qv.Set("scope", readScope+" "+writeScope)
	}
	// Pass only OAuth parameters to the library; never retain the owner token.
	r = r.Clone(r.Context())
	r.URL.RawQuery = qv.Encode()
	r.Form, r.PostForm = qv, nil
	out := newBufferedResponse()
	err = s.store.OAuthWrite(r.Context(), func(q *store.OAuthQueries) error {
		if err := q.Approve(g); err != nil {
			return err
		}
		ctx := context.WithValue(withQueries(r.Context(), q), grantContextKey{}, g.ID)
		if err := s.server.HandleAuthorizeRequest(out, r.WithContext(ctx)); err != nil {
			return err
		}
		loc, err := url.Parse(out.Header().Get("Location"))
		if err != nil || loc.Query().Get("code") == "" {
			return errors.New("missing authorization code")
		}
		return nil
	})
	if err != nil {
		invalid(w, "invalid_request")
		return
	}
	copyResponse(w, out)
}

func (s *Server) exchange(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil || r.PostForm.Get("resource") != s.resource || r.URL.RawQuery != "" {
		invalid(w, "invalid_target")
		return
	}
	if r.PostForm.Get("client_id") == "" {
		invalid(w, "invalid_client")
		return
	}
	kind, secret := "code", r.PostForm.Get("code")
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		if r.PostForm.Get("redirect_uri") == "" || !validVerifier(r.PostForm.Get("code_verifier")) {
			invalid(w, "invalid_grant")
			return
		}
	case "refresh_token":
		kind, secret = "refresh", r.PostForm.Get("refresh_token")
		if r.PostForm.Get("scope") != "" {
			invalid(w, "invalid_scope")
			return
		}
	default:
		invalid(w, "unsupported_grant_type")
		return
	}
	if secret == "" || len(secret) > 256 {
		invalid(w, "invalid_grant")
		return
	}
	out := newBufferedResponse()
	err := s.store.OAuthWrite(r.Context(), func(q *store.OAuthQueries) error {
		rec, err := q.Token(kind, digest(secret))
		if kind == "refresh" && errors.Is(err, store.ErrNotFound) {
			gid, e := q.SpentRefresh(digest(secret))
			if e == nil {
				g, e := q.Grant(gid)
				if e != nil {
					return e
				}
				if g.ClientID == r.PostForm.Get("client_id") {
					if e = q.Revoke(gid); e != nil {
						return e
					}
					invalid(out, "invalid_grant")
					return nil
				}
			} else if !errors.Is(e, store.ErrNotFound) {
				return e
			}
		}
		if err != nil {
			return err
		}
		g, err := q.Grant(rec.GrantID)
		if err != nil {
			return err
		}
		if g.ClientID != r.PostForm.Get("client_id") || g.Resource != s.resource || g.ExpiresAt <= time.Now().Unix() {
			return store.ErrForbidden
		}
		if err := s.server.HandleTokenRequest(out, r.WithContext(withQueries(r.Context(), q))); err != nil {
			return err
		}
		if out.code != http.StatusOK {
			return store.ErrForbidden // Do not commit writes on a failed exchange.
		}
		return nil
	})
	if err != nil {
		invalid(w, "invalid_grant")
		return
	}
	copyResponse(w, out)
}

// Buffer the library reply until the SQLite transaction commits.
type bufferedResponse struct {
	header http.Header
	body   bytes.Buffer
	code   int
}

func newBufferedResponse() *bufferedResponse    { return &bufferedResponse{header: make(http.Header)} }
func (b *bufferedResponse) Header() http.Header { return b.header }
func (b *bufferedResponse) WriteHeader(code int) {
	if b.code == 0 {
		b.code = code
	}
}
func (b *bufferedResponse) Write(data []byte) (int, error) {
	b.WriteHeader(http.StatusOK)
	return b.body.Write(data)
}

func copyResponse(w http.ResponseWriter, out *bufferedResponse) {
	for k, vs := range out.Header() {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(out.code)
	_, _ = w.Write(out.body.Bytes())
}

// revoke accepts a public client's own token. As with RFC 7009, the
// response does not disclose whether a token exists or belonged to the client.
func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil || r.URL.RawQuery != "" {
		invalid(w, "invalid_request")
		return
	}
	token, clientID := r.PostForm.Get("token"), r.PostForm.Get("client_id")
	if token == "" || len(token) > 256 || clientID == "" {
		invalid(w, "invalid_request")
		return
	}
	err := s.store.OAuthWrite(r.Context(), func(q *store.OAuthQueries) error {
		sum := digest(token)
		for _, kind := range []string{"refresh", "access"} {
			record, err := q.Token(kind, sum)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			grant, err := q.Grant(record.GrantID)
			if err != nil {
				return err
			}
			if grant.ClientID == clientID && grant.Resource == s.resource {
				return q.Revoke(grant.ID)
			}
		}
		return nil
	})
	if err != nil {
		http.Error(w, "Revocation unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) grants(w http.ResponseWriter, r *http.Request) {
	if !equalSecret(r.Header.Get("Authorization"), "Bearer "+s.ownerToken) {
		http.Error(w, "Owner authorization required", http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodDelete {
		err := s.store.OAuthWrite(r.Context(), func(q *store.OAuthQueries) error { return q.Revoke(chi.URLParam(r, "id")) })
		if err != nil {
			http.Error(w, "Could not revoke grant", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var all []store.OAuthGrant
	err := s.store.OAuthRead(r.Context(), func(q *store.OAuthQueries) error {
		var e error
		all, e = q.Grants()
		return e
	})
	if err != nil {
		http.Error(w, "Could not list grants", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, all)
}

func equalSecret(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func hasScope(scopes, want string) bool {
	for _, v := range strings.Fields(scopes) {
		if v == want {
			return true
		}
	}
	return false
}

func (s *Server) Protect(next http.Handler) http.Handler {
	return auth.RequireBearerToken(s.verify, &auth.RequireBearerTokenOptions{ResourceMetadataURL: s.issuer + resourceMetadata})(next)
}

func (s *Server) verify(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	if len(token) > 256 {
		return nil, auth.ErrInvalidToken
	}
	var info *auth.TokenInfo
	err := s.store.OAuthRead(ctx, func(q *store.OAuthQueries) error {
		ti, err := s.manager.LoadAccessToken(withQueries(ctx, q), token)
		if err != nil {
			return auth.ErrInvalidToken
		}
		g, err := q.Grant(ti.GetUserID())
		if err != nil || g.Resource != s.resource || g.ClientID != ti.GetClientID() || g.ExpiresAt <= time.Now().Unix() || !hasScope(ti.GetScope(), readScope) {
			return auth.ErrInvalidToken
		}
		info = &auth.TokenInfo{UserID: g.ID, Scopes: strings.Fields(ti.GetScope()), Expiration: ti.GetAccessCreateAt().Add(ti.GetAccessExpiresIn()),
			Extra: map[string]any{"tasks": s.store.MCPTasks(g.ProjectIDs, g.Write && hasScope(ti.GetScope(), writeScope), fmt.Sprintf("mcp:%s", g.ClientID))}}
		return nil
	})
	return info, err
}

// ScopedTasks is the grant-checked tool backend for the authenticated request.
func ScopedTasks(ctx context.Context) *store.MCPTasks {
	if ti := auth.TokenInfoFromContext(ctx); ti != nil {
		tasks, _ := ti.Extra["tasks"].(*store.MCPTasks)
		return tasks
	}
	return nil
}
