package server

import "net/http"

// legacyHeaderNames maps request headers from before the rename to milepost
// onto their current names. Clients built before the rename (an installed
// plugin hook, a Chrome extension, a CLI binary) keep working until they are
// updated. This file is the only place that knows the old names: delete it,
// and its use in New, once every client sends the new ones.
var legacyHeaderNames = map[string]string{
	"X-Fuda-Actor":      "X-Milepost-Actor",
	"X-Fuda-Agent":      "X-Milepost-Agent",
	"X-Fuda-Host-Token": "X-Milepost-Host-Token",
}

// legacyHeaders copies each legacy header onto its current name when the
// current one is absent, so the current name wins when a request sends both,
// and drops the legacy one so nothing downstream reads it.
func legacyHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		for legacy, current := range legacyHeaderNames {
			v := req.Header.Get(legacy)
			if v == "" {
				continue
			}
			if req.Header.Get(current) == "" {
				req.Header.Set(current, v)
			}
			req.Header.Del(legacy)
		}
		next.ServeHTTP(w, req)
	})
}
