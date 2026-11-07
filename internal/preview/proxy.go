package preview

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Proxy routes /<name>/... to the preview server registered under that name.
type Proxy struct {
	Registry Registry
}

// The pages are mostly opened from a phone, so each preview is a whole-width
// tap target and long worktree paths wrap instead of widening the page.
var pageTmpl = template.Must(template.New("page").Parse(`<!doctype html>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{.Title}}</title>
<style>
body { font-family: system-ui, sans-serif; max-width: 40rem; margin: 0 auto; padding: 1rem; line-height: 1.4 }
h1 { font-size: 1.4rem }
code { overflow-wrap: anywhere }
ul { list-style: none; padding: 0; margin: 0 }
li { margin: 0 0 .75rem }
.card { display: block; padding: .75rem 1rem; border: 1px solid #8884; border-radius: .5rem; color: inherit; text-decoration: none }
.name { font-weight: 600; font-size: 1.1rem }
.state { font-size: .85rem; padding: .1rem .5rem; border-radius: 1rem; margin-left: .5rem; background: #8882 }
.running { background: #2a73; }
.path { display: block; margin-top: .25rem; font-size: .85rem; opacity: .75 }
</style>
<h1>{{.Title}}</h1>
{{if eq .Kind "unknown"}}<p>No preview named <code>{{.Name}}</code> is registered.</p>
<p><a href="/">All previews</a></p>
{{else if eq .Kind "stopped"}}<p>The preview server for <code>{{.Label}}</code> is not running.</p>
<p>Run <code>make preview</code> in <code>{{.Worktree}}</code> to start it again.</p>
<p><a href="/">All previews</a></p>
{{else}}{{if .Rows}}<ul>
{{range .Rows}}<li><a class="card" href="/{{.Name}}/"><span class="name">{{if .Task}}<span class="task">{{.Task}}</span> · {{end}}{{.Name}}</span><span class="state {{.State}}">{{.State}}</span><code class="path">{{.Worktree}}</code></a></li>
{{end}}</ul>
{{else}}<p>No previews are registered.</p>
{{end}}{{end}}
`))

type pageRow struct{ Name, Task, State, Worktree string }

type pageData struct {
	Title, Kind, Name, Label, Worktree string
	Rows                               []pageRow
}

func renderPage(w http.ResponseWriter, status int, d pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = pageTmpl.Execute(w, d)
}

// allowedHost reports whether the request's Host is loopback or the host of
// the configured public origin. The proxy rewrites Host to loopback before
// forwarding, which disarms each preview's own DNS rebinding check, so the
// proxy has to check the original Host itself.
func (p *Proxy) allowedHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	if o := Origin(p.Registry); o != "" {
		if u, err := url.Parse(o); err == nil && u.Hostname() != "" {
			return host == strings.ToLower(u.Hostname())
		}
	}
	return false
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !p.allowedHost(r.Host) {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/")
	if rest == "" {
		p.listPage(w)
		return
	}
	name, _, hasSlash := strings.Cut(rest, "/")
	if !validName(name) {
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
	renderPage(w, http.StatusServiceUnavailable, pageData{Title: "Preview stopped", Kind: "stopped", Name: e.Name, Label: e.Label(), Worktree: e.Worktree})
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
		rows = append(rows, pageRow{Name: e.Name, Task: e.Task, State: state, Worktree: e.Worktree})
	}
	renderPage(w, http.StatusOK, pageData{Title: "fuda previews", Kind: "list", Rows: rows})
}

// worktreeGone reports whether path is no longer a git worktree. It checks
// .git rather than the directory itself because tools may write into the old
// path after the worktree is removed (a session-end hook logging under its
// cwd recreates the directory), and such a leftover must not keep a preview
// alive. Errors other than not-exist count as present, to never delete on a
// transient failure.
func worktreeGone(path string) bool {
	_, err := os.Stat(filepath.Join(path, ".git"))
	return errors.Is(err, os.ErrNotExist)
}

// sweepGrace is how long after its last write an entry is exempt from the
// sweep. Start rewrites the entry as soon as it takes a name over, so a
// takeover in progress always looks recent. It is well above Start's health
// wait so a slow start is still covered.
const sweepGrace = 2 * time.Minute

// Sweep removes previews whose worktree no longer exists, stopping their
// server first. It returns the removed names.
func (p *Proxy) Sweep() []string {
	entries, err := p.Registry.List()
	if err != nil {
		slog.Warn("sweep: list previews", "err", err)
		return nil
	}
	var removed []string
	for _, e := range entries {
		if p.sweepEntry(e) {
			removed = append(removed, e.Name)
		}
	}
	return removed
}

// sweepEntry removes e if its worktree is gone and it has not been touched
// since the sweep read it. It reports whether the preview was removed.
func (p *Proxy) sweepEntry(e Entry) bool {
	if !worktreeGone(e.Worktree) {
		return false
	}
	if mt, err := p.Registry.ModTime(e.Name); err != nil || time.Since(mt) < sweepGrace {
		return false
	}
	// Running() (not just Alive) because the recorded pid may have been
	// recycled by an unrelated process since the preview died.
	if e.Running() {
		if err := Stop(e.PID, 5*time.Second); err != nil {
			slog.Warn("sweep: stop preview", "name", e.Name, "err", err)
		}
	}
	// Stopping can take seconds, and Start may have taken the name over in
	// the meantime. Delete only the entry that was judged gone.
	if cur, err := p.Registry.Load(e.Name); err != nil || cur.Worktree != e.Worktree || cur.PID != e.PID || !cur.StartedAt.Equal(e.StartedAt) {
		return false
	}
	if err := p.Registry.Remove(e.Name); err != nil {
		slog.Warn("sweep: remove preview", "name", e.Name, "err", err)
		return false
	}
	slog.Info("sweep: removed preview of deleted worktree", "name", e.Name, "worktree", e.Worktree)
	return true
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
