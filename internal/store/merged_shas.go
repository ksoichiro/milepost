package store

import (
	"context"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/gitstate"
)

const (
	// mergedSHAsTTL keeps the project list from reading the merges of every
	// project on each call. A new merge shows in the count this much later at
	// most. On a runner each read is a job, and a job is a row that stays for
	// runnerJobRetention.
	mergedSHAsTTL = time.Minute
	// mergedSHAsRetry is how long a failed read stands. It is shorter, because
	// the count is 0 until then, and long enough that a runner that does not
	// answer is not asked by every call.
	mergedSHAsRetry = 15 * time.Second
)

// placed is an evaluator that reads on another machine. The place tells two
// machines apart that have the repository at the same path.
type placed interface{ Place() string }

// mergedSHAsQuery is what the answer depends on. An entry for another query is
// not used, whatever its age.
type mergedSHAsQuery struct {
	remote      bool
	place, path string
	// since changes with the day, and with it the days that are counted.
	since int64
}

type mergedSHAsEntry struct {
	query mergedSHAsQuery
	// done is closed once shas and until are set.
	done chan struct{}
	shas []string
	// until is when the entry is too old to use.
	until time.Time
}

// mergedSHAsCache holds the merges the project list counts, one entry per
// project. It holds commits and not the count, so that a review mark shows in
// the count at once.
type mergedSHAsCache struct {
	mu      sync.Mutex
	entries map[string]*mergedSHAsEntry
	// now replaces time.Now in tests.
	now func() time.Time
}

func (c *mergedSHAsCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// get returns the merges of a project between since and until, nil when they
// cannot be read. Calls at the same time share one read.
func (c *mergedSHAsCache) get(ctx context.Context, projectID string, repo repository, l gitstate.MergedSHALister, since, until time.Time) []string {
	query := mergedSHAsQuery{remote: repo.remote, path: repo.path, since: since.Unix()}
	if p, ok := repo.git.(placed); ok {
		query.place = p.Place()
	}
	c.mu.Lock()
	entry := c.entries[projectID]
	if entry == nil || entry.query != query || entry.expired(c.clock()) {
		entry = &mergedSHAsEntry{query: query, done: make(chan struct{})}
		if c.entries == nil {
			c.entries = map[string]*mergedSHAsEntry{}
		}
		c.entries[projectID] = entry
		// The read goes on when this caller goes away (a page that reloads):
		// others may wait for it, and the next call can use it.
		go c.read(context.WithoutCancel(ctx), entry, repo, l, since, until)
	}
	c.mu.Unlock()
	select {
	case <-entry.done:
		return entry.shas
	case <-ctx.Done():
		return nil
	}
}

func (c *mergedSHAsCache) read(ctx context.Context, entry *mergedSHAsEntry, repo repository, l gitstate.MergedSHALister, since, until time.Time) {
	defer close(entry.done)
	ctx, cancel := context.WithTimeout(ctx, gitstate.ListDeadline)
	defer cancel()
	ctx, cancelSoon := repo.incidental(ctx)
	defer cancelSoon()
	shas, err := l.MergedSHAs(ctx, repo.path, since, until)
	ttl := mergedSHAsTTL
	if err != nil {
		shas, ttl = nil, mergedSHAsRetry
	}
	entry.shas, entry.until = shas, c.clock().Add(ttl)
}

// expired is false while the read is still going on.
func (e *mergedSHAsEntry) expired(now time.Time) bool {
	select {
	case <-e.done:
		return !now.Before(e.until)
	default:
		return false
	}
}
