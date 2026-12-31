package cli

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// drainer stops an http.Server without waiting for connections that carry no
// request.
//
// Shutdown treats a connection that has sent nothing yet as busy until it is 5
// seconds old, as long as the whole limit of the server command. Proxies and
// browsers open such connections ahead of need, so one that was opened just
// before the stop made the server exit with "context deadline exceeded".
type drainer struct {
	srv *http.Server

	mu       sync.Mutex
	stopping bool
	unused   map[net.Conn]struct{}
	// active holds the requests being answered, to name those that hold up a stop.
	active map[*http.Request]time.Time
}

// newDrainer takes over the ConnState hook and wraps the handler of srv, so it
// has to run before srv serves.
func newDrainer(srv *http.Server) *drainer {
	d := &drainer{srv: srv, unused: map[net.Conn]struct{}{}, active: map[*http.Request]time.Time{}}
	srv.ConnState = d.connState
	next := srv.Handler
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.active[r] = time.Now()
		d.mu.Unlock()
		defer func() {
			d.mu.Lock()
			delete(d.active, r)
			d.mu.Unlock()
		}()
		next.ServeHTTP(w, r)
	})
	return d
}

func (d *drainer) connState(c net.Conn, s http.ConnState) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s != http.StateNew {
		delete(d.unused, c)
		return
	}
	if d.stopping {
		// Accepted just before the listener closed.
		_ = c.Close()
		return
	}
	d.unused[c] = struct{}{}
}

// shutdown lets the requests being answered finish, for limit at most. What is
// left then is logged and cut off: a client that holds on is no failure of the
// server.
func (d *drainer) shutdown(limit time.Duration) error {
	d.mu.Lock()
	d.stopping = true
	for c := range d.unused {
		_ = c.Close()
	}
	d.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	err := d.srv.Shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	d.mu.Lock()
	left := make([]string, 0, len(d.active))
	for r, since := range d.active {
		left = append(left, r.Method+" "+r.URL.Path+" ("+time.Since(since).Round(time.Millisecond).String()+")")
	}
	d.mu.Unlock()
	slog.Warn("cut off connections that were still open", "after", limit, "requests", left)
	return d.srv.Close()
}
