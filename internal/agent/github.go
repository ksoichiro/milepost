package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// Reasons a pull request cannot be merged (PRStatus.Reason).
const (
	ReasonChecksFailing = "Checks are failing"
	ReasonChecksPending = "Checks are pending"
	ReasonNotMergeable  = "Not mergeable"
	ReasonClosed        = "Closed"
	ReasonMerged        = "Merged"
)

// PRStatus is what GitHub says about a pull request. Reason is empty when
// Mergeable.
type PRStatus struct {
	URL       string `json:"url"`
	Number    int64  `json:"number"`
	Title     string `json:"title"`
	State     string `json:"state" doc:"OPEN, CLOSED or MERGED; empty when gh could not check the pull request"`
	Mergeable bool   `json:"mergeable"`
	Reason    string `json:"reason" doc:"Why the pull request cannot be merged; empty when it can"`
	// InstructionFiles are the changed files that match the project's
	// instruction paths (CLAUDE.md, skills, hooks and the like). The candidate
	// stays mergeable, but Merge and Merge and finish need the owner's
	// confirmation for it. Never null.
	InstructionFiles []string `json:"instruction_files" nullable:"false" doc:"Changed files that alter what an agent is told or allowed to do; merging needs confirm_instruction_changes when not empty"`
	// AutoMerge is how far the candidate gets through the auto-merge gates;
	// nil when the project's auto-merge is off. It changes neither Mergeable
	// nor Reason.
	AutoMerge *AutoMergeEval `json:"auto_merge,omitempty" required:"false" doc:"Auto-merge gate evaluation; absent when the project's auto-merge is off"`
	// Size is the pull request's change as GitHub counts it, for the size
	// gate of the auto-merge.
	Size model.DiffSize `json:"-"`
	// HeadSHA is the pull request's head commit. Finish compares it with the
	// local branch before deleting the branch, so it stays out of the API.
	HeadSHA string `json:"-"`
	// Checks is the CI state of that head (model.PRChecks*), for gate 7 of a
	// project that takes its check result from GitHub CI.
	Checks string `json:"-"`
	// Author is the login of the pull request's creator and Owner the login
	// gh is signed in as, for gate 9 of the auto-merge. Either is empty when
	// it could not be read.
	Author string `json:"-"`
	Owner  string `json:"-"`
}

// GitHub is the part of GitHub that finishing a task needs.
type GitHub interface {
	// View returns the pull request's status; store.ErrNotFound when GitHub
	// does not know it.
	View(ctx context.Context, url string) (PRStatus, error)
	// Merge merges the pull request with a model.MergeMethod*.
	Merge(ctx context.Context, url, method string) error
}

// HeadMerger is implemented by a GitHub client that can refuse a merge when
// the pull request's head moved past a known commit.
type HeadMerger interface {
	// MergeHead is Merge that fails unless the head is head.
	MergeHead(ctx context.Context, url, method, head string) error
}

// PRFiles is implemented by a GitHub client that can list the files a pull
// request changes. A client without it reports no instruction files.
type PRFiles interface {
	// Files returns the changed file paths relative to the repository root.
	Files(ctx context.Context, url string) ([]string, error)
}

// PRChecker reads the status the watcher records.
type PRChecker interface {
	// Check returns the pull request's status; store.ErrNotFound when GitHub
	// does not know it.
	Check(ctx context.Context, url string) (model.PRCheck, error)
}

// PRRerunner reruns the failed jobs of GitHub Actions runs.
type PRRerunner interface {
	// Rerun reruns the failed jobs of each run of the pull request's
	// repository and returns the first error after trying all.
	Rerun(ctx context.Context, prURL string, runIDs []int64) error
}

// GitHubClient is the whole gh client: finishing tasks, watching and reacting.
type GitHubClient interface {
	GitHub
	PRChecker
	PRRerunner
}

// NotFoundGitHub knows no pull request and merges nothing (stub mode).
type NotFoundGitHub struct{}

func (NotFoundGitHub) View(_ context.Context, url string) (PRStatus, error) {
	return PRStatus{}, fmt.Errorf("%w: pull request %s", store.ErrNotFound, url)
}

func (NotFoundGitHub) Merge(_ context.Context, url, _ string) error {
	return fmt.Errorf("%w: pull request %s", store.ErrNotFound, url)
}

func (NotFoundGitHub) Rerun(context.Context, string, []int64) error { return nil }

// StubGitHub is NotFoundGitHub that fakes statuses for Check so previews can
// show every state. The last digit of the pull request number picks one.
type StubGitHub struct{ NotFoundGitHub }

func (StubGitHub) Check(_ context.Context, url string) (model.PRCheck, error) {
	_, n, err := store.NormalizePRURL(url)
	if err != nil {
		return model.PRCheck{}, err
	}
	open := func(draft bool, checks, mergeable string) (model.PRCheck, error) {
		return model.PRCheck{State: model.PRStateOpen, IsDraft: draft, Checks: checks, Mergeable: mergeable}, nil
	}
	switch n % 10 {
	case 2:
		return open(false, model.PRChecksFailing, model.PRMergeable)
	case 3:
		return open(false, model.PRChecksPending, model.PRMergeUnknown)
	case 4:
		return open(true, model.PRChecksPending, model.PRConflicting)
	case 5:
		return open(false, model.PRChecksNone, model.PRConflicting)
	case 6:
		return model.PRCheck{State: model.PRStateMerged, Checks: model.PRChecksPassing, Mergeable: model.PRMergeable}, nil
	case 7:
		return model.PRCheck{State: model.PRStateClosed, Checks: model.PRChecksPassing, Mergeable: model.PRMergeable}, nil
	case 8:
		return model.PRCheck{}, errors.New("stub: gh failed")
	case 9:
		return model.PRCheck{}, fmt.Errorf("%w: pull request %s", store.ErrNotFound, url)
	default:
		return open(false, model.PRChecksPassing, model.PRMergeable)
	}
}

// UnavailableGitHub fails every call with Err (gh was not found).
type UnavailableGitHub struct{ Err error }

func (u UnavailableGitHub) View(context.Context, string) (PRStatus, error) { return PRStatus{}, u.Err }
func (u UnavailableGitHub) Merge(context.Context, string, string) error    { return u.Err }
func (u UnavailableGitHub) Rerun(context.Context, string, []int64) error   { return u.Err }
func (u UnavailableGitHub) Check(context.Context, string) (model.PRCheck, error) {
	return model.PRCheck{}, u.Err
}

// homebrewGH is where Homebrew puts gh, which launchd's minimal PATH misses.
const homebrewGH = "/opt/homebrew/bin/gh"

// ResolveGH finds the gh binary like refine.Resolve finds claude: the
// configured path, then PATH, then the Homebrew location.
func ResolveGH(configured string, lookPath func(string) (string, error)) (string, error) {
	isFile := func(p string) bool {
		fi, err := os.Stat(p)
		return err == nil && !fi.IsDir()
	}
	if configured != "" {
		if !isFile(configured) {
			return "", fmt.Errorf("configured gh path %s does not exist", configured)
		}
		return configured, nil
	}
	if p, err := lookPath("gh"); err == nil {
		return p, nil
	}
	if isFile(homebrewGH) {
		return homebrewGH, nil
	}
	return "", fmt.Errorf("gh not found: tried PATH and %s", homebrewGH)
}

type ghCLI struct {
	path string
	env  []string
	// who caches the login gh is signed in as, which does not change while
	// the server runs. A failed lookup is not cached.
	who *ghWho
}

type ghWho struct {
	mu    sync.Mutex
	login string
}

// NewGH runs the gh binary at path with the environment env; nil means the
// server's own.
func NewGH(path string, env []string) GitHubClient { return ghCLI{path: path, env: env, who: &ghWho{}} }

func (g ghCLI) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, g.path, args...)
	cmd.Env = g.env
	// A gh child that keeps the pipes open must not outlive the context timeout.
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "Could not resolve to a PullRequest") || strings.Contains(msg, "no pull requests found") {
			return nil, fmt.Errorf("%w: %s", store.ErrNotFound, msg)
		}
		return nil, fmt.Errorf("gh %s: %w: %s", strings.Join(args, " "), err, msg)
	}
	return stdout.Bytes(), nil
}

type ghView struct {
	Number           int64  `json:"number"`
	Title            string `json:"title"`
	State            string `json:"state"`
	IsDraft          bool   `json:"isDraft"`
	Mergeable        string `json:"mergeable"`
	MergeStateStatus string `json:"mergeStateStatus"`
	HeadRefOid       string `json:"headRefOid"`
	BaseRefName      string `json:"baseRefName"`
	Additions        int    `json:"additions"`
	Deletions        int    `json:"deletions"`
	ChangedFiles     int    `json:"changedFiles"`
	Author           struct {
		Login string `json:"login"`
	} `json:"author"`
	Rollup []ghCheck `json:"statusCheckRollup"`
}

// ghCheck is one statusCheckRollup entry.
type ghCheck struct {
	TypeName string `json:"__typename"`
	// A CheckRun has status and conclusion, a StatusContext has state.
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
	// DetailsURL of a CheckRun points at its Actions job when it is one.
	DetailsURL string `json:"detailsUrl"`
	// Name and WorkflowName (CheckRun) or Context (StatusContext) identify the
	// check across reruns; StartedAt tells which attempt is newer.
	Name         string    `json:"name"`
	WorkflowName string    `json:"workflowName"`
	Context      string    `json:"context"`
	StartedAt    time.Time `json:"startedAt"`
}

// identity names the check across attempts, or "" when gh gave no name and the
// entry has to count on its own.
func (c ghCheck) identity() string {
	name := c.Name
	if c.State != "" {
		name = c.Context
	}
	if name == "" {
		return ""
	}
	return c.TypeName + "\x00" + c.WorkflowName + "\x00" + name
}

// latest keeps only the newest attempt of each named check. After a rerun the
// rollup lists the old failed attempt next to the new one, and the old one
// must not count. Entries without a name are kept as they are.
func (v ghView) latest() []ghCheck {
	var out []ghCheck
	at := map[string]int{}
	for _, c := range v.Rollup {
		id := c.identity()
		if id == "" {
			out = append(out, c)
			continue
		}
		i, seen := at[id]
		switch {
		case !seen:
			at[id] = len(out)
			out = append(out, c)
		// Equal times (or none) go to the later entry, which gh lists last.
		case !c.StartedAt.Before(out[i].StartedAt):
			out[i] = c
		}
	}
	return out
}

const ghViewFields = "number,title,state,isDraft,mergeable,mergeStateStatus,statusCheckRollup,headRefOid,baseRefName,additions,deletions,changedFiles,author"

func (g ghCLI) view(ctx context.Context, url string) (ghView, error) {
	out, err := g.run(ctx, "pr", "view", url, "--json", ghViewFields)
	if err != nil {
		return ghView{}, err
	}
	var v ghView
	if err := json.Unmarshal(out, &v); err != nil {
		return ghView{}, fmt.Errorf("parse gh pr view output: %w", err)
	}
	return v, nil
}

func (g ghCLI) View(ctx context.Context, url string) (PRStatus, error) {
	v, err := g.view(ctx, url)
	if err != nil {
		return PRStatus{}, err
	}
	s := v.status(url)
	s.Author = v.Author.Login
	// Only a pull request that has an author needs the owner to compare with.
	if s.Author != "" {
		s.Owner = g.owner(ctx)
	}
	return s, nil
}

// owner is the login gh is signed in as, or "" when it cannot be read.
func (g ghCLI) owner(ctx context.Context) string {
	if g.who == nil {
		return ""
	}
	g.who.mu.Lock()
	defer g.who.mu.Unlock()
	if g.who.login == "" {
		if out, err := g.run(ctx, "api", "user", "--jq", ".login"); err == nil {
			g.who.login = strings.TrimSpace(string(out))
		}
	}
	return g.who.login
}

func (g ghCLI) Check(ctx context.Context, url string) (model.PRCheck, error) {
	v, err := g.view(ctx, url)
	if err != nil {
		return model.PRCheck{}, err
	}
	return v.check(), nil
}

// rollup folds the check runs and status contexts into failing/pending.
func (v ghView) rollup() (failing, pending bool) {
	for _, c := range v.latest() {
		switch {
		case c.State != "":
			switch c.State {
			case "FAILURE", "ERROR":
				failing = true
			case "PENDING", "EXPECTED":
				pending = true
			}
		case c.Status != "COMPLETED":
			pending = true
		default:
			switch c.Conclusion {
			case "SUCCESS", "NEUTRAL", "SKIPPED":
			default:
				failing = true
			}
		}
	}
	return failing, pending
}

var actionsRunRE = regexp.MustCompile(`/actions/runs/(\d+)/`)

// failedRuns lists the Actions runs behind failing check runs. Status
// contexts and check runs from other CI have no run ID and add nothing.
func (v ghView) failedRuns() []int64 {
	var ids []int64
	for _, c := range v.latest() {
		if c.State != "" || c.Status != "COMPLETED" {
			continue
		}
		switch c.Conclusion {
		case "SUCCESS", "NEUTRAL", "SKIPPED":
			continue
		}
		m := actionsRunRE.FindStringSubmatch(c.DetailsURL)
		if m == nil {
			continue
		}
		if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// checksState is the rollup as one model.PRChecks* value. An empty rollup is
// "none": gate 5 lets such a pull request through, so gate 7 has to tell it
// from a pass.
func (v ghView) checksState() string {
	failing, pending := v.rollup()
	switch {
	case failing:
		return model.PRChecksFailing
	case pending:
		return model.PRChecksPending
	case len(v.Rollup) == 0:
		return model.PRChecksNone
	}
	return model.PRChecksPassing
}

func (v ghView) check() model.PRCheck {
	_, pending := v.rollup()
	c := model.PRCheck{State: v.State, IsDraft: v.IsDraft, Mergeable: v.Mergeable,
		HeadSHA: v.HeadRefOid, BaseRef: v.BaseRefName, FailedRuns: v.failedRuns(),
		Running: pending, Checks: v.checksState()}
	switch c.Mergeable {
	case model.PRMergeable, model.PRConflicting:
	default:
		c.Mergeable = model.PRMergeUnknown
	}
	return c
}

func (v ghView) status(url string) PRStatus {
	s := PRStatus{URL: url, Number: v.Number, Title: v.Title, State: v.State, HeadSHA: v.HeadRefOid, Checks: v.checksState(),
		Size: model.DiffSize{Files: v.ChangedFiles, Lines: v.Additions + v.Deletions}}
	failing, pending := v.rollup()
	switch {
	case v.State == "MERGED":
		s.Reason = ReasonMerged
	case v.State == "CLOSED":
		s.Reason = ReasonClosed
	case failing:
		s.Reason = ReasonChecksFailing
	case pending:
		s.Reason = ReasonChecksPending
	// Only a clear MERGEABLE passes: UNKNOWN (GitHub still computing), drafts
	// and conflicts are all shown as not mergeable so the owner looks first.
	// BEHIND and BLOCKED are left to gh pr merge, which reports them if
	// branch protection really refuses.
	case v.Mergeable != "MERGEABLE" || v.MergeStateStatus == "DIRTY":
		s.Reason = ReasonNotMergeable
	}
	s.Mergeable = s.Reason == ""
	return s
}

// Files lists the paths the pull request changes. -z is not available for
// gh pr diff --name-only, so a path with a newline would be split, which only
// makes the match stricter.
func (g ghCLI) Files(ctx context.Context, url string) ([]string, error) {
	out, err := g.run(ctx, "pr", "diff", url, "--name-only")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			files = append(files, l)
		}
	}
	return files, nil
}

func (g ghCLI) Merge(ctx context.Context, url, method string) error {
	if !model.ValidMergeMethod(method) {
		return fmt.Errorf("%w: unknown merge method %q", store.ErrInvalid, method)
	}
	_, err := g.run(ctx, "pr", "merge", url, "--"+method)
	return err
}

var _ HeadMerger = ghCLI{}

func (g ghCLI) MergeHead(ctx context.Context, url, method, head string) error {
	if !model.ValidMergeMethod(method) {
		return fmt.Errorf("%w: unknown merge method %q", store.ErrInvalid, method)
	}
	_, err := g.run(ctx, "pr", "merge", url, "--"+method, "--match-head-commit", head)
	return err
}

// PRMergeCommit is implemented by a GitHub client that can tell the commit a
// merged pull request became, for the auto-merge record.
type PRMergeCommit interface {
	MergeCommit(ctx context.Context, url string) (string, error)
}

var _ PRMergeCommit = ghCLI{}

func (g ghCLI) MergeCommit(ctx context.Context, url string) (string, error) {
	out, err := g.run(ctx, "pr", "view", url, "--json", "mergeCommit")
	if err != nil {
		return "", err
	}
	var v struct {
		MergeCommit *struct {
			OID string `json:"oid"`
		} `json:"mergeCommit"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return "", fmt.Errorf("parse gh pr view output: %w", err)
	}
	if v.MergeCommit == nil {
		return "", nil
	}
	return v.MergeCommit.OID, nil
}

// Rerun runs `gh run rerun --failed` per run. The repository comes from the
// pull request URL because gh run takes no pull request.
func (g ghCLI) Rerun(ctx context.Context, prURL string, runIDs []int64) error {
	norm, _, err := store.NormalizePRURL(prURL)
	if err != nil {
		return err
	}
	u, err := url.Parse(norm)
	if err != nil {
		return err
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	// NormalizePRURL guarantees .../pull/<n> at the end.
	repo := strings.Join(segs[:len(segs)-2], "/")
	var first error
	for _, id := range runIDs {
		if _, err := g.run(ctx, "run", "rerun", strconv.FormatInt(id, 10), "--failed", "-R", repo); err != nil && first == nil {
			first = err
		}
	}
	return first
}
