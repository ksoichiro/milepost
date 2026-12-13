package server

import (
	"bytes"
	"html"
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
		case p == "/", p == "/index.html", p == "/sw.js", p == "/push-sw.js", p == "/registerSW.js", p == "/manifest.webmanifest":
			w.Header().Set("Cache-Control", "no-cache")
		case strings.HasPrefix(p, "/assets/"):
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		next.ServeHTTP(w, r)
	})
}

// injectIndex adds the base URL, instance label and version right after the first
// <head> (or at the start when there is none). The page cannot learn them from
// its own URL because app routes are arbitrarily deep, and a <base> tag lets
// the relative asset URLs keep working under a prefix.
func injectIndex(index []byte, base, label, version string) []byte {
	tags := `<base href="` + html.EscapeString(base) + `"><meta name="milepost-base" content="` + html.EscapeString(base) + `">`
	if label != "" {
		tags += `<meta name="milepost-instance" content="` + html.EscapeString(label) + `">`
	}
	if version != "" {
		tags += `<meta name="milepost-version" content="` + html.EscapeString(version) + `">`
	}
	const head = "<head>"
	i := bytes.Index(index, []byte(head))
	if i < 0 {
		return append([]byte(tags), index...)
	}
	i += len(head)
	out := make([]byte, 0, len(index)+len(tags))
	out = append(out, index[:i]...)
	out = append(out, tags...)
	return append(out, index[i:]...)
}

// indexHandler serves the prepared index.html. It is read once because the
// embedded files never change while the server runs.
func indexHandler(index []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

// notFoundHandler serves static files with an SPA fallback for non-API paths.
// Paths arrive with the base path already stripped.
func notFoundHandler(static fs.FS, opts Options) http.HandlerFunc {
	var files, index http.Handler
	if static != nil {
		files = staticHeaders(http.FileServerFS(static))
		if raw, err := fs.ReadFile(static, "index.html"); err == nil {
			base := opts.BasePath
			if base == "" {
				base = "/"
			}
			index = indexHandler(injectIndex(raw, base, opts.InstanceLabel, opts.Version))
		}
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
		if index != nil && (name == "." || name == "index.html") {
			index.ServeHTTP(w, r)
			return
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
		if index != nil {
			index.ServeHTTP(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		files.ServeHTTP(w, r2)
	}
}
