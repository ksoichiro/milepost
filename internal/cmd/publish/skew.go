package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/updater/release"
)

// firstProtocol is the runner protocol of the first build that was published.
// There is none of an older protocol.
const firstProtocol = 4

// withManifest returns the commits of the history that have a manifest in the
// release, oldest first.
func withManifest(names, history []string) []string {
	var commits []string
	for _, commit := range slices.Backward(history) {
		if slices.Contains(names, release.ManifestName(commit)) {
			commits = append(commits, commit)
		}
	}
	return commits
}

// generations returns the last build of the protocol before the given one and
// the first build of the protocol itself, nil for one that is not there. The
// protocol only grows, so the two are neighbors, and a binary search needs a
// few manifests instead of all.
func (p publisher) generations(ctx context.Context, commits []string, protocol int) (previous, first *release.Manifest, err error) {
	low, high := 0, len(commits)
	for low < high {
		mid := (low + high) / 2
		m, err := p.open(ctx, commits[mid])
		if err != nil {
			return nil, nil, err
		}
		if m.Protocol >= protocol {
			first, high = &m, mid
		} else {
			previous, low = &m, mid+1
		}
	}
	if previous != nil && previous.Protocol != protocol-1 {
		previous = nil
	}
	if first != nil && first.Protocol != protocol {
		first = nil
	}
	return previous, first, nil
}

func (p publisher) open(ctx context.Context, commit string) (release.Manifest, error) {
	raw, sig, err := p.manifest(ctx, commit)
	if err != nil {
		return release.Manifest{}, fmt.Errorf("manifest of %s: %w", commit, err)
	}
	m, err := release.OpenCommit(raw, sig, p.public, commit)
	if err != nil {
		return release.Manifest{}, fmt.Errorf("manifest of %s: %w", commit, err)
	}
	return m, nil
}

// skewBuilds returns the builds to run as a runner against a server of the
// given protocol. A build that cannot exist is skipped with a line in the log.
// One that should be there and is not is an error, or the job would pass
// without having tested anything.
func (p publisher) skewBuilds(ctx context.Context, protocol int, history []string) ([]release.Manifest, error) {
	names, err := p.store.list(ctx)
	if err != nil {
		return nil, err
	}
	commits := withManifest(names, history)
	if len(commits) == 0 {
		return nil, errors.New("the release has no build of this history")
	}
	raw, sig, err := p.manifest(ctx, release.Latest)
	if err != nil {
		return nil, fmt.Errorf("manifest of %s: %w", release.Latest, err)
	}
	latest, err := release.Open(raw, sig, p.public)
	if err != nil {
		return nil, fmt.Errorf("manifest of %s: %w", release.Latest, err)
	}
	if slices.Contains(history, latest.Commit) && !slices.Contains(commits, latest.Commit) {
		return nil, fmt.Errorf("the newest build, %s, is not in the release", latest.Commit)
	}

	previous, first, err := p.generations(ctx, commits, protocol)
	if err != nil {
		return nil, err
	}
	var builds []release.Manifest
	switch {
	case previous != nil:
		builds = append(builds, *previous)
	case protocol-1 < firstProtocol:
		p.logf("skip protocol %d: no build of it was ever published", protocol-1)
	default:
		return nil, fmt.Errorf("the release has no build of protocol %d: it was removed, or the protocol was raised by more than one since the last build", protocol-1)
	}
	if first != nil {
		builds = append(builds, *first)
	} else {
		// Only after a raise: the newest build is there, and it is older.
		p.logf("skip protocol %d: no build of it is published yet", protocol)
	}
	return builds, nil
}

// skew downloads the builds into one directory each below out.
func (p publisher) skew(ctx context.Context, base, server, out string) error {
	server, err := filepath.Abs(server)
	if err != nil {
		return err
	}
	text, err := output(ctx, server, "version", "--json")
	if err != nil {
		return err
	}
	var info struct{ Protocol int }
	if err := json.Unmarshal([]byte(text), &info); err != nil {
		return fmt.Errorf("read the version of the server: %w", err)
	}
	history, err := firstParents(ctx)
	if err != nil {
		return err
	}
	builds, err := p.skewBuilds(ctx, info.Protocol, history)
	if err != nil {
		return err
	}
	for _, m := range builds {
		dir := filepath.Join(out, fmt.Sprintf("protocol-%d-%s", m.Protocol, m.Commit[:12]))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := check(ctx, base, m.Commit, dir, p.public, p.log); err != nil {
			return err
		}
	}
	return nil
}

// retry runs f up to three times. A publish job at the same moment replaces
// `latest` and removes old builds, so a file of the list can be gone.
func retry(log io.Writer, wait time.Duration, f func() error) error {
	for attempt := 1; ; attempt++ {
		err := f()
		if err == nil || attempt == 3 {
			return err
		}
		_, _ = fmt.Fprintf(log, "try again: %v\n", err)
		time.Sleep(wait)
	}
}

// firstParents is the first-parent history of the checkout, newest first.
func firstParents(ctx context.Context) ([]string, error) {
	shallow, err := output(ctx, "git", "rev-parse", "--is-shallow-repository")
	if err != nil {
		return nil, err
	}
	if shallow != "false" {
		return nil, errors.New("the checkout is shallow, so its commits cannot be counted (fetch-depth: 0)")
	}
	list, err := output(ctx, "git", "rev-list", "--first-parent", "HEAD")
	return strings.Fields(list), err
}
