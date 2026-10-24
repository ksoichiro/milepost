// Package server exposes the store over HTTP with a Huma-generated OpenAPI spec.
package server

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/ksoichiro/fuda/internal/store"
)

const (
	apiPrefix    = "/api/"
	mcpPrefix    = "/mcp"
	healthPath   = "/api/v1/health"
	unknownActor = "unknown"
)

// Options configures New.
type Options struct {
	Version string
	// Token, when non-empty, is required as a bearer token on /api/ and /mcp.
	Token string
	// Static, when non-nil, is served at / with an SPA fallback to index.html.
	Static fs.FS
	// BackupDir is where POST /api/v1/data/backup writes database copies. The
	// caller sets it (the server command uses <DataDir>/backups) because New does
	// not know the database path. When empty, the backup endpoint returns 500.
	BackupDir string
}

type server struct {
	st        *store.Store
	backupDir string
}

// New builds the HTTP handler: logging, optional token auth, then the API.
func New(st *store.Store, opts Options) http.Handler {
	r := chi.NewRouter()
	r.Use(logRequests)
	r.Use(tokenAuth(opts.Token))

	cfg := huma.DefaultConfig("fuda", opts.Version)
	cfg.OpenAPIPath = "/api/openapi" // Huma appends .json/.yaml
	cfg.DocsPath = "/api/docs"
	api := humachi.New(r, cfg)

	s := &server{st: st, backupDir: opts.BackupDir}
	s.registerData(api, opts.Version)
	s.registerProjects(api)
	s.registerTasks(api)
	s.registerMilestones(api)
	s.registerList(api)

	r.NotFound(notFoundHandler(opts.Static))
	if opts.Static == nil {
		r.Get("/", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("fuda API server. See /api/docs for the API documentation.\n"))
		})
	}
	return r
}

// actorFrom returns the actor named by the X-Fuda-Actor header value.
func actorFrom(header string) string {
	if header == "" {
		return unknownActor
	}
	return header
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logRequests logs at debug level so tests and quiet runs stay silent;
// server errors are always logged at error level.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		level := slog.LevelDebug
		if sw.status >= 500 {
			level = slog.LevelError
		}
		slog.Log(r.Context(), level, "request",
			"method", r.Method, "path", r.URL.Path, "status", sw.status, "duration", time.Since(start))
	})
}

// tokenAuth enforces the static bearer token on /api/ and /mcp, except health.
func tokenAuth(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if token == "" {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.Path
			protected := strings.HasPrefix(p, apiPrefix) || p == mcpPrefix || strings.HasPrefix(p, mcpPrefix+"/")
			if protected && p != healthPath && r.Header.Get("Authorization") != "Bearer "+token {
				writeProblem(w, http.StatusUnauthorized, "Unauthorized", "missing or invalid bearer token")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func writeProblem(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"title": title, "status": status, "detail": detail})
}

// notFoundHandler serves static files with an SPA fallback for non-API paths.
func notFoundHandler(static fs.FS) http.HandlerFunc {
	var files http.Handler
	if static != nil {
		files = http.FileServerFS(static)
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
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		files.ServeHTTP(w, r2)
	}
}
