package model

// WorktreeSession is the newest agent session that owns a worktree path, with
// the task it belongs to. It feeds the disk screen.
type WorktreeSession struct {
	SessionID     string     `json:"id"`
	TaskID        string     `json:"-"`
	TaskDisplayID string     `json:"task_display_id" doc:"Empty for a chat"`
	TaskTitle     string     `json:"task_title"`
	TaskStatus    string     `json:"task_status"`
	State         AgentState `json:"state"`
	WorktreePath  string     `json:"-"`
}

// DiskWorktree is one row of the disk screen.
type DiskWorktree struct {
	Path          string           `json:"path"`
	ProjectPrefix string           `json:"project_prefix" doc:"Empty for a directory that no project's repository lists"`
	Branch        string           `json:"branch"`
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
}
