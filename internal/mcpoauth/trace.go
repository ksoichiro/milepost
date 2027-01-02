package mcpoauth

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// shownParams are the parameters whose values are not credentials. Every other
// parameter (code, tokens, verifier, state, owner) is logged by name only.
var shownParams = []string{"grant_type", "response_type", "code_challenge_method", "scope", "resource", "redirect_uri"}

// TraceAttrs describes an OAuth or MCP request for the connection trial, so that
// a rejected request shows which condition it missed. It never returns a secret.
func TraceAttrs(r *http.Request) []any {
	attrs := []any{"ua", r.UserAgent(), "auth", r.Header.Get("Authorization") != ""}
	params := r.URL.Query()
	if strings.HasPrefix(r.URL.Path, "/oauth/") && r.Method == http.MethodPost && r.Body != nil {
		// The handlers refuse more than 8192 bytes, so one more byte is enough
		// to keep that refusal working after the body is put back.
		raw, err := io.ReadAll(io.LimitReader(r.Body, 8193))
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err != nil {
			return append(attrs, "body_error", true)
		}
		if r.URL.Path == "/oauth/register" {
			return append(attrs, registration(raw)...)
		}
		if form, err := url.ParseQuery(string(raw)); err == nil {
			for k, v := range form {
				params[k] = append(params[k], v...)
			}
		}
	}
	var names []string
	for k := range params {
		names = append(names, k)
	}
	slices.Sort(names)
	attrs = append(attrs, "params", names)
	for _, k := range shownParams {
		if params.Has(k) {
			attrs = append(attrs, k, params.Get(k))
		}
	}
	return attrs
}

func registration(raw []byte) []any {
	var in map[string]json.RawMessage
	if json.Unmarshal(raw, &in) != nil {
		return []any{"registration", "not a JSON object"}
	}
	attrs := []any{}
	for _, k := range []string{"client_name", "redirect_uris", "token_endpoint_auth_method", "grant_types", "response_types", "scope"} {
		if v, ok := in[k]; ok {
			attrs = append(attrs, k, string(v))
		}
	}
	return attrs
}

// Trace logs the attributes of r together with the answered status.
func Trace(path, method string, status int, attrs []any) {
	slog.Info("mcp trial", append([]any{"method", method, "path", path, "status", status}, attrs...)...)
}
