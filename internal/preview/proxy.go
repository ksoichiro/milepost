package preview

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// validName is the form Name produces. The request URL feeds the name into
// filesystem paths, so anything else must never reach the registry.
var validName = regexp.MustCompile(`^[a-z0-9-]+$`)

// Proxy routes /<name>/... to the preview server registered under that name.
type Proxy struct {
	Registry Registry
}

var pageTmpl = template.Must(template.New("page").Parse(`<!doctype html>
<meta charset="utf-8">
<title>{{.Title}}</title>
<body style="font-family: system-ui, sans-serif; max-width: 40rem; margin: 3rem auto; padding: 0 1rem">
<h1>{{.Title}}</h1>
{{if eq .Kind "unknown"}}<p>No preview named <code>{{.Name}}</code> is registered.</p>
<p><a href="/">All previews</a></p>
{{else if eq .Kind "stopped"}}<p>The preview server for <code>{{.Name}}</code> is not running.</p>
<p>Run <code>make preview</code> in <code>{{.Worktree}}</code> to start it again.</p>
<p><a href="/">All previews</a></p>
{{else}}{{if .Rows}}<ul>
{{range .Rows}}<li><a href="/{{.Name}}/">{{.Name}}</a> ({{.State}}) <code>{{.Worktree}}</code></li>
{{end}}</ul>
{{else}}<p>No previews are registered.</p>
{{end}}{{end}}
</body>
`))

type pageRow struct{ Name, State, Worktree string }

type pageData struct {
	Title, Kind, Name, Worktree string
	Rows                        []pageRow
}

func renderPage(w http.ResponseWriter, status int, d pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = pageTmpl.Execute(w, d)
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/")
	if rest == "" {
		p.listPage(w)
		return
	}
	name, _, hasSlash := strings.Cut(rest, "/")
	if !validName.MatchString(name) {
		renderPage(w, http.StatusNotFound, pageData{Title: "No preview", Kind: "unknown", Name: name})
		return
	}
	if !hasSlash {
		target := "/" + name + "/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
		return
	}
	e, err := p.Registry.Load(name)
	if err != nil {
		renderPage(w, http.StatusNotFound, pageData{Title: "No preview", Kind: "unknown", Name: name})
		return
	}
	if !e.Running() {
		stoppedPage(w, e)
		return
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			// SetURL also sets the outbound Host to loopback, which the
			// preview's MCP DNS rebinding check requires.
			pr.SetURL(&url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", e.Port)})
			pr.SetXForwarded()
		},
		// Flush immediately so streaming responses (MCP, SSE) are not held back.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			stoppedPage(w, e)
		},
	}
	rp.ServeHTTP(w, r)
}

func stoppedPage(w http.ResponseWriter, e Entry) {
	renderPage(w, http.StatusServiceUnavailable, pageData{Title: "Preview stopped", Kind: "stopped", Name: e.Name, Worktree: e.Worktree})
}

func (p *Proxy) listPage(w http.ResponseWriter) {
	entries, err := p.Registry.List()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	rows := make([]pageRow, 0, len(entries))
	for _, e := range entries {
		state := "stopped"
		if e.Running() {
			state = "running"
		}
		rows = append(rows, pageRow{Name: e.Name, State: state, Worktree: e.Worktree})
	}
	renderPage(w, http.StatusOK, pageData{Title: "fuda previews", Kind: "list", Rows: rows})
}

// Sweep removes previews whose worktree directory no longer exists, stopping
// their server first. It returns the removed names.
func (p *Proxy) Sweep() []string {
	entries, err := p.Registry.List()
	if err != nil {
		slog.Warn("sweep: list previews", "err", err)
		return nil
	}
	var removed []string
	for _, e := range entries {
		if _, err := os.Stat(e.Worktree); err == nil || !errors.Is(err, os.ErrNotExist) {
			continue
		}
		// Running() (not just Alive) because the recorded pid may have been
		// recycled by an unrelated process since the preview died.
		if e.Running() {
			if err := Stop(e.PID, 5*time.Second); err != nil {
				slog.Warn("sweep: stop preview", "name", e.Name, "err", err)
			}
		}
		if err := p.Registry.Remove(e.Name); err != nil {
			slog.Warn("sweep: remove preview", "name", e.Name, "err", err)
			continue
		}
		slog.Info("sweep: removed preview of deleted worktree", "name", e.Name, "worktree", e.Worktree)
		removed = append(removed, e.Name)
	}
	return removed
}

// RunSweeper sweeps once immediately and then every interval until ctx ends.
func (p *Proxy) RunSweeper(ctx context.Context, every time.Duration) {
	p.Sweep()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.Sweep()
		}
	}
}
