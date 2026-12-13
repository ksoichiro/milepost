package gitstate

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// ListDeadline bounds one List call, that is one page of branches.
const ListDeadline = 30 * time.Second

// Lister reads the branch structure of a repository. The store looks for it
// on its Evaluator, so a fake Evaluator that does not implement it still works.
type Lister interface {
	// List describes one page of the local branches except main, newest first.
	List(ctx context.Context, repoPath string, page ListPage) ListResult
	// Base reports where one branch was cut from, nil when it cannot tell.
	Base(ctx context.Context, repoPath, branch string) *model.BranchBase
}

// Position is where a page stopped: the last branch it returned.
type Position struct {
	At   time.Time
	Name string
}

// ListPage selects the branches List inspects. Each branch costs a few git
// commands, so only one page is judged per call. Limit <= 0 judges none and
// only reports Names.
type ListPage struct {
	// After continues behind a previous page; nil starts at the newest branch.
	After *Position
	Limit int
}

// ListResult is what List found. Error is a note, not a failure.
type ListResult struct {
	Branches []Branch
	// Names holds every local branch name, main included, whatever the page.
	Names map[string]bool
	// More tells that older branches follow the page.
	More  bool
	Error string
}

// Branch is one local branch.
type Branch struct {
	Name        string
	Tip         string
	Subject     string
	CommittedAt time.Time
	Base        *model.BranchBase
	Merge       model.BranchMerge
	Worktree    string
}

var _ Lister = Git{}

type ref struct {
	name, tip, subject string
	at                 time.Time
}

// List never fails: a git problem is reported in ListResult.Error.
func (g Git) List(ctx context.Context, repoPath string, page ListPage) ListResult {
	var res ListResult
	ctx, cancel := context.WithTimeout(ctx, ListDeadline)
	defer cancel()
	if repoPath == "" {
		res.Error = "project has no repo_path"
		return res
	}
	refs, err := g.refs(ctx, repoPath)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Names = map[string]bool{}
	for _, r := range refs {
		res.Names[r.name] = true
	}
	if page.Limit <= 0 {
		return res
	}
	env := g.mainEnv(ctx, repoPath)
	main := env.main
	if main == "" {
		res.Error = env.err.Error()
		return res
	}
	trees, err := g.worktrees(ctx, repoPath)
	if err != nil {
		res.Error = err.Error()
	}
	var feature []ref
	for _, r := range refs {
		if r.name != main {
			feature = append(feature, r)
		}
	}
	// The name breaks ties so that a cursor names exactly one place.
	sort.SliceStable(feature, func(i, j int) bool {
		if !feature[i].at.Equal(feature[j].at) {
			return feature[i].at.After(feature[j].at)
		}
		return feature[i].name < feature[j].name
	})
	// base needs the tips of all branches, not only those of the page.
	tips := map[string]string{}
	for _, r := range feature {
		tips[r.name] = r.tip
	}
	if a := page.After; a != nil {
		start := sort.Search(len(feature), func(i int) bool {
			r := feature[i]
			return r.at.Before(a.At) || (r.at.Equal(a.At) && r.name > a.Name)
		})
		feature = feature[start:]
	}
	if len(feature) > page.Limit {
		feature, res.More = feature[:page.Limit], true
	}
	// Every branch costs a few git commands that wait on each other, so the
	// page is judged concurrently. The slots stay in page order.
	done := make([]bool, len(feature))
	judged := make([]Branch, len(feature))
	g.forEach(len(feature), func(i int) {
		if ctx.Err() != nil {
			return
		}
		r := feature[i]
		b := Branch{Name: r.name, Tip: r.tip, Subject: r.subject, CommittedAt: r.at, Worktree: trees[r.name]}
		b.Merge = g.judgeTip(ctx, repoPath, r.tip, env)
		b.Base = g.base(ctx, repoPath, r, b.Merge, tips, env)
		judged[i], done[i] = b, true
	})
	for i := range judged {
		if !done[i] {
			res.Error = "stopped early: the branch overview took too long"
			// The unjudged rest of the page is still ahead.
			res.More = true
			break
		}
		res.Branches = append(res.Branches, judged[i])
	}
	return res
}

// Base reports where one branch was cut from.
func (g Git) Base(ctx context.Context, repoPath, branch string) *model.BranchBase {
	ctx, cancel := context.WithTimeout(ctx, DefaultDeadline)
	defer cancel()
	if repoPath == "" {
		return nil
	}
	refs, err := g.refs(ctx, repoPath)
	if err != nil {
		return nil
	}
	tips := map[string]string{}
	var self *ref
	for i, r := range refs {
		tips[r.name] = r.tip
		if r.name == branch {
			self = &refs[i]
		}
	}
	env := g.mainEnv(ctx, repoPath)
	if env.main == "" || self == nil || branch == env.main {
		return nil
	}
	return g.base(ctx, repoPath, *self, g.judgeTip(ctx, repoPath, self.tip, env), tips, env)
}

// base finds the branch r was cut from. It is the nearest other branch whose
// tip is an ancestor of r and which holds work of its own, so it is not merely
// a branch sitting at a commit of main. Without one it is main at the merge
// base. A branch that was already merged into main only counts when r forked
// at exactly its tip, because later forks start from main.
func (g Git) base(ctx context.Context, repo string, r ref, merge model.BranchMerge, tips map[string]string, env *mainState) *model.BranchBase {
	main := env.main
	mb, code, err := g.run(ctx, repo, "merge-base", r.tip, "refs/heads/"+main)
	if err != nil || code != 0 {
		return nil
	}
	forkMain := strings.TrimSpace(mb)
	out, code, err := g.run(ctx, repo, "for-each-ref", "--merged="+r.tip, "--format=%(refname:short) %(objectname)", "refs/heads/")
	if err != nil || code != 0 {
		return &model.BranchBase{Branch: main, Commit: forkMain, TaskIDs: []string{}}
	}
	var cands []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || f[0] == r.name || f[0] == main || f[1] == r.tip {
			continue
		}
		if f[1] == forkMain {
			// Cut from this commit of main; only a branch that was merged here
			// with its own commits is a real base.
			if m := g.judgeTip(ctx, repo, f[1], env); m.Stage == model.BranchStageBranch {
				continue
			}
		} else if ok, err := g.isAncestor(ctx, repo, f[1], "refs/heads/"+main); err != nil || ok {
			continue
		}
		cands = append(cands, f[0])
	}
	best := ""
	for _, c := range cands {
		if best == "" {
			best = c
			continue
		}
		// The nearer base is the one that descends from the other.
		if ok, err := g.isAncestor(ctx, repo, tips[best], tips[c]); err == nil && ok {
			best = c
		}
	}
	if best == "" {
		return &model.BranchBase{Branch: main, Commit: forkMain, TaskIDs: []string{}}
	}
	return &model.BranchBase{Branch: best, Commit: tips[best], TaskIDs: []string{}}
}

func (g Git) refs(ctx context.Context, repo string) ([]ref, error) {
	out, code, err := g.run(ctx, repo, "for-each-ref",
		"--format=%(refname:short)%09%(objectname)%09%(committerdate:unix)%09%(contents:subject)", "refs/heads/")
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, errGit("for-each-ref", code)
	}
	var refs []ref
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\t", 4)
		if len(f) < 4 {
			continue
		}
		sec, _ := strconv.ParseInt(f[2], 10, 64)
		refs = append(refs, ref{name: f[0], tip: f[1], at: time.Unix(sec, 0).UTC(), subject: f[3]})
	}
	return refs, nil
}

// worktrees maps a branch name to the worktree that has it checked out.
func (g Git) worktrees(ctx context.Context, repo string) (map[string]string, error) {
	out, code, err := g.run(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, errGit("worktree list", code)
	}
	m := map[string]string{}
	path := ""
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch refs/heads/"):
			m[strings.TrimPrefix(line, "branch refs/heads/")] = path
		}
	}
	return m, nil
}
