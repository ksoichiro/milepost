package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/ksoichiro/fuda/internal/store"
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
}

// GitHub is the part of GitHub that finishing a task needs.
type GitHub interface {
	// View returns the pull request's status; store.ErrNotFound when GitHub
	// does not know it.
	View(ctx context.Context, url string) (PRStatus, error)
	Merge(ctx context.Context, url string) error
}

// NotFoundGitHub knows no pull request and merges nothing (stub mode).
type NotFoundGitHub struct{}

func (NotFoundGitHub) View(_ context.Context, url string) (PRStatus, error) {
	return PRStatus{}, fmt.Errorf("%w: pull request %s", store.ErrNotFound, url)
}

func (NotFoundGitHub) Merge(_ context.Context, url string) error {
	return fmt.Errorf("%w: pull request %s", store.ErrNotFound, url)
}

// UnavailableGitHub fails every call with Err (gh was not found).
type UnavailableGitHub struct{ Err error }

func (u UnavailableGitHub) View(context.Context, string) (PRStatus, error) { return PRStatus{}, u.Err }
func (u UnavailableGitHub) Merge(context.Context, string) error            { return u.Err }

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
}

// NewGH runs the gh binary at path with the environment env; nil means the
// server's own.
func NewGH(path string, env []string) GitHub { return ghCLI{path: path, env: env} }

func (g ghCLI) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, g.path, args...)
	cmd.Env = g.env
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
	Mergeable        string `json:"mergeable"`
	MergeStateStatus string `json:"mergeStateStatus"`
	Rollup           []struct {
		// A CheckRun has status and conclusion, a StatusContext has state.
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		State      string `json:"state"`
	} `json:"statusCheckRollup"`
}

func (g ghCLI) View(ctx context.Context, url string) (PRStatus, error) {
	out, err := g.run(ctx, "pr", "view", url, "--json", "number,title,state,mergeable,mergeStateStatus,statusCheckRollup")
	if err != nil {
		return PRStatus{}, err
	}
	var v ghView
	if err := json.Unmarshal(out, &v); err != nil {
		return PRStatus{}, fmt.Errorf("parse gh pr view output: %w", err)
	}
	return v.status(url), nil
}

func (v ghView) status(url string) PRStatus {
	s := PRStatus{URL: url, Number: v.Number, Title: v.Title, State: v.State}
	failing, pending := false, false
	for _, c := range v.Rollup {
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

func (g ghCLI) Merge(ctx context.Context, url string) error {
	_, err := g.run(ctx, "pr", "merge", url, "--merge")
	return err
}
