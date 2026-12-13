package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLegacyHeadersRenamesEachHeader(t *testing.T) {
	t.Parallel()
	for legacy, current := range legacyHeaderNames {
		t.Run(legacy, func(t *testing.T) {
			t.Parallel()
			cases := []struct {
				name string
				in   map[string]string
				want string
			}{
				{"legacy only", map[string]string{legacy: "old"}, "old"},
				{"current only", map[string]string{current: "new"}, "new"},
				{"both", map[string]string{legacy: "old", current: "new"}, "new"},
				{"neither", map[string]string{}, ""},
			}
			for _, tc := range cases {
				var got, gotLegacy string
				h := legacyHeaders(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					got = r.Header.Get(current)
					gotLegacy = r.Header.Get(legacy)
				}))
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				for k, v := range tc.in {
					req.Header.Set(k, v)
				}
				h.ServeHTTP(httptest.NewRecorder(), req)
				if got != tc.want {
					t.Errorf("%s: %s = %q, want %q", tc.name, current, got, tc.want)
				}
				if gotLegacy != "" {
					t.Errorf("%s: %s still set to %q", tc.name, legacy, gotLegacy)
				}
			}
		})
	}
}

func TestLegacyHeaderNamesCoverEveryHeader(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"X-Fuda-Actor":      "X-Milepost-Actor",
		"X-Fuda-Agent":      "X-Milepost-Agent",
		"X-Fuda-Host-Token": "X-Milepost-Host-Token",
	}
	if len(legacyHeaderNames) != len(want) {
		t.Fatalf("legacyHeaderNames = %v, want %v", legacyHeaderNames, want)
	}
	for k, v := range want {
		if legacyHeaderNames[k] != v {
			t.Errorf("legacyHeaderNames[%q] = %q, want %q", k, legacyHeaderNames[k], v)
		}
	}
}
