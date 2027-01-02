// Package server exposes the store over HTTP with a Huma-generated OpenAPI spec.
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/client"
	milepostmcp "github.com/ksoichiro/milepost/internal/mcp"
	"github.com/ksoichiro/milepost/internal/mcpoauth"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/prwatch"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/store"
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
	// Commit is the full commit of this build, which the runners follow. It is
	// empty for a local build, since no other machine can get that one.
	Commit string
	// Token, when non-empty, is required as a bearer token on /api/ and /mcp.
	Token string
	// Static, when non-nil, is served at / with an SPA fallback to index.html.
	Static fs.FS
	// BackupDir is where POST /api/v1/data/backup writes database copies. The
	// caller sets it (the server command uses <DataDir>/backups) because New does
	// not know the database path. When empty, the backup endpoint returns 500.
	BackupDir string
	// PruneBackups, when set, runs after each successful backup to apply the
	// retention policy. Its error is logged and never fails the backup.
	PruneBackups func() error
	// Updater describes the update of this server; nil turns the update API off.
	Updater *UpdaterOptions
	// MCPActor is the actor recorded for Streamable HTTP MCP sessions that send
	// no X-Milepost-Actor header. Defaults to "agent".
	MCPActor string
	// MCPAllowRemote turns off the MCP SDK's DNS rebinding protection, which
	// rejects /mcp requests on a loopback listener whose Host header is not
	// loopback. A reverse proxy such as Tailscale Serve forwards the public
	// host name, so remote MCP clients need this. Pair it with Token.
	MCPAllowRemote bool
	// MCPOAuth adds a separate grant-scoped protocol surface when configured.
	MCPOAuth *mcpoauth.Server
	// Refine runs claude to refine tasks. When nil the refine endpoints answer
	// 503, so callers that never refine (most tests) need no manager.
	Refine *refine.Manager
	// Agent runs agent sessions. When nil the agent endpoints answer 503.
	Agent *agent.Manager
	// AgentReason, when set, says why agent sessions cannot be started (claude
	// or git not found). Sessions already running keep working.
	AgentReason string
	// AgentReasonFunc, when set, replaces AgentReason with a reason that can
	// change while the server runs (a re-detection finds claude).
	AgentReasonFunc func() string
	// Binaries reports and re-detects the claude and codex binaries. When nil
	// the binaries endpoints answer 503.
	Binaries BinaryDetector
	// UsageProbe reads the current plan usage of a backend from its CLI. When
	// nil the usage refresh endpoint answers 503.
	UsageProbe func(ctx context.Context, backend string) (json.RawMessage, error)
	// AgentStub means agent sessions run the stub claude, so the agent
	// endpoints work without a server token (previews, e2e).
	AgentStub bool
	// PRWatch checks recorded pull requests on GitHub. When nil, recording a
	// pull request checks nothing and refresh returns the task unchanged.
	PRWatch *prwatch.Watcher
	// PushPublicKey is the VAPID public key the browser subscribes with. Only
	// the public half is passed in so the server package never sees the private
	// key. When empty, GET /api/v1/push/public-key answers 503.
	PushPublicKey string
	// PushMessage queues a notification for every subscribed browser and reports
	// whether it was taken. When nil, POST /api/v1/push/notifications answers 503.
	PushMessage func(model.PushMessage) bool
	// AutoStart is the agent auto start scheduler. When nil, settings report
	// the auto start status as off.
	AutoStart AutoStartScheduler
	// BasePath is the normalized URL prefix (leading and trailing "/") the server
	// is mounted under, for a proxy that forwards /<name>/ unchanged. Empty or "/"
	// means the root.
	BasePath string
	// InstanceLabel names this server in the web UI. Consumed by the index page.
	InstanceLabel string
	// TaskImages stores the images attached to task descriptions and comments.
	// When nil, the image endpoints answer 503 and writes that name images fail.
	TaskImages *images.Store
	// SpoolDir is where data export and import keep their temporary files, each
	// as large as the snapshot. When empty, the directory of the system is used.
	SpoolDir string
	// Repos creates and clones project repositories. When nil, Create
	// repository answers 503.
	Repos RepoCreator
	// RepoReader reads the projects' checkouts; nil means runner.Local{}.
	RepoReader runner.RepoReader
	// RunnerLogDir holds the run logs runners send. When empty, they get 503.
	RunnerLogDir string
	// SessionFiles is how long a runner keeps the files of an agent session
	// that no longer runs there. Zero leaves them.
	SessionFiles time.Duration
	// TaskImageGrace is how long an image that nothing owns is kept before a
	// sweep removes it. Zero means one hour; tests shorten it.
	TaskImageGrace time.Duration
}

// AutoStartScheduler is what the settings endpoints need from the agent auto
// start scheduler.
type AutoStartScheduler interface {
	Status(ctx context.Context) (model.AutoStartStatus, error)
	Wake()
}

// BinaryDetector finds the claude and codex binaries of the machine that runs
// them. binaries.Detector is the Local Runner's implementation.
type BinaryDetector interface {
	// Snapshot returns what the last detection found.
	Snapshot() []binaries.Info
	// Detect looks again, and later runs and sessions use what it finds.
	Detect(ctx context.Context) []binaries.Info
}

// RepoCreator makes a project's checkout with git init or git clone and sets
// its repo_path. repos.Manager is the Local Runner's implementation.
type RepoCreator interface {
	Create(ctx context.Context, st *store.Store, actor, prefix, cloneURL string) (*model.Project, error)
}

type server struct {
	st           *store.Store
	backupDir    string
	pruneBackups func() error
	refine       *refine.Manager
	agent        *agent.Manager
	agentStub    bool
	prwatch      *prwatch.Watcher
	// pushPublicKey is Options.PushPublicKey.
	pushPublicKey string
	// pushMessage is Options.PushMessage.
	pushMessage func(model.PushMessage) bool
	// agentReason is Options.AgentReason.
	agentReason     string
	agentReasonFunc func() string
	binaries        BinaryDetector
	usageProbe      func(ctx context.Context, backend string) (json.RawMessage, error)
	usageProbeMu    sync.Mutex // one CLI run at a time: each one spends a little usage
	hasToken        bool
	autoStart       AutoStartScheduler
	taskImages      *images.Store
	spoolDir        string
	repos           RepoCreator
	repoReader      runner.RepoReader
	imageGrace      time.Duration
	version         string
	updates         *updates
}

// New builds the HTTP handler: logging, optional token auth, then the API.
func New(st *store.Store, opts Options) http.Handler {
	// r is the API router. It has no auth middleware so the MCP tools can call
	// it in process; root wraps it, plus the /mcp mount, in logging and auth.
	r := chi.NewRouter()
	// Event lists are megabytes of JSON on a phone. Compress's default type list
	// leaves text/event-stream alone, so the SSE stream keeps flushing per frame.
	// chi requires middlewares before routes.
	r.Use(middleware.Compress(5))
	// The agent id is unverified and only narrows what a request may do; see
	// store.WithAgentSession.
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if id := req.Header.Get("X-Milepost-Agent"); id != "" {
				req = req.WithContext(store.WithAgentSession(req.Context(), id))
			}
			next.ServeHTTP(w, req)
		})
	})

	if opts.RepoReader == nil {
		opts.RepoReader = runner.Local{}
	}
	registerAPI(r, st, opts)

	defaultActor := opts.MCPActor
	if defaultActor == "" {
		defaultActor = "agent"
	}
	// Tool calls may carry the context of the /mcp request, including its chi
	// route context. Reusing that would make r route on stale state, so drop it.
	inProcess := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, nil)))
	})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(req *http.Request) *mcp.Server {
		actor := req.Header.Get("X-Milepost-Actor")
		if actor == "" {
			actor = defaultActor
		}
		return milepostmcp.NewServer(client.NewInProcess(inProcess, actor), opts.Version)
	}, &mcp.StreamableHTTPOptions{
		DisableLocalhostProtection: opts.MCPAllowRemote,
		// Clients that vanish without DELETE would otherwise keep sessions forever.
		SessionTimeout: time.Hour,
	})
	root := chi.NewRouter()
	root.Use(logRequests)
	legacy := tokenAuth(opts.Token)(mcpHandler)
	mounted := legacy
	if opts.MCPOAuth != nil && opts.Token != "" && opts.MCPAllowRemote {
		root.Use(traceMCPTrial)
		opts.MCPOAuth.Mount(root)
		scoped := milepostmcp.NewScopedServer(opts.Version, opts.RepoReader)
		protected := opts.MCPOAuth.Protect(mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
			return scoped
		}, &mcp.StreamableHTTPOptions{DisableLocalhostProtection: true, SessionTimeout: time.Hour}))
		mounted = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+opts.Token)) == 1 {
				legacy.ServeHTTP(w, r)
			} else {
				protected.ServeHTTP(w, r)
			}
		})
	}
	root.Handle(mcpPrefix, mounted)
	root.Handle(mcpPrefix+"/*", legacy)
	root.Handle("/*", apiAuth(st, opts.Token, r))

	r.NotFound(notFoundHandler(opts.Static, opts))
	if opts.Static == nil {
		r.Get("/", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("milepost API server. See /api/docs for the API documentation.\n"))
		})
	}
	if base := strings.TrimSuffix(opts.BasePath, "/"); base != "" {
		return withBasePath(base, root)
	}
	return root
}

// withBasePath serves next only under base (no trailing slash). Routes inside
// stay prefix-free, so the same handlers work at the root and under a prefix.
func withBasePath(base string, next http.Handler) http.Handler {
	stripped := http.StripPrefix(base, next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == base:
			target := base + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			// 308 rather than 301 so a non-GET request keeps its method and body.
			http.Redirect(w, r, target, http.StatusPermanentRedirect)
		case strings.HasPrefix(r.URL.Path, base+"/"):
			stripped.ServeHTTP(w, r)
		default:
			writeProblem(w, http.StatusNotFound, "Not Found", "no such route")
		}
	})
}

// registerAPI mounts every Huma operation on r. It is shared with OpenAPIJSON,
// which passes a nil store, so registration must never touch the store.
func registerAPI(r chi.Router, st *store.Store, opts Options) huma.API {
	cfg := huma.DefaultConfig("milepost", opts.Version)
	cfg.OpenAPIPath = "/api/openapi" // Huma appends .json/.yaml
	cfg.DocsPath = "/api/docs"
	if base := strings.TrimSuffix(opts.BasePath, "/"); base != "" {
		// The docs page builds the spec URL from the server URL. Routes stay
		// registered prefix-free, so this only affects generated links.
		cfg.Servers = []*huma.Server{{URL: base}}
	}
	api := humachi.New(r, cfg)

	s := &server{st: st, backupDir: opts.BackupDir, pruneBackups: opts.PruneBackups, refine: opts.Refine,
		agent: opts.Agent, agentStub: opts.AgentStub, agentReason: opts.AgentReason, agentReasonFunc: opts.AgentReasonFunc, binaries: opts.Binaries, usageProbe: opts.UsageProbe, prwatch: opts.PRWatch, pushPublicKey: opts.PushPublicKey, pushMessage: opts.PushMessage, hasToken: opts.Token != "", autoStart: opts.AutoStart,
		taskImages: opts.TaskImages, spoolDir: opts.SpoolDir, imageGrace: opts.TaskImageGrace, repos: opts.Repos, repoReader: opts.RepoReader,
		version: opts.Version, updates: newUpdates(opts.Updater)}
	s.registerData(api, opts.Version)
	s.registerProjects(api)
	s.registerProjectLaunch(api)
	s.registerTasks(api)
	s.registerTaskImages(api)
	s.registerMilestones(api)
	s.registerLabels(api)
	s.registerSchedules(api)
	s.registerWorkKinds(api)
	s.registerSavedFilters(api)
	s.registerList(api)
	s.registerRefine(api)
	s.registerRefineAnalysis(api)
	s.registerRelationScan(api)
	s.registerAISearch(api)
	s.registerInboxSort(api)
	s.registerSettings(api)
	s.registerBinaries(api)
	s.registerAutoStartOverride(api)
	s.registerPush(api)
	s.registerAgentHost(api)
	s.registerAgent(api)
	s.registerAgentStream(r)
	s.registerUpdater(api)
	s.registerRunner(api, opts.RunnerLogDir, opts.SessionFiles, opts.Commit)
	s.registerRunners(api)
	return api
}

// actorFrom returns the actor named by the X-Milepost-Actor header value.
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

// Flush lets streamed responses (MCP SSE) reach the client through the wrapper.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// bodyWatch remembers whether the connection ended before the request body did.
type bodyWatch struct {
	io.ReadCloser
	cut atomic.Bool
}

func (b *bodyWatch) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	// Only these errors mean a lost client. Others, such as reading a closed
	// body, can be a fault of the server.
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) {
		b.cut.Store(true)
	}
	return n, err
}

// logRequests logs at debug level so tests and quiet runs stay silent;
// server errors are logged at error level, except as noted below.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		body := &bodyWatch{ReadCloser: r.Body}
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = body
		}
		next.ServeHTTP(sw, r)
		level := slog.LevelDebug
		if sw.status >= 500 {
			level = slog.LevelError
		}
		// 503 is how refine reports a missing claude binary: an operator
		// condition, not a server fault, so it must not look like one.
		if sw.status == http.StatusServiceUnavailable {
			level = slog.LevelWarn
		}
		// Huma answers 500 when it cannot read the body. A client that went away
		// while sending it, as a runner that drops a waiting claim does, is not a
		// server fault. The request context cannot tell: net/http cancels it for a
		// lost connection only after the body was read.
		if sw.status == http.StatusInternalServerError && body.cut.Load() {
			level = slog.LevelDebug
		}
		slog.Log(r.Context(), level, "request",
			"method", r.Method, "path", r.URL.Path, "status", sw.status, "duration", time.Since(start))
	})
}

// traceMCPTrial logs what a remote MCP client sends, without its credentials.
func traceMCPTrial(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p != mcpPrefix && !strings.HasPrefix(p, "/oauth/") && !strings.HasPrefix(p, "/.well-known/") {
			next.ServeHTTP(w, r)
			return
		}
		attrs := mcpoauth.TraceAttrs(r)
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		mcpoauth.Trace(p, r.Method, sw.status, attrs)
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
			if protected && p != healthPath && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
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
