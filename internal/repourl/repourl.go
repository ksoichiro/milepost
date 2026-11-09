// Package repourl finds the GitHub web URL of a project's checkout from its
// origin remote, so the UI can turn a "#123" into a pull request link.
package repourl

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	gitTimeout = 3 * time.Second
	// cacheTTL keeps the project list from running git on every poll.
	cacheTTL = time.Minute
)

type entry struct {
	url string
	at  time.Time
}

var (
	mu    sync.Mutex
	cache = map[string]entry{}
)

// Origin returns the GitHub URL (https://github.com/<owner>/<repo>) of the
// origin remote of the checkout at path. It returns "" when path is empty, is
// not a git checkout, has no origin, or origin is not on github.com.
func Origin(ctx context.Context, path string) string {
	if path == "" {
		return ""
	}
	mu.Lock()
	e, ok := cache[path]
	mu.Unlock()
	if ok && time.Since(e.at) < cacheTTL {
		return e.url
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	// config --get reads the remote without touching the network.
	out, err := exec.CommandContext(ctx, "git", "-C", path, "config", "--get", "remote.origin.url").Output()
	url := ""
	if err == nil {
		url = Normalize(string(out))
	}
	// A canceled request says nothing about the checkout, so do not cache it.
	if ctx.Err() == nil {
		mu.Lock()
		cache[path] = entry{url: url, at: time.Now()}
		mu.Unlock()
	}
	return url
}

// Normalize maps an SSH or HTTPS remote URL on github.com to
// https://github.com/<owner>/<repo>. Anything else yields "".
func Normalize(remote string) string {
	s := strings.TrimSpace(remote)
	var rest string
	switch {
	case strings.HasPrefix(s, "git@github.com:"):
		rest = strings.TrimPrefix(s, "git@github.com:")
	case strings.HasPrefix(s, "https://"), strings.HasPrefix(s, "ssh://"):
		after := s[strings.Index(s, "://")+3:]
		// Drop credentials such as "git@" or "user:token@".
		if at := strings.LastIndex(strings.SplitN(after, "/", 2)[0], "@"); at >= 0 {
			after = after[at+1:]
		}
		host, path, found := strings.Cut(after, "/")
		if !found || host != "github.com" {
			return ""
		}
		rest = path
	default:
		return ""
	}
	rest = strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	owner, repo, found := strings.Cut(rest, "/")
	if !found || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return ""
	}
	return "https://github.com/" + owner + "/" + repo
}
