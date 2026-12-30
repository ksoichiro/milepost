// Package model defines the milepost domain types shared by the store, API, CLI and MCP layers.
package model

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Category is the fixed classification of a workflow status.
type Category string

// Status categories.
const (
	CategoryBacklog    Category = "backlog"
	CategoryTodo       Category = "todo"
	CategoryInProgress Category = "in_progress"
	// CategoryWaiting is open work that waits on someone outside, such as an
	// answer to a question, so nobody can move it forward now.
	CategoryWaiting  Category = "waiting"
	CategoryDone     Category = "done"
	CategoryCanceled Category = "canceled"
)

// ParseCategory validates s and returns it as a Category.
func ParseCategory(s string) (Category, error) {
	switch c := Category(s); c {
	case CategoryBacklog, CategoryTodo, CategoryInProgress, CategoryWaiting, CategoryDone, CategoryCanceled:
		return c, nil
	}
	return "", fmt.Errorf("invalid category %q", s)
}

// IsFinished reports whether the category is terminal (done or canceled).
func (c Category) IsFinished() bool {
	return c == CategoryDone || c == CategoryCanceled
}

// Priority is a task priority; P0 is the highest.
type Priority string

// Priorities.
const (
	P0 Priority = "P0"
	P1 Priority = "P1"
	P2 Priority = "P2"
	P3 Priority = "P3"
)

// ParsePriority validates s and returns it as a Priority.
func ParsePriority(s string) (Priority, error) {
	switch p := Priority(s); p {
	case P0, P1, P2, P3:
		return p, nil
	}
	return "", fmt.Errorf("invalid priority %q", s)
}

var (
	prefixRe    = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	displayIDRe = regexp.MustCompile(`^([A-Z][A-Z0-9]{1,9})-([1-9][0-9]*)$`)
)

// ValidPrefix reports whether s is a valid project prefix.
func ValidPrefix(s string) bool { return prefixRe.MatchString(s) }

// DisplayID is a human-readable task identifier such as MOD-42.
type DisplayID struct {
	Prefix string
	Number int64
}

// ParseDisplayID parses a display ID, upper-casing it first.
func ParseDisplayID(s string) (DisplayID, error) {
	m := displayIDRe.FindStringSubmatch(strings.ToUpper(s))
	if m == nil {
		return DisplayID{}, fmt.Errorf("invalid display id %q", s)
	}
	n, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return DisplayID{}, fmt.Errorf("invalid display id %q: %w", s, err)
	}
	return DisplayID{Prefix: m[1], Number: n}, nil
}

// String returns the canonical form, e.g. "MOD-42".
func (d DisplayID) String() string { return d.Prefix + "-" + strconv.FormatInt(d.Number, 10) }

// Project groups tasks under a unique prefix.
type Project struct {
	ID             string     `json:"id"`
	Prefix         string     `json:"prefix"`
	Name           string     `json:"name"`
	Description    string     `json:"description"`
	NextTaskNumber int64      `json:"next_task_number"`
	ArchivedAt     *time.Time `json:"archived_at"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	// RepoPath is an absolute path to a local checkout used by refine.
	RepoPath *string `json:"repo_path" required:"false"`
	// RefineLanguage overrides the global refine language when set.
	RefineLanguage *string `json:"refine_language" required:"false"`
	// RefineAutoApply applies a finished refinement without waiting for the owner.
	RefineAutoApply bool `json:"refine_auto_apply" required:"false"`
	// RefineAutoStart refines backlog tasks on its own once they have not been
	// edited for a while. It needs RepoPath.
	RefineAutoStart bool `json:"refine_auto_start" required:"false"`
	// RefineAutoBackend is the CLI automatic refine uses: "claude", "codex", or
	// empty to follow the server default.
	RefineAutoBackend string `json:"refine_auto_backend" required:"false"`
	// RefineInstructions is the owner's text appended to the refine prompt for
	// this project's tasks. Empty means none.
	RefineInstructions string `json:"refine_instructions" required:"false"`
	// LaunchTemplate is the first prompt of Start agent for this project's
	// tasks, with {id}, {title} and {url} placeholders. Empty means the default.
	LaunchTemplate string `json:"launch_template" required:"false"`
	// WorkKinds are the names of the server-wide work kinds the project uses,
	// in the owner's order. Never null.
	WorkKinds []string `json:"work_kinds" required:"false"`
	// RefineAnalysisEnabled turns on the weekly automatic analysis of past
	// refine blanks.
	RefineAnalysisEnabled bool `json:"refine_analysis_enabled" required:"false"`
	// RefineReviewToTodo moves a backlog task to the first todo status when its
	// auto-applied refinement is marked reviewed.
	RefineReviewToTodo bool `json:"refine_review_to_todo" required:"false"`
	// MergedReviewEnabled shows the Merged view and counts unreviewed merges
	// in the badges. Off, the project's merges are neither listed nor counted
	// (for projects that commit to main outside milepost).
	MergedReviewEnabled bool `json:"merged_review_enabled" required:"false"`
	// AgentLocalFiles are glob patterns, relative to the repository root, of
	// untracked files copied into an agent session's worktree. Never null.
	AgentLocalFiles []string `json:"agent_local_files" required:"false"`
	// InstructionPaths are glob patterns, relative to the repository root, of
	// files that change what an agent is told or allowed to do. Empty means
	// DefaultInstructionPaths. Never null.
	InstructionPaths []string `json:"instruction_paths" required:"false"`
	// Integration is how finished work reaches main: "pr" (default) or
	// "local-merge".
	Integration string `json:"integration" required:"false"`
	// MergeMethod is how Merge and Merge and finish merge pull requests:
	// "merge", "squash" or "rebase". Empty follows the server-wide setting.
	MergeMethod string `json:"merge_method" required:"false" enum:",merge,squash,rebase"`
	// AutoMerge is which finished work the gated auto-merge may take into
	// main: "off" (default), "docs_tests" or "code".
	AutoMerge string `json:"auto_merge" required:"false" enum:"off,docs_tests,code"`
	// AutoMergeCheckCommand is the command that checks a branch before an
	// automatic merge. Empty lets only documentation-only changes pass.
	AutoMergeCheckCommand string `json:"auto_merge_check_command" required:"false"`
	// AutoMergeCheckSource is where gate 7 of the auto-merge gets its
	// evidence: "command" (default, milepost runs the command) or "github_ci"
	// (the pull request's CI result; only for integration "pr").
	AutoMergeCheckSource string `json:"auto_merge_check_source" required:"false" enum:"command,github_ci"`
	// AutoCloseMerged closes a task on its own once its work is finished and
	// nothing is left for the owner. Independent of AutoMerge.
	AutoCloseMerged bool `json:"auto_close_merged" required:"false"`
	// RepoManaged means milepost created or cloned RepoPath under its repos
	// directory (Create repository).
	RepoManaged bool `json:"repo_managed" required:"false"`
	// RunnerPaths are the project's checkouts on its Remote Runners. Only the
	// list, so that a CLI on such a machine finds its project, and the answer to
	// Create repository have them.
	RunnerPaths []RunnerPath `json:"runner_paths,omitempty" required:"false"`
	// RepoCreation is the repository a Remote Runner was asked to make, until the
	// project has it. Only the list, a single project and the answer to Create
	// repository have it.
	RepoCreation *RepoCreation `json:"repo_creation,omitempty" required:"false"`
	// RepoCloneURL is the remote RepoPath was cloned from. When the directory
	// is missing, the agent manager clones it again before a session starts.
	RepoCloneURL string `json:"repo_clone_url" required:"false"`
	// Inbox marks the one project tasks go to before anyone has chosen their
	// project. It cannot have RepoPath or be archived.
	Inbox bool `json:"inbox" required:"false"`
	// InboxAutoMove makes a sort that picked a project move the task there.
	// Off, the pick is only offered as a choice. It matters for the inbox only.
	InboxAutoMove bool `json:"inbox_auto_move" required:"false"`
	// InboxAutoSort makes the server sort the inbox's tasks on its own once
	// they have not been edited for [sort] delay. Manual sorts work either way.
	InboxAutoSort bool `json:"inbox_auto_sort" required:"false"`
	// AgentAutoStart lets the agent auto start scheduler start sessions on the
	// project's todo tasks. It needs RepoPath. The schedule and limits are
	// server-wide (AutoStartSettings).
	AgentAutoStart bool `json:"agent_auto_start" required:"false"`
	// AgentAutoStartUnblocked lets the scheduler also start a todo task outside
	// the auto start windows right after its prerequisite is finished. It has no
	// effect without AgentAutoStart.
	AgentAutoStartUnblocked bool `json:"agent_auto_start_unblocked" required:"false"`
}

// MovedOutTask is a task moved out of a project, for the inbox's "Sorted
// recently" list.
type MovedOutTask struct {
	// OldDisplayID is the ID the task had in the project (its latest one
	// there, when it was moved out more than once).
	OldDisplayID string    `json:"old_display_id"`
	MovedAt      time.Time `json:"moved_at"`
	// Task is the task as it is now, under its current ID.
	Task Task `json:"task"`
}

// RunnerPath is the main checkout of a project on a Remote Runner.
type RunnerPath struct {
	Runner   string `json:"runner" doc:"Runner name"`
	RepoPath string `json:"repo_path"`
}

// RepoCreation is a repository that a Remote Runner makes for a project.
type RepoCreation struct {
	JobID  string      `json:"job_id" doc:"The runner job, which can be canceled while it waits"`
	State  string      `json:"state" enum:"waiting,running,failed"`
	Runner string      `json:"runner,omitempty" required:"false" doc:"Name of the runner that makes it, or that it waits for"`
	Wait   *RunnerWait `json:"wait,omitempty" required:"false" doc:"What it waits for while it waits"`
	Error  string      `json:"error,omitempty" required:"false" doc:"Why it failed"`
}

// RepoCreate asks a runner for the repository of a project.
type RepoCreate struct {
	Prefix      string `json:"prefix"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	CloneURL    string `json:"clone_url,omitempty"`
	// Owner names the work, so that a second try finds what a first one made.
	Owner string `json:"owner"`
}

// ProjectSummary is a Project with its open task count, for list responses.
// Open means the task's status category is neither done nor canceled.
type ProjectSummary struct {
	Project
	OpenTaskCount int64 `json:"open_task_count"`
	// PendingSuggestionCount is the Refine analysis suggestions still waiting
	// for the owner's decision. The web UI shows it as a badge.
	PendingSuggestionCount int64 `json:"pending_suggestion_count"`
	// UnreviewedMergedCount is the merges of the last seven days (today
	// included) that have neither an OK nor a Problem mark. It is 0 when git
	// cannot be read.
	UnreviewedMergedCount int64 `json:"unreviewed_merged_count"`
	// RepoURL is the GitHub URL of the origin remote of RepoPath, or empty when
	// it cannot be determined. The web UI links "#123" to its pull/123.
	RepoURL string `json:"repo_url" required:"false"`
}

// TaskType is a project-defined kind of task (bug, feature, ...).
type TaskType struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	Rank      string    `json:"rank"`
	IsDefault bool      `json:"is_default"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Status is a project-defined workflow status.
type Status struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	Category  Category  `json:"category"`
	Rank      string    `json:"rank"`
	IsDefault bool      `json:"is_default"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Milestone is a project-defined delivery target.
type Milestone struct {
	ID          string     `json:"id"`
	ProjectID   string     `json:"project_id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Rank        string     `json:"rank"`
	TargetDate  *string    `json:"target_date"` // YYYY-MM-DD
	CompletedAt *time.Time `json:"completed_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// MilestoneSummary is a Milestone with task counts, for list responses.
// Canceled tasks count toward neither number.
type MilestoneSummary struct {
	Milestone
	OpenTaskCount int64 `json:"open_task_count"`
	DoneTaskCount int64 `json:"done_task_count"`
}

// Label is a project-defined tag a task can carry in any number.
type Label struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	Name        string    `json:"name"`
	Color       string    `json:"color"` // "#rrggbb", or empty for the default color
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// LabelSummary is a Label with task counts, for list responses. Canceled
// tasks count toward neither number.
type LabelSummary struct {
	Label
	OpenTaskCount int64 `json:"open_task_count"`
	DoneTaskCount int64 `json:"done_task_count"`
}

// TaskLabel is the part of a label a task row shows.
type TaskLabel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Task is a single issue.
type Task struct {
	ID              string     `json:"id"`
	ProjectID       string     `json:"project_id"`
	Prefix          string     `json:"prefix"`
	Number          int64      `json:"number"`
	DisplayID       string     `json:"display_id"`
	Title           string     `json:"title"`
	Summary         string     `json:"summary" doc:"One line shown on the task map; empty when unset"`
	Body            *string    `json:"body"`
	TypeID          string     `json:"type_id"`
	TypeName        string     `json:"type_name"`
	StatusID        string     `json:"status_id"`
	StatusName      string     `json:"status_name"`
	StatusCategory  Category   `json:"status_category"`
	Priority        *Priority  `json:"priority"`
	Rank            string     `json:"rank"`
	ParentID        *string    `json:"parent_id"`
	ParentDisplayID *string    `json:"parent_display_id"`
	MilestoneID     *string    `json:"milestone_id"`
	MilestoneName   *string    `json:"milestone_name"`
	CompletedAt     *time.Time `json:"completed_at"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	// Labels are the task's labels ordered by name. Filled on list, detail,
	// update and export responses.
	Labels []TaskLabel `json:"labels"`
	// RefinePending is computed: a refine proposal waits for Apply or Dismiss.
	RefinePending bool `json:"refine_pending"`
	// RefineFailed is computed: the newest refinement of any state failed, so
	// a retry or a newer run clears it.
	RefineFailed bool `json:"refine_failed"`
	// AgentState is computed from the newest session that is not finished:
	// working, needs_you, your_turn or failed. Null when there is none.
	AgentState *string `json:"agent_state" required:"false"`
	// AgentResumeAt is when the server resumes that same session after the
	// usage limit. Null when none is pending or auto resume is off.
	AgentResumeAt *time.Time `json:"agent_resume_at" required:"false"`
	// PRBadges are the task's pull requests, oldest first, filled on list
	// responses only. Omitted from JSON when empty.
	PRBadges []PRBadge `json:"pr_badges,omitempty" required:"false"`
}

// PRBadge is the part of a pull request's status a list row shows.
type PRBadge struct {
	Number    int64      `json:"number"`
	URL       string     `json:"url"`
	State     *string    `json:"state"`
	IsDraft   bool       `json:"is_draft"`
	Checks    *string    `json:"checks"`
	Mergeable *string    `json:"mergeable"`
	CheckedAt *time.Time `json:"checked_at"`
	Watching  bool       `json:"watching"`
}

// Image is an image attached to a task description or a comment. The file is
// stored outside the database and the ID (SHA-256 plus extension) names it.
type Image struct {
	ID        string `json:"id"`
	MediaType string `json:"media_type"`
	// Data is the file, base64 in JSON. Only snapshots carry it.
	Data []byte `json:"data,omitempty"`
}

// Comment is a note attached to a task.
type Comment struct {
	ID        string    `json:"id"`
	TaskID    string    `json:"task_id"`
	Body      string    `json:"body"`
	Actor     string    `json:"actor"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Images    []Image   `json:"images"`
}

// PullRequest is a pull request recorded on a task.
type PullRequest struct {
	ID        string    `json:"id"`
	TaskID    string    `json:"task_id"`
	URL       string    `json:"url"`
	Number    int64     `json:"number"`
	Branch    string    `json:"branch"`
	AgentID   string    `json:"agent_id"`
	Actor     string    `json:"actor"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// The fields below are the last GitHub status seen by the watcher. They
	// are nil until the first check and are not part of exports.
	State      *string    `json:"state"`
	IsDraft    bool       `json:"is_draft"`
	Checks     *string    `json:"checks"`
	Mergeable  *string    `json:"mergeable"`
	CheckedAt  *time.Time `json:"checked_at"`
	WatchUntil *time.Time `json:"watch_until"`
	// Watching is computed when the row is loaded: WatchUntil is in the future.
	Watching bool `json:"watching"`
	// HeadSHA and Reaction are bookkeeping for the watcher's reactions to CI
	// results and conflicts. They are not part of the API or exports.
	HeadSHA  string     `json:"-"`
	Reaction PRReaction `json:"-"`
}

// PRReaction is what milepost remembers about its reactions to one pull request:
// which commit it asked GitHub to rerun, how often it asked the agent to fix
// CI or resolve conflicts, and how long to keep watching.
type PRReaction struct {
	RerunSHA           string
	FixRequests        int
	ResolveRequests    int
	ResolveRequestedAt *time.Time
	ResolveHead        string
	StaleConflictReads int
	// FixRequestedAt, FixHead and StaleFixReads mirror the resolve fields for
	// the last fix request: when it was sent, the head commit it was sent for,
	// and the readings of that head still failing after the agent's turn ended.
	FixRequestedAt *time.Time
	FixHead        string
	StaleFixReads  int
	HoldUntil      *time.Time
}

// PullRequestSnapshot is a pull request as exported and imported. It has no
// status fields: status is refetched from GitHub, and requiring it would
// reject snapshots made before it existed.
type PullRequestSnapshot struct {
	ID        string    `json:"id"`
	TaskID    string    `json:"task_id"`
	URL       string    `json:"url"`
	Number    int64     `json:"number"`
	Branch    string    `json:"branch"`
	AgentID   string    `json:"agent_id"`
	Actor     string    `json:"actor"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Stages of a recorded branch, derived from git (see internal/gitstate).
const (
	BranchStageBranch = "branch" // exists or recorded, not merged into main
	BranchStageMerged = "merged" // merged into the local main
	BranchStagePushed = "pushed" // the merge is in origin/main
)

// BranchMerge is how far a recorded branch got. It is computed on read, never
// from the client. Error is set when git could not tell, and the stage is then
// "branch".
type BranchMerge struct {
	Stage       string `json:"stage"`
	MergeCommit string `json:"merge_commit"`
	Tip         string `json:"tip"`
	// Known is false when neither the branch nor a recorded SHA could be found.
	Known bool   `json:"known"`
	Error string `json:"error,omitempty"`
	// Review is the owner's mark on the merge commit, filled on read. It is
	// absent when the branch is not merged or the commit has no mark.
	Review *MergedReview `json:"review,omitempty" required:"false"`
	// OwnerMerged is true when the owner made the merge with Merge or Merge
	// and finish, so it needs no review. Filled on read like Review.
	OwnerMerged bool `json:"owner_merged,omitempty" required:"false"`
}

// TaskBranch is a branch recorded on a task.
type TaskBranch struct {
	ID        string      `json:"id"`
	TaskID    string      `json:"task_id"`
	Branch    string      `json:"branch"`
	HeadSHA   string      `json:"head_sha"`
	AgentID   string      `json:"agent_id"`
	Actor     string      `json:"actor"`
	CreatedAt time.Time   `json:"created_at"`
	UpdatedAt time.Time   `json:"updated_at"`
	Merge     BranchMerge `json:"merge"`
	// Base is where the branch was cut from; nil when git cannot tell.
	Base *BranchBase `json:"base,omitempty"`
	// Check is the last auto-merge check milepost ran for the branch; nil when
	// none ran.
	Check *BranchCheck `json:"check,omitempty"`
}

// Outcomes of an auto-merge check (BranchCheck.Outcome).
const (
	// CheckPassed: the branch merged into main and the command exited 0.
	CheckPassed = "passed"
	// CheckSkipped: a documentation-only change, the command did not run.
	// It counts as passed.
	CheckSkipped = "skipped"
	// CheckFailed: the merge failed, the command failed or timed out, or the
	// project has no command for a change that needs one.
	CheckFailed = "failed"
)

// BranchCheck is the result of the auto-merge check of one branch tip: milepost
// merged the tip into main in a throwaway worktree and ran the project's
// check command there (gated auto-merge design, section 4).
type BranchCheck struct {
	SHA      string `json:"sha" doc:"Branch tip the check ran for"`
	Outcome  string `json:"outcome" enum:"passed,skipped,failed"`
	Reason   string `json:"reason" doc:"One line on why the check passed, was skipped or failed"`
	Command  string `json:"command" doc:"Command run; empty when it did not run"`
	ExitCode int    `json:"exit_code" doc:"Exit status of the command; -1 when it did not run to completion"`
	// LogTail is the end of the merge or command output.
	LogTail    string    `json:"log_tail"`
	FinishedAt time.Time `json:"finished_at"`
	// Stale is computed on read: the branch tip moved since the check, so the
	// result no longer applies.
	Stale bool `json:"stale" doc:"The branch tip moved since the check; the result does not apply"`
}

// Passed reports whether the check lets the branch through: it passed or was
// skipped, for the tip it ran on. A stale result never passes.
func (c *BranchCheck) Passed() bool {
	return c != nil && !c.Stale && (c.Outcome == CheckPassed || c.Outcome == CheckSkipped)
}

// TaskBranchSnapshot is a branch as exported and imported. The merge state is
// recomputed from git after a restore, except for the final merge commit.
type TaskBranchSnapshot struct {
	ID          string    `json:"id"`
	TaskID      string    `json:"task_id"`
	Branch      string    `json:"branch"`
	HeadSHA     string    `json:"head_sha"`
	AgentID     string    `json:"agent_id"`
	Actor       string    `json:"actor"`
	MergeCommit string    `json:"merge_commit"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// RecordBranchInput records a branch on a task. An empty HeadSHA or AgentID
// keeps the stored value when the same branch is recorded again.
type RecordBranchInput struct {
	Branch  string `json:"branch"`
	HeadSHA string `json:"head_sha,omitempty"`
	AgentID string `json:"agent_id,omitempty"`
}

// Project integration modes.
const (
	IntegrationPR         = "pr"
	IntegrationLocalMerge = "local-merge"
)

// ValidIntegration reports whether s is a known integration mode.
func ValidIntegration(s string) bool { return s == IntegrationPR || s == IntegrationLocalMerge }

// Merge methods of `gh pr merge`.
const (
	MergeMethodMerge  = "merge"
	MergeMethodSquash = "squash"
	MergeMethodRebase = "rebase"
)

// Auto-merge modes of a project.
const (
	AutoMergeOff       = "off"
	AutoMergeDocsTests = "docs_tests"
	AutoMergeCode      = "code"
)

// ValidAutoMerge reports whether s is an auto-merge mode. Empty is not one.
func ValidAutoMerge(s string) bool {
	return s == AutoMergeOff || s == AutoMergeDocsTests || s == AutoMergeCode
}

// Sources of the auto-merge check (gate 7) of a project.
const (
	CheckSourceCommand  = "command"
	CheckSourceGitHubCI = "github_ci"
)

// ValidCheckSource reports whether s is an auto-merge check source. Empty is
// not one.
func ValidCheckSource(s string) bool {
	return s == CheckSourceCommand || s == CheckSourceGitHubCI
}

// ValidMergeMethod reports whether s is a merge method. Empty is not one:
// callers that accept "unset" test for it first.
func ValidMergeMethod(s string) bool {
	return s == MergeMethodMerge || s == MergeMethodSquash || s == MergeMethodRebase
}

// PRCheck is one GitHub status reading of a pull request.
type PRCheck struct {
	State     string
	IsDraft   bool
	Checks    string
	Mergeable string
	// HeadSHA and BaseRef are the head commit and the base branch name.
	HeadSHA string
	BaseRef string
	// FailedRuns are the IDs of the GitHub Actions runs with a failing check
	// run of the head commit, deduplicated, ascending.
	FailedRuns []int64
	// Running is true while any check is still pending or in progress. It is
	// not stored: a failing rollup with Running set is not a CI completion,
	// so the watcher stores the effective checks ("pending") for such a
	// reading and a stored previous reading always has Running false.
	Running bool
}

// Pull request states, check rollups and mergeability as stored.
const (
	PRStateOpen   = "OPEN"
	PRStateClosed = "CLOSED"
	PRStateMerged = "MERGED"

	PRChecksPassing = "passing"
	PRChecksFailing = "failing"
	PRChecksPending = "pending"
	PRChecksNone    = "none"

	PRMergeable    = "MERGEABLE"
	PRConflicting  = "CONFLICTING"
	PRMergeUnknown = "UNKNOWN"
)

// DefaultPRWatchMinutes is how long a pull request is watched after it is
// linked when no setting overrides it. MaxPRWatchMinutes caps the setting.
const (
	DefaultPRWatchMinutes = 30
	MaxPRWatchMinutes     = 240
)

// DefaultAgentEventsRetentionDays is how many days after a session ended the
// long text of its events is kept. 0 keeps it for ever; the setting is capped
// at MaxAgentEventsRetentionDays.
const (
	DefaultAgentEventsRetentionDays = 90
	MaxAgentEventsRetentionDays     = 3650
)

// LinkPullRequestInput records a pull request on a task. Empty Branch and
// AgentID keep the values already stored when the same URL is recorded again.
type LinkPullRequestInput struct {
	URL     string `json:"url"`
	Branch  string `json:"branch,omitempty"`
	AgentID string `json:"agent_id,omitempty"`
}

// Relation links two tasks.
type Relation struct {
	TaskAID   string    `json:"task_a_id"`
	TaskBID   string    `json:"task_b_id"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
}

// Prerequisite is a task that blocks another one. Branch and HeadSHA are its
// newest recorded branch with a head SHA, empty while there is none.
type Prerequisite struct {
	DisplayID string `json:"display_id"`
	Title     string `json:"title"`
	Category  string `json:"category"`
	Branch    string `json:"branch"`
	HeadSHA   string `json:"head_sha"`
}

// Open reports whether the prerequisite is still unfinished.
func (p Prerequisite) Open() bool {
	return p.Category != "done" && p.Category != "canceled"
}

// RelatedTask is a task as seen from the other end of a Relation.
type RelatedTask struct {
	DisplayID string `json:"display_id"`
	Title     string `json:"title"`
	Kind      string `json:"kind"`
}

// Activity records one field change on a task.
type Activity struct {
	ID       string    `json:"id"`
	TaskID   string    `json:"task_id"`
	Actor    string    `json:"actor"`
	At       time.Time `json:"at"`
	Field    string    `json:"field"`
	OldValue *string   `json:"old_value"`
	NewValue *string   `json:"new_value"`
}

// Event is a change notification published to subscribers.
type Event struct {
	ID        string          `json:"id"`
	At        time.Time       `json:"at"`
	Type      string          `json:"type"`
	ProjectID string          `json:"project_id"`
	TaskID    *string         `json:"task_id"`
	Actor     string          `json:"actor"`
	Payload   json.RawMessage `json:"payload"`
}

// TaskDetail is a task with its related data.
type TaskDetail struct {
	Task
	// Images are the images attached to the description.
	Images   []Image       `json:"images"`
	Parent   *Task         `json:"parent"`
	Children []Task        `json:"children"`
	Related  []RelatedTask `json:"related"`
	Comments []Comment     `json:"comments"`
	Activity []Activity    `json:"activity"`
	// Refinements are the refine runs on the task, newest first.
	Refinements []Refinement `json:"refinements"`
	// PullRequests are the pull requests recorded on the task, oldest first.
	PullRequests []PullRequest `json:"pull_requests"`
	// Branches are the branches recorded on the task, oldest first, each with
	// its merge state computed on read.
	Branches []TaskBranch `json:"branches"`
	// AgentSessions are the task's agent sessions without events, newest first.
	AgentSessions []AgentSession `json:"agent_sessions"`
	// ScheduleTemplate is set when the task is the template of a schedule.
	// omitempty because Huma emits a pointer to a struct as a required, non-null
	// property, which the generated TypeScript would then enforce on every
	// fixture and reader.
	ScheduleTemplate *TaskScheduleTemplate `json:"schedule_template,omitempty"`
	// ScheduleRun is set when a schedule created the task.
	ScheduleRun *TaskScheduleRun `json:"schedule_run,omitempty"`
}

// Snippet markers wrap matched terms in SearchHit.Snippet. Control characters
// are used because FTS5's usual brackets collide with Markdown and titles
// like "[WIP]".
const (
	SnippetStart = "\x02"
	SnippetEnd   = "\x03"
)

var snippetStripper = strings.NewReplacer(SnippetStart, "", SnippetEnd, "")

// StripSnippetMarkers removes the match markers for plain-text consumers.
func StripSnippetMarkers(s string) string { return snippetStripper.Replace(s) }

// SearchHit is one full-text search result.
type SearchHit struct {
	Task    Task   `json:"task"`
	Snippet string `json:"snippet"`
}

// PlainSearchHits returns copies of hits with the snippet markers removed,
// for MCP and CLI output. Only the HTTP API keeps them, for the web UI.
func PlainSearchHits(hits []SearchHit) []SearchHit {
	out := make([]SearchHit, len(hits))
	for i, h := range hits {
		h.Snippet = StripSnippetMarkers(h.Snippet)
		out[i] = h
	}
	return out
}

// SearchResponse is the body of GET /api/v1/search.
type SearchResponse struct {
	Hits []SearchHit `json:"hits"`
}

// SnapshotVersion is the snapshot format version this build writes. Import
// also accepts version 1, which lacks the project refine fields, and version
// 2, which lacks pull requests.
const SnapshotVersion = 3

// Snapshot is a full export of the database. Events are not included.
type Snapshot struct {
	Version    int               `json:"version"`
	ExportedAt time.Time         `json:"exported_at"`
	Projects   []ProjectSnapshot `json:"projects"`
	Relations  []Relation        `json:"relations"`
	// WorkKinds are the server-wide work kinds. Snapshots written before they
	// existed lack the key.
	WorkKinds []WorkKind `json:"work_kinds,omitempty"`
	// SavedFilters are the saved task-list filters. Older snapshots lack the key.
	SavedFilters []SavedFilter `json:"saved_filters,omitempty"`
}

// ProjectSnapshot is a project with everything that belongs to it.
type ProjectSnapshot struct {
	Project
	TaskTypes  []TaskType     `json:"task_types"`
	Statuses   []Status       `json:"statuses"`
	Milestones []Milestone    `json:"milestones"`
	Labels     []Label        `json:"labels"`
	Tasks      []TaskSnapshot `json:"tasks"`
	// Schedules and ScheduleRuns are absent from snapshots written before
	// schedules existed.
	Schedules    []Schedule    `json:"schedules"`
	ScheduleRuns []ScheduleRun `json:"schedule_runs"`
	// TaskAliases are the old numbers in this project of tasks that moved
	// out of it. Snapshots written before moves existed lack the key.
	TaskAliases []TaskAlias `json:"task_aliases,omitempty"`
	// MergeReviews are the owner's marks on merge commits of the project's
	// main branch. Snapshots written before marks existed lack the key.
	MergeReviews []MergeReviewSnapshot `json:"merge_reviews,omitempty"`
	// AutoMerges are the merge commits the gated auto-merge made. Snapshots
	// written before the Merged view marked them lack the key.
	AutoMerges []AutoMergeSnapshot `json:"auto_merges,omitempty"`
	// OwnerMerges are the merge commits the owner made with Merge or Merge
	// and finish. Snapshots written before they were recorded lack the key.
	OwnerMerges []AutoMergeSnapshot `json:"owner_merges,omitempty"`
}

// AutoMergeSnapshot is a merge commit made by the auto-merge.
type AutoMergeSnapshot struct {
	MergeCommit string    `json:"merge_commit"`
	CreatedAt   time.Time `json:"created_at"`
}

// MergeReviewSnapshot is a MergedReview with the merge commit it marks.
type MergeReviewSnapshot struct {
	MergeCommit string `json:"merge_commit"`
	MergedReview
}

// UnmarshalJSON defaults refine_auto_apply, refine_analysis_enabled, refine_review_to_todo, merged_review_enabled, inbox_auto_move and inbox_auto_sort to true and agent_local_files to
// DefaultAgentLocalFiles when the key is missing, so snapshots written before
// the settings existed import the same as a migrated project.
func (p *ProjectSnapshot) UnmarshalJSON(b []byte) error {
	type plain ProjectSnapshot // drops this method to avoid recursion
	v := plain{Project: Project{RefineAutoApply: true, RefineAnalysisEnabled: true, RefineReviewToTodo: true, MergedReviewEnabled: true, InboxAutoMove: true, InboxAutoSort: true, AgentLocalFiles: slices.Clone(DefaultAgentLocalFiles), Integration: IntegrationPR}}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*p = ProjectSnapshot(v)
	return nil
}

// TaskSnapshot is a task with its comments, activity and pull requests.
type TaskSnapshot struct {
	Task
	Images       []Image               `json:"images"`
	Comments     []Comment             `json:"comments"`
	Activity     []Activity            `json:"activity"`
	PullRequests []PullRequestSnapshot `json:"pull_requests"`
	Branches     []TaskBranchSnapshot  `json:"branches"`
}

// TaskAlias is a number a task had in a project before it moved to another
// one. The old display ID resolves to the task through it.
type TaskAlias struct {
	Number    int64     `json:"number"`
	TaskID    string    `json:"task_id"`
	CreatedAt time.Time `json:"created_at"`
}

// PRStatusText describes the last GitHub status seen for a pull request, for
// text output (CLI, MCP). It is empty until the first check.
func PRStatusText(p PullRequest, loc *time.Location) string {
	if p.CheckedAt == nil {
		return ""
	}
	var parts []string
	switch {
	case p.State != nil && *p.State == PRStateMerged:
		parts = append(parts, "merged")
	case p.State != nil && *p.State == PRStateClosed:
		parts = append(parts, "closed")
	default:
		if p.IsDraft {
			parts = append(parts, "draft")
		} else if p.State != nil {
			parts = append(parts, strings.ToLower(*p.State))
		}
		if p.Checks != nil && *p.Checks != PRChecksNone {
			parts = append(parts, "checks "+*p.Checks)
		}
		if p.Mergeable != nil {
			switch *p.Mergeable {
			case PRMergeable:
				parts = append(parts, "mergeable")
			case PRConflicting:
				parts = append(parts, "conflicts")
			case PRMergeUnknown:
				parts = append(parts, "checking mergeability")
			}
		}
	}
	at := "checked " + p.CheckedAt.In(loc).Format("2006-01-02 15:04")
	if len(parts) == 0 {
		return at
	}
	return fmt.Sprintf("%s (%s)", strings.Join(parts, ", "), at)
}

// BranchStatusText describes how far a recorded branch got, for text output
// (CLI, MCP): the merge stage, the merge commit when there is one, and why git
// could not tell when that is the case.
func BranchStatusText(b TaskBranch) string { return mergeStatusText(b.Merge) }

// ProjectBranchStatusText is BranchStatusText for a row of the project overview.
func ProjectBranchStatusText(b ProjectBranch) string {
	if !b.Exists {
		return mergeStatusText(b.Merge) + ", branch deleted"
	}
	return mergeStatusText(b.Merge)
}

// BranchBaseText says where a branch was cut from, for text output.
func BranchBaseText(b BranchBase) string {
	out := b.Branch
	if len(b.TaskIDs) > 0 {
		out += " (" + strings.Join(b.TaskIDs, ", ") + ")"
	}
	if b.Commit != "" {
		c := b.Commit
		if len(c) > 7 {
			c = c[:7]
		}
		out += " at " + c
	}
	return out
}

func mergeStatusText(m BranchMerge) string {
	switch {
	case m.Error != "":
		return "unknown (" + m.Error + ")"
	case !m.Known:
		return "not found in the repository"
	}
	short := func(s string) string {
		if len(s) > 7 {
			return s[:7]
		}
		return s
	}
	switch m.Stage {
	case BranchStageMerged, BranchStagePushed:
		out := m.Stage
		if m.MergeCommit != "" {
			out += " (" + short(m.MergeCommit) + ")"
		}
		return out
	}
	if m.Tip != "" {
		return "not merged (tip " + short(m.Tip) + ")"
	}
	return "not merged"
}

// BranchBase is where a branch was cut from: main, or another branch whose
// commits it builds on (a task that depends on an unmerged prerequisite).
type BranchBase struct {
	// Branch is "main" or the name of the other local branch.
	Branch string `json:"branch"`
	// Commit is the fork point, a full SHA.
	Commit string `json:"commit"`
	// TaskIDs are the tasks that recorded Branch, when it is not main.
	TaskIDs []string `json:"task_ids"`
}

// ProjectBranchTask is a task that recorded a branch.
type ProjectBranchTask struct {
	DisplayID string `json:"display_id"`
	Title     string `json:"title"`
	RecordID  string `json:"record_id"`
}

// ProjectBranch is one row of the project branch overview: a local branch of
// the project's repository, or a recorded branch that no longer exists.
type ProjectBranch struct {
	Name string `json:"name"`
	// Exists is false for a recorded branch that was deleted, typically after
	// its merge. Tip is then the recorded SHA.
	Exists bool   `json:"exists"`
	Tip    string `json:"tip"`
	// Subject is the first line of the tip commit message.
	Subject     string      `json:"subject"`
	CommittedAt *time.Time  `json:"committed_at"`
	Base        *BranchBase `json:"base,omitempty"`
	// Merge is the same judgement as for a recorded branch. The stage is
	// "branch" when git could not tell.
	Merge BranchMerge `json:"merge"`
	// Worktree is the path of a worktree that has the branch checked out.
	Worktree string              `json:"worktree"`
	Tasks    []ProjectBranchTask `json:"tasks"`
}

// ProjectBranches is one page of the branch overview of a project. Error is a
// note for the screen, never a failed response. NextCursor is empty on the
// last page.
type ProjectBranches struct {
	RepoPath   string          `json:"repo_path"`
	Branches   []ProjectBranch `json:"branches"`
	NextCursor string          `json:"next_cursor"`
	Error      string          `json:"error,omitempty"`
}

// GraphCommit is one commit of the branch graph.
type GraphCommit struct {
	SHA string `json:"sha"`
	// Parents are full SHAs, first parent first. Some may lie outside the graph.
	Parents     []string  `json:"parents"`
	Subject     string    `json:"subject"`
	CommittedAt time.Time `json:"committed_at"`
	// Tasks are what milepost recorded for this commit (its pull request, the
	// branch it merges, or the merge commit of a branch), except those already
	// on a label of the commit.
	Tasks []ProjectBranchTask `json:"tasks"`
	// PullRequests are recorded pull requests named as #N in the subject.
	PullRequests []GraphPullRequest `json:"pull_requests"`
}

// GraphPullRequest is a pull request of the project named in a commit subject.
type GraphPullRequest struct {
	Number int64  `json:"number"`
	URL    string `json:"url"`
}

// BranchGraph is the commit graph of a project's local branches, newest
// first in topological order. Branches are the labels on its commits;
// Unplaced are recorded branches that are gone and whose commit is not in
// the graph, with their merge state not judged. Error is a note for the
// screen, never a failed response.
type BranchGraph struct {
	RepoPath string `json:"repo_path"`
	// WebURL is the web address of the repository's origin, "" when unknown.
	WebURL  string        `json:"web_url"`
	Commits []GraphCommit `json:"commits"`
	// Truncated tells that older commits exist behind the last one.
	Truncated bool            `json:"truncated"`
	Branches  []ProjectBranch `json:"branches"`
	Unplaced  []ProjectBranch `json:"unplaced"`
	// Tags are the Git tags of the repository. The screen puts each on the
	// commit with its SHA, if that commit is in Commits.
	Tags  []GraphTag `json:"tags"`
	Error string     `json:"error,omitempty"`
}

// GraphTag is a Git tag. SHA is the commit it points at: an annotated tag is
// resolved to the commit behind the tag object.
type GraphTag struct {
	Name string `json:"name"`
	SHA  string `json:"sha"`
}

// Kinds of changed files in a merge, in the order MergedItem.Kinds lists them.
const (
	MergedKindInstruction = "instruction"
	MergedKindDocs        = "docs"
	MergedKindWeb         = "web"
	MergedKindGo          = "go"
	MergedKindOther       = "other"
)

// MergedDiff is the size of a merge against its first parent.
type MergedDiff struct {
	Files     int `json:"files"`
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
}

// MergedRisk is the sort key of the merged list. It is compared field by
// field in the order of the fields, true or larger meaning riskier. It is a
// tuple and not a score so that nobody has to tune weights.
type MergedRisk struct {
	// Instruction: a changed file matches the instruction globs.
	Instruction bool `json:"instruction"`
	// NoTask: nobody recorded why the merge was made.
	NoTask bool `json:"no_task"`
	// Changes is additions plus deletions.
	Changes int `json:"changes"`
	// NotDocsOnly: the merge changes more than documentation.
	NotDocsOnly bool `json:"not_docs_only"`
}

// Reasons a merge needs a review (MergedItem.ReviewReasons).
const (
	ReviewReasonAutoMerged    = "auto_merged"
	ReviewReasonOutsideFinish = "outside_finish"
	ReviewReasonNoTask        = "no_task"
	ReviewReasonInstruction   = "instruction"
)

// Verdicts of a MergedReview.
const (
	MergedVerdictOK      = "ok"
	MergedVerdictProblem = "problem"
)

// MergedReview is the owner's mark on a merge commit. It never changes a task.
type MergedReview struct {
	Verdict   string    `json:"verdict" enum:"ok,problem"`
	Note      string    `json:"note"`
	Actor     string    `json:"actor"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// PutMergedReviewInput sets the mark on a merge commit, replacing one that is
// there.
type PutMergedReviewInput struct {
	Verdict string `json:"verdict" enum:"ok,problem"`
	Note    string `json:"note,omitempty" required:"false" maxLength:"10000" doc:"What went wrong, in the owner's words"`
}

// MergedItem is one merge commit on the main branch.
type MergedItem struct {
	SHA      string    `json:"sha"`
	Subject  string    `json:"subject"`
	MergedAt time.Time `json:"merged_at"`
	// Tasks and PullRequests are resolved like those of a graph commit. No
	// task is a valid state.
	Tasks        []ProjectBranchTask `json:"tasks"`
	PullRequests []GraphPullRequest  `json:"pull_requests"`
	// Branch is the merged branch named in the subject, "" when unreadable.
	Branch string     `json:"branch"`
	Diff   MergedDiff `json:"diff"`
	// Kinds are the classes of the changed files, in a fixed order.
	Kinds []string `json:"kinds"`
	// InstructionFiles are the changed paths that match the instruction globs.
	InstructionFiles []string   `json:"instruction_files"`
	Risk             MergedRisk `json:"risk"`
	// Review is the saved mark, absent when there is none.
	Review *MergedReview `json:"review,omitempty" required:"false"`
	// AutoMerged is true when the gated auto-merge made this merge.
	AutoMerged bool `json:"auto_merged"`
	// OwnerMerged is true when the owner made the merge with Merge or Merge
	// and finish: they looked at it before merging, so it needs no review.
	OwnerMerged bool `json:"owner_merged"`
	// ReviewReasons say why the merge needs a review, in a fixed order, and are
	// empty when OwnerMerged. Values: auto_merged, outside_finish, no_task,
	// instruction.
	ReviewReasons []string `json:"review_reasons" enum:"auto_merged,outside_finish,no_task,instruction"`
	RevertCommand string   `json:"revert_command"`
}

// MergedList is the merges of a date range, riskiest first. Error is a note
// for the screen, never a failed response.
type MergedList struct {
	RepoPath string `json:"repo_path"`
	// From and To are the days used (YYYY-MM-DD, server time zone), both inclusive.
	From  string       `json:"from"`
	To    string       `json:"to"`
	Items []MergedItem `json:"items"`
	Error string       `json:"error,omitempty"`
}

// PreventionDraft is a filled-in new task for a problem found in a merge. It
// is only a proposal: nothing is created until a client saves it with the
// task create endpoint, passing RelatedTo as related_to.
type PreventionDraft struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// RelatedTo are the display IDs of the tasks the merge was made for.
	RelatedTo []string `json:"related_to"`
}
