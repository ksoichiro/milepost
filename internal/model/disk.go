package model

// States of a worktree's branch on the disk screen: whether deleting the
// worktree and the branch could lose work.
const (
	BranchMerged    = "merged"     // a merge commit on main or origin/main holds it
	BranchPRMerged  = "pr_merged"  // its tip is the head of a merged pull request
	BranchContained = "contained"  // no commits outside main, and no merge commit either
	BranchNotMerged = "not_merged" // has commits that are not in main
	BranchUnknown   = "unknown"    // git could not tell
)

// WorktreeSession is the newest agent session that owns a worktree path, with
// the task it belongs to. It feeds the disk screen.
type WorktreeSession struct {
	SessionID     string `json:"id"`
	TaskID        string `json:"-"`
	TaskDisplayID string `json:"task_display_id" doc:"Empty for a chat"`
	TaskTitle     string `json:"task_title"`
	TaskStatus    string `json:"task_status"`
	// TaskStatusCategory gives TaskStatus its meaning, as names differ per project.
	TaskStatusCategory Category   `json:"task_status_category"`
	State              AgentState `json:"state"`
	WorktreePath       string     `json:"-"`
}

// DiskWorktree is one row of the disk screen.
type DiskWorktree struct {
	RunnerID      string           `json:"runner_id" doc:"The machine the worktree is on, local for the server's own"`
	Path          string           `json:"path"`
	ProjectPrefix string           `json:"project_prefix" doc:"Empty for a directory that no project's repository lists"`
	Branch        string           `json:"branch"`
	BranchState   string           `json:"branch_state" enum:"merged,pr_merged,contained,not_merged,unknown," doc:"Whether the branch's commits are in main; empty without a branch"`
	Registered    bool             `json:"registered" doc:"False for a directory under the worktree root that git does not list"`
	SizeBytes     int64            `json:"size_bytes"`
	IgnoredBytes  int64            `json:"ignored_bytes" doc:"The part of size_bytes that git ignores (caches, build output)"`
	Dirty         bool             `json:"dirty" doc:"Uncommitted or untracked changes"`
	CanClean      bool             `json:"can_clean"`
	CanRemove     bool             `json:"can_remove"`
	BlockedReason string           `json:"blocked_reason" doc:"Why an operation is not offered; empty when both are"`
	Session       *WorktreeSession `json:"session,omitempty" required:"false" doc:"The agent session that owns the worktree, left out for none"`
}

// DiskReport is the answer of the disk screen.
type DiskReport struct {
	FreeBytes  uint64         `json:"free_bytes" doc:"Free space of the volume that holds the worktree root"`
	TotalBytes uint64         `json:"total_bytes"`
	Worktrees  []DiskWorktree `json:"worktrees" nullable:"false" doc:"Largest first"`
	Runners    []DiskRunner   `json:"runners,omitempty" required:"false" nullable:"false" doc:"The machines that were looked at, the server's own (local) first. Left out when that is the only one"`
}

// DiskRunner is one machine of the disk screen.
type DiskRunner struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Error      string `json:"error" doc:"Why its worktrees are not listed, for example that it is offline; empty when they are"`
	FreeBytes  uint64 `json:"free_bytes" doc:"Free space of the volume that holds the worktree root; 0 when it is not known"`
	TotalBytes uint64 `json:"total_bytes"`
}
