// Package gitstate works out from git alone how far a recorded branch got:
// still a branch, merged into the local main, or pushed with origin/main.
package gitstate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// DefaultTimeout bounds every single git command.
const DefaultTimeout = 5 * time.Second

// maxMerges caps how many merge commits on main are inspected for one branch.
const maxMerges = 100

// DefaultDeadline bounds one whole Evaluate call across all its git commands.
const DefaultDeadline = 15 * time.Second

// Evaluator reports the merge state of a branch. The store depends on this
// interface so tests above it can use a fake.
type Evaluator interface {
	Evaluate(ctx context.Context, repoPath, branch, headSHA string) model.BranchMerge
}

// Git evaluates branches by running git. The zero value uses DefaultTimeout.
type Git struct {
	// Timeout applies to each git command. Zero means DefaultTimeout.
	Timeout time.Duration
	// Deadline bounds a whole Evaluate call. Zero means DefaultDeadline.
	Deadline time.Duration
}

var _ Evaluator = Git{}

// Evaluate never fails: any git problem yields stage "branch" with Error set,
// so reading a task cannot break because of a broken checkout.
func (g Git) Evaluate(ctx context.Context, repoPath, branch, headSHA string) model.BranchMerge {
	return g.EvaluateMany(ctx, repoPath, []EvalItem{{Branch: branch, HeadSHA: headSHA}})[0]
}

// EvalItem names one branch for EvaluateMany. HeadSHA is the recorded tip used
// when the branch itself is gone.
type EvalItem struct {
	Branch, HeadSHA string
}

// BatchEvaluator judges many branches of one repository at once. The store
// prefers it to Evaluator, so a fake Evaluator without it still works.
type BatchEvaluator interface {
	EvaluateMany(ctx context.Context, repoPath string, items []EvalItem) []model.BranchMerge
}

var _ BatchEvaluator = Git{}

// evalWorkers bounds how many branches are judged at the same time. Each one
// runs a few git processes, so a small number is enough to hide their latency.
const evalWorkers = 4

// EvaluateMany returns one result per item, in order, with the semantics of
// Evaluate. It works out the main branch once for all items and judges them
// concurrently, which is what makes the branch screens fast.
func (g Git) EvaluateMany(ctx context.Context, repoPath string, items []EvalItem) []model.BranchMerge {
	res := make([]model.BranchMerge, len(items))
	deadline := g.Deadline
	if deadline <= 0 {
		deadline = DefaultDeadline
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	if repoPath == "" {
		for i := range res {
			res[i] = model.BranchMerge{Stage: model.BranchStageBranch, Error: "project has no repo_path"}
		}
		return res
	}
	env := g.mainEnv(ctx, repoPath)
	g.forEach(len(items), func(i int) {
		res[i] = g.evaluate(ctx, repoPath, items[i].Branch, items[i].HeadSHA, env)
	})
	return res
}

// forEach runs fn for 0..n-1 on at most evalWorkers goroutines and waits.
func (g Git) forEach(n int, fn func(i int)) {
	if n <= 1 {
		for i := 0; i < n; i++ {
			fn(i)
		}
		return
	}
	var wg sync.WaitGroup
	idx := make(chan int)
	for w := 0; w < min(evalWorkers, n); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range idx {
				fn(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		idx <- i
	}
	close(idx)
	wg.Wait()
}

// mainState is what every judgement of one repository shares: the main branch
// and the commits main and origin/main are at. err is held back until a branch
// with a tip needs it, as a branch without one is not judged at all.
type mainState struct {
	main, mainTip, originTip string
	err                      error
}

func (g Git) mainEnv(ctx context.Context, repo string) *mainState {
	st := &mainState{}
	if st.main, st.err = g.MainBranch(ctx, repo); st.err != nil {
		return st
	}
	out, code, err := g.run(ctx, repo, "for-each-ref", "--format=%(refname) %(objectname)",
		"refs/heads/"+st.main, "refs/remotes/origin/"+st.main)
	if err != nil {
		st.err = err
		return st
	}
	if code != 0 {
		st.err = errGit("for-each-ref", code)
		return st
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) != 2:
		case f[0] == "refs/heads/"+st.main:
			st.mainTip = f[1]
		case f[0] == "refs/remotes/origin/"+st.main:
			st.originTip = f[1]
		}
	}
	if st.mainTip == "" {
		st.err = errors.New("branch " + st.main + " not found")
	}
	return st
}

func (g Git) evaluate(ctx context.Context, repoPath, branch, headSHA string, env *mainState) model.BranchMerge {
	res := model.BranchMerge{Stage: model.BranchStageBranch}
	tip, err := g.tip(ctx, repoPath, branch, headSHA)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if tip == "" {
		return res
	}
	return g.judgeTip(ctx, repoPath, tip, env)
}

// judgeTip judges a commit that is known to exist.
func (g Git) judgeTip(ctx context.Context, repo, tip string, env *mainState) model.BranchMerge {
	if env.err != nil {
		return model.BranchMerge{Stage: model.BranchStageBranch, Tip: tip, Known: true, Error: env.err.Error()}
	}
	return g.judge(ctx, repo, tip, env)
}

// judgeKey identifies everything a judgement depends on. A merge cannot change
// unless one of these commits does, so a hit is never stale.
type judgeKey struct{ repo, tip, main, mainTip, originTip string }

// judgeCacheMax caps the memory of the cache. It is emptied when full, which
// only costs a recomputation.
const judgeCacheMax = 4096

var judgeCache = struct {
	sync.Mutex
	m map[judgeKey]model.BranchMerge
}{m: map[judgeKey]model.BranchMerge{}}

// judge works out the merge state of the commit tip. Failures are not cached.
func (g Git) judge(ctx context.Context, repo, tip string, env *mainState) model.BranchMerge {
	key := judgeKey{repo, tip, env.main, env.mainTip, env.originTip}
	judgeCache.Lock()
	cached, hit := judgeCache.m[key]
	judgeCache.Unlock()
	if hit {
		return cached
	}
	res := model.BranchMerge{Stage: model.BranchStageBranch, Tip: tip, Known: true}
	merge, err := g.findMerge(ctx, repo, tip, env)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if merge != "" {
		res.Stage, res.MergeCommit = model.BranchStageMerged, merge
		if env.originTip != "" {
			pushed, err := g.isAncestor(ctx, repo, merge, env.originTip)
			if err != nil {
				res.Error = err.Error()
				return res
			}
			if pushed {
				res.Stage = model.BranchStagePushed
			}
		}
	}
	judgeCache.Lock()
	if len(judgeCache.m) >= judgeCacheMax {
		clear(judgeCache.m)
	}
	judgeCache.m[key] = res
	judgeCache.Unlock()
	return res
}

// tip is the branch head if the branch exists, else the recorded SHA. It is
// empty when neither is available.
func (g Git) tip(ctx context.Context, repo, branch, headSHA string) (string, error) {
	out, code, err := g.run(ctx, repo, "rev-parse", "--verify", "-q", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return "", err
	}
	if code == 0 {
		return strings.TrimSpace(out), nil
	}
	if headSHA == "" {
		return "", nil
	}
	if !isHex(headSHA) {
		return "", fmt.Errorf("invalid head sha %q", headSHA)
	}
	out, code, err = g.run(ctx, repo, "rev-parse", "--verify", "-q", headSHA+"^{commit}")
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", nil
	}
	return strings.TrimSpace(out), nil
}

// findMerge returns the first merge commit on main whose second parent holds
// tip and whose first parent does not, which is the merge of this branch.
// Fast-forward and squash merges leave no such commit (a documented limit).
//
// One rev-list lists every commit on main that descends from tip, with its
// parents. A parent "holds tip" exactly when it is tip or in that list, so
// the check needs no further git calls.
func (g Git) findMerge(ctx context.Context, repo, tip string, env *mainState) (string, error) {
	main := env.main
	out, code, err := g.run(ctx, repo, "rev-list", "--parents", "--ancestry-path", "--reverse", tip+".."+env.mainTip)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("git rev-list failed (exit %d)", code)
	}
	holds := map[string]bool{tip: true}
	var merges [][]string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		holds[f[0]] = true
		if len(f) >= 3 {
			merges = append(merges, f)
		}
	}
	for i, f := range merges {
		if i >= maxMerges {
			return "", fmt.Errorf("gave up after checking %d merge commits on %s", maxMerges, main)
		}
		if holds[f[2]] && !holds[f[1]] {
			return f[0], nil
		}
	}
	return "", nil
}

func (g Git) refExists(ctx context.Context, repo, ref string) (bool, error) {
	_, code, err := g.run(ctx, repo, "rev-parse", "--verify", "-q", ref)
	return code == 0, err
}

// isAncestor runs merge-base --is-ancestor: exit 0 is true, 1 is false and
// anything else is an error.
func (g Git) isAncestor(ctx context.Context, repo, a, b string) (bool, error) {
	_, code, err := g.run(ctx, repo, "merge-base", "--is-ancestor", a, b)
	if err != nil {
		return false, err
	}
	switch code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, fmt.Errorf("git merge-base failed (exit %d)", code)
}

// run executes git without a shell. A non-zero exit is reported through code,
// while err covers failures to run git at all and timeouts.
func (g Git) run(ctx context.Context, repo string, args ...string) (string, int, error) {
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	// Reads must not take index locks or wait for credentials.
	cmd.Env = append(cmd.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	err := cmd.Run()
	if err == nil {
		return stdout.String(), 0, nil
	}
	if ctx.Err() != nil {
		return "", -1, fmt.Errorf("git %s timed out (limit %s per command)", args[0], timeout)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return stdout.String(), ee.ExitCode(), nil
	}
	return "", -1, fmt.Errorf("run git: %w", err)
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

func errGit(cmd string, code int) error {
	return fmt.Errorf("git %s failed (exit %d)", cmd, code)
}
