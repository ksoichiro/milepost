package gitstate

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MergedLister reads the merge commits of the main branch. The store looks
// for it on its Evaluator, like Grapher.
type MergedLister interface {
	Merged(ctx context.Context, repoPath string, since, until time.Time) MergedResult
}

// MergedCommit is one merge commit with the size of what it brought in.
type MergedCommit struct {
	SHA      string
	Subject  string
	MergedAt time.Time
	// Files are the changed paths against the first parent.
	Files     []string
	FileCount int
	Additions int
	Deletions int
}

// MergedResult is what Merged found. Error is a note, not a failure.
type MergedResult struct {
	// Commits are newest first.
	Commits []MergedCommit
	// WebURL is the web address of origin, "" when there is none.
	WebURL string
	Error  string
}

var _ MergedLister = Git{}

// shortstatRe picks the numbers out of " 3 files changed, 10 insertions(+),
// 2 deletions(-)". Git leaves out a zero part, so each is optional.
var shortstatRe = regexp.MustCompile(`(\d+) files? changed(?:, (\d+) insertions?\(\+\))?(?:, (\d+) deletions?\(-\))?`)

// Merged lists the merge commits on the first-parent line of the main branch
// whose committer date is within [since, until]. Single-parent commits
// (squash, rebase, fast-forward) are not merge commits and are not listed.
// It never fails: a git problem is reported in MergedResult.Error. The
// changed files and the size come from two git commands per commit, which is
// cheap because a day has few merges.
func (g Git) Merged(ctx context.Context, repoPath string, since, until time.Time) MergedResult {
	var res MergedResult
	if repoPath == "" {
		res.Error = "project has no repo_path"
		return res
	}
	main, err := g.MainBranch(ctx, repoPath)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	// A missing origin exits non-zero: no link, not a problem.
	if out, code, err := g.run(ctx, repoPath, "remote", "get-url", "origin"); err == nil && code == 0 {
		res.WebURL = webURL(strings.TrimSpace(out))
	}
	// RFC 3339 preserves the time zone and avoids git treating @0 as the current time.
	out, code, err := g.run(ctx, repoPath, "log", "--first-parent", "--merges",
		"--since="+since.UTC().Format(time.RFC3339), "--until="+until.UTC().Format(time.RFC3339),
		"--format=%H%x1f%ct%x1f%s", "refs/heads/"+main, "--")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if code != 0 {
		res.Error = errGit("log", code).Error()
		return res
	}
	res.Commits = []MergedCommit{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\x1f", 3)
		if len(f) < 3 {
			continue
		}
		sec, _ := strconv.ParseInt(f[1], 10, 64)
		c := MergedCommit{SHA: f[0], Subject: f[2], MergedAt: time.Unix(sec, 0).UTC(), Files: []string{}}
		if err := g.fillMergedDiff(ctx, repoPath, &c); err != nil {
			res.Error = err.Error()
		}
		res.Commits = append(res.Commits, c)
	}
	return res
}

// fillMergedDiff reads what the merge changed against its first parent.
func (g Git) fillMergedDiff(ctx context.Context, repo string, c *MergedCommit) error {
	rng := c.SHA + "^1.." + c.SHA
	out, code, err := g.run(ctx, repo, "diff", "--shortstat", rng)
	if err != nil {
		return err
	}
	if code != 0 {
		return errGit("diff", code)
	}
	if m := shortstatRe.FindStringSubmatch(out); m != nil {
		c.FileCount, _ = strconv.Atoi(m[1])
		c.Additions, _ = strconv.Atoi(m[2])
		c.Deletions, _ = strconv.Atoi(m[3])
	}
	// -z keeps unusual file names unquoted.
	out, code, err = g.run(ctx, repo, "diff", "--name-only", "-z", rng)
	if err != nil {
		return err
	}
	if code != 0 {
		return errGit("diff", code)
	}
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			c.Files = append(c.Files, p)
		}
	}
	return nil
}
