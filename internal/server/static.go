package server

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

func init() {
	// Registered explicitly because Go reads the system mime table, which may
	// lack .webmanifest (notably on macOS).
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

// staticHeaders sets cache headers: entry points must revalidate so a new
// deploy is picked up, while Vite's hashed assets can be cached forever.
func staticHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == "/", p == "/index.html", p == "/sw.js", p == "/registerSW.js", p == "/manifest.webmanifest":
			w.Header().Set("Cache-Control", "no-cache")
		case strings.HasPrefix(p, "/assets/"):
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		next.ServeHTTP(w, r)
	})
}

// notFoundHandler serves static files with an SPA fallback for non-API paths.
func notFoundHandler(static fs.FS) http.HandlerFunc {
	var files http.Handler
	if static != nil {
		files = staticHeaders(http.FileServerFS(static))
	}
	return func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if files == nil || strings.HasPrefix(p, apiPrefix) || strings.HasPrefix(p, mcpPrefix) {
			writeProblem(w, http.StatusNotFound, "Not Found", "no such route")
			return
		}
		name := strings.TrimPrefix(path.Clean(p), "/")
		if name == "" {
			name = "."
		}
		if f, err := static.Open(name); err == nil {
			_ = f.Close()
			files.ServeHTTP(w, r)
			return
		}
		// A missing file (an old build's hashed chunk, say) gets a real 404.
		// index.html with a 200 would make the import fail to parse instead,
		// and the page could not tell that a reload fixes it. App routes have
		// no extension in their last segment.
		if strings.HasPrefix(p, "/assets/") || path.Ext(path.Base(name)) != "" {
			writeProblem(w, http.StatusNotFound, "Not Found", "no such file")
			return
		}
		// Serving "/" gives the fallback the same no-cache header as index.html.
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		files.ServeHTTP(w, r2)
	}
}
