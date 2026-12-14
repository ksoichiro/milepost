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

// MergedSHALister reads only the SHAs of the merge commits, without the diff
// of each. The project list uses it to count unreviewed merges.
type MergedSHALister interface {
	MergedSHAs(ctx context.Context, repoPath string, since, until time.Time) ([]string, error)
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

var (
	_ MergedLister    = Git{}
	_ MergedSHALister = Git{}
)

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

// MergedSHAs lists the merge commits that Merged lists, newest first, and
// nothing else: it runs one git log and no diff.
func (g Git) MergedSHAs(ctx context.Context, repoPath string, since, until time.Time) ([]string, error) {
	if repoPath == "" {
		return nil, nil
	}
	main, err := g.MainBranch(ctx, repoPath)
	if err != nil {
		return nil, err
	}
	out, code, err := g.run(ctx, repoPath, "log", "--first-parent", "--merges",
		"--since="+since.UTC().Format(time.RFC3339), "--until="+until.UTC().Format(time.RFC3339),
		"--format=%H", "refs/heads/"+main, "--")
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, errGit("log", code)
	}
	var shas []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			shas = append(shas, line)
		}
	}
	return shas, nil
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

// MergeChecker confirms that a commit is a merge commit of the main branch,
// so that a review mark is only stored for something the merged list can
// show. The store looks for it on its Evaluator, like MergedLister.
type MergeChecker interface {
	MainMerge(ctx context.Context, repoPath, rev string) (string, error)
}

var _ MergeChecker = Git{}

// commitHexRe accepts a full or abbreviated object name and nothing else, so
// that a ref name or rev syntax ("main", "abc^1") cannot pick a commit.
var commitHexRe = regexp.MustCompile(`^[0-9a-f]{4,64}$`)

// MainMerge returns the full SHA of rev when it is a merge commit on the
// first-parent line of the main branch, the same commits Merged lists, and
// "" otherwise. A repository it cannot read is "" too: the commit cannot be
// confirmed. Only a failure to run git at all (a timeout, say) is an error.
func (g Git) MainMerge(ctx context.Context, repoPath, rev string) (string, error) {
	rev = strings.ToLower(rev)
	if repoPath == "" || !commitHexRe.MatchString(rev) {
		return "", nil
	}
	main, err := g.MainBranch(ctx, repoPath)
	if err != nil {
		return "", ctx.Err()
	}
	out, code, err := g.run(ctx, repoPath, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil || code != 0 {
		return "", err
	}
	sha := strings.TrimSpace(out)
	// --merges keeps the walk to the commits Merged could list. The history of
	// main is read in full, which is fast enough for the repositories milepost
	// tracks and bounded by the git timeout.
	out, code, err = g.run(ctx, repoPath, "rev-list", "--first-parent", "--merges", "refs/heads/"+main, "--")
	if err != nil || code != 0 {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if line == sha {
			return sha, nil
		}
	}
	return "", nil
}

// MergeReader reads one merge commit with what it changed, for the prevention
// task draft. The store looks for it on its Evaluator, like MergedLister.
type MergeReader interface {
	MergeCommit(ctx context.Context, repoPath, sha string) MergedResult
}

var _ MergeReader = Git{}

// MergeCommit reads the commit sha like Merged reads each of its commits.
// The result has one commit, or none and an Error note. It does not check
// that sha is a merge of main: callers confirm that with MainMerge first.
func (g Git) MergeCommit(ctx context.Context, repoPath, sha string) MergedResult {
	var res MergedResult
	if repoPath == "" {
		res.Error = "project has no repo_path"
		return res
	}
	if !commitHexRe.MatchString(sha) {
		res.Error = "not a commit name: " + sha
		return res
	}
	if out, code, err := g.run(ctx, repoPath, "remote", "get-url", "origin"); err == nil && code == 0 {
		res.WebURL = webURL(strings.TrimSpace(out))
	}
	out, code, err := g.run(ctx, repoPath, "log", "-1", "--format=%H%x1f%ct%x1f%s", sha+"^{commit}", "--")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	f := strings.SplitN(strings.TrimSpace(out), "\x1f", 3)
	if code != 0 || len(f) < 3 {
		res.Error = errGit("log", code).Error()
		return res
	}
	sec, _ := strconv.ParseInt(f[1], 10, 64)
	c := MergedCommit{SHA: f[0], Subject: f[2], MergedAt: time.Unix(sec, 0).UTC(), Files: []string{}}
	if err := g.fillMergedDiff(ctx, repoPath, &c); err != nil {
		res.Error = err.Error()
		return res
	}
	res.Commits = []MergedCommit{c}
	return res
}

// MergeDater reads the committer date of a commit, so that a link to one merge
// can open the day it belongs to. The store looks for it on its Evaluator,
// like MergedLister.
type MergeDater interface {
	CommitDate(ctx context.Context, repoPath, sha string) (time.Time, error)
}

var _ MergeDater = Git{}

// CommitDate returns the committer date of sha, the date Merged filters by.
// sha must be a full or abbreviated object name.
func (g Git) CommitDate(ctx context.Context, repoPath, sha string) (time.Time, error) {
	if repoPath == "" || !commitHexRe.MatchString(strings.ToLower(sha)) {
		return time.Time{}, errGit("show", -1)
	}
	out, code, err := g.run(ctx, repoPath, "show", "-s", "--format=%cI", strings.ToLower(sha)+"^{commit}", "--")
	if err != nil {
		return time.Time{}, err
	}
	if code != 0 {
		return time.Time{}, errGit("show", code)
	}
	return time.Parse(time.RFC3339, strings.TrimSpace(out))
}
