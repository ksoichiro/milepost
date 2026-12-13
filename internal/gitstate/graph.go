package gitstate

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// Grapher reads the commit graph of the local branches. The store looks for
// it on its Evaluator, like Lister.
type Grapher interface {
	Graph(ctx context.Context, repoPath string, limit int) GraphResult
}

// GraphResult is what Graph found. Error is a note, not a failure.
type GraphResult struct {
	// Commits are newest first in topological order.
	Commits []model.GraphCommit
	// Truncated tells that older commits exist behind the last one.
	Truncated bool
	// Main is the repository's main branch, "" when it cannot be told.
	Main string
	// Refs are all local branches, main included. Merge and Base are unset.
	Refs []Branch
	// WebURL is the web address of origin, "" when there is none.
	WebURL string
	// Tags are all tags of the repository, pointing at commits.
	Tags  []model.GraphTag
	Error string
}

var _ Grapher = Git{}

// Graph never fails: a git problem is reported in GraphResult.Error. It reads
// limit commits with one git log, so the cost does not grow with the number
// of branches.
func (g Git) Graph(ctx context.Context, repoPath string, limit int) GraphResult {
	var res GraphResult
	if repoPath == "" {
		res.Error = "project has no repo_path"
		return res
	}
	refs, err := g.refs(ctx, repoPath)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	// Best effort: without it no ref is treated as main.
	res.Main, _ = g.MainBranch(ctx, repoPath)
	trees, err := g.worktrees(ctx, repoPath)
	if err != nil {
		res.Error = err.Error()
	}
	for _, r := range refs {
		res.Refs = append(res.Refs, Branch{Name: r.name, Tip: r.tip, Subject: r.subject, CommittedAt: r.at, Worktree: trees[r.name]})
	}
	tags, err := g.tags(ctx, repoPath)
	if err != nil {
		res.Error = err.Error()
	}
	res.Tags = tags
	// A missing origin exits non-zero: no link, not a problem.
	if out, code, err := g.run(ctx, repoPath, "remote", "get-url", "origin"); err == nil && code == 0 {
		res.WebURL = webURL(strings.TrimSpace(out))
	}
	// One commit more than asked tells whether older history exists.
	out, code, err := g.run(ctx, repoPath, "log", "--branches", "--topo-order",
		"-n", strconv.Itoa(limit+1), "--format=%H%x1f%P%x1f%ct%x1f%s")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if code != 0 {
		res.Error = errGit("log", code).Error()
		return res
	}
	res.Commits = []model.GraphCommit{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\x1f", 4)
		if len(f) < 4 {
			continue
		}
		sec, _ := strconv.ParseInt(f[2], 10, 64)
		parents := strings.Fields(f[1])
		if parents == nil {
			parents = []string{}
		}
		res.Commits = append(res.Commits, model.GraphCommit{SHA: f[0], Parents: parents, Subject: f[3],
			CommittedAt: time.Unix(sec, 0).UTC()})
	}
	if len(res.Commits) > limit {
		res.Commits, res.Truncated = res.Commits[:limit], true
	}
	return res
}

// tags lists the tags with the commit each points at. For an annotated tag
// %(objectname) is the tag object and %(*objectname) the object behind it, so
// the latter wins when it is set.
func (g Git) tags(ctx context.Context, repo string) ([]model.GraphTag, error) {
	out, code, err := g.run(ctx, repo, "for-each-ref",
		"--format=%(refname)%09%(objectname)%09%(*objectname)", "refs/tags/")
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, errGit("for-each-ref", code)
	}
	tags := []model.GraphTag{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 3 {
			continue
		}
		sha := f[1]
		if f[2] != "" {
			sha = f[2]
		}
		tags = append(tags, model.GraphTag{Name: strings.TrimPrefix(f[0], "refs/tags/"), SHA: sha})
	}
	return tags, nil
}

// webURL turns a remote URL into the https address of the repository:
// git@host:o/r.git, ssh://git@host:22/o/r.git and https://user@host/o/r.git
// all become https://host/o/r. Local paths and file URLs have none.
func webURL(remote string) string {
	if host, path, ok := strings.Cut(remote, ":"); ok && !strings.Contains(remote, "://") {
		// scp-like syntax: [user@]host:path
		if _, h, found := strings.Cut(host, "@"); found {
			host = h
		}
		return joinWebURL(host, path)
	}
	u, err := url.Parse(remote)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "ssh" && u.Scheme != "git") {
		return ""
	}
	return joinWebURL(u.Hostname(), u.Path)
}

func joinWebURL(host, path string) string {
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || path == "" {
		return ""
	}
	return "https://" + host + "/" + path
}
