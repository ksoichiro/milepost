package mcpoauth_test

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/mcpoauth"
)

func TestTraceAttrsHideSecrets(t *testing.T) {
	t.Parallel()
	body := "grant_type=refresh_token&scope=tasks%3Aread&refresh_token=SECRET1&code=SECRET2&code_verifier=SECRET3&owner=SECRET4"
	r := httptest.NewRequest("POST", "/oauth/token?state=SECRET5", strings.NewReader(body))
	r.Header.Set("Content-Type", formType)
	r.Header.Set("Authorization", "Bearer SECRET6")
	got := fmt.Sprint(mcpoauth.TraceAttrs(r)...)
	if strings.Contains(got, "SECRET") {
		t.Fatalf("trace leaks a credential: %s", got)
	}
	for _, want := range []string{"refresh_token", "tasks:read", "code_verifier"} {
		if !strings.Contains(got, want) {
			t.Errorf("trace misses %q: %s", want, got)
		}
	}
	if rest, err := io.ReadAll(r.Body); err != nil || string(rest) != body {
		t.Errorf("handler no longer sees the body: %q, %v", rest, err)
	}

	r = httptest.NewRequest("POST", "/oauth/register", strings.NewReader(`{"redirect_uris":["https://a.example/cb"],"token_endpoint_auth_method":"none","software_statement":"SECRET7"}`))
	got = fmt.Sprint(mcpoauth.TraceAttrs(r)...)
	if strings.Contains(got, "SECRET") || !strings.Contains(got, "https://a.example/cb") {
		t.Errorf("unexpected registration trace: %s", got)
	}
}
