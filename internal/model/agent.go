package model

import (
	"encoding/json"
	"time"
)

// AgentState is the state of an agent session (design 4.6).
type AgentState string

const (
	AgentStarting       AgentState = "starting"
	AgentRunning        AgentState = "running"
	AgentRequiresAction AgentState = "requires_action"
	AgentIdle           AgentState = "idle"
	AgentStopped        AgentState = "stopped"
	AgentFailed         AgentState = "failed"
	AgentFinished       AgentState = "finished"
)

// AgentSession is one claude conversation working on a task.
type AgentSession struct {
	ID              string     `json:"id"`
	TaskID          string     `json:"task_id"`
	ClaudeSessionID string     `json:"claude_session_id"`
	WorktreePath    string     `json:"worktree_path"`
	Branch          string     `json:"branch"`
	BaseCommit      string     `json:"base_commit"`
	Model           string     `json:"model"`
	Effort          string     `json:"effort"`
	PermissionMode  string     `json:"permission_mode"`
	State           AgentState `json:"state"`
	StateDetail     string     `json:"state_detail"`
	HostPID         int        `json:"host_pid"`
	HostSeenAt      *time.Time `json:"host_seen_at"`
	Actor           string     `json:"actor"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	// PreviewURL is filled by the server from the worktree's preview and is
	// never stored.
	PreviewURL *string `json:"preview_url"`
}

// AgentEvent is one stored line of a session's conversation. Source is
// "claude", "owner" or "host".
type AgentEvent struct {
	SessionID string          `json:"session_id"`
	Seq       int64           `json:"seq"`
	Source    string          `json:"source"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}

// NewAgentSession holds the values chosen when a session is created.
type NewAgentSession struct {
	ClaudeSessionID string
	WorktreePath    string
	Branch          string
	BaseCommit      string
	Model           string
	Effort          string
	PermissionMode  string
}

// AgentSessionUpdate changes the fields that are set. HostSeenAt and
// FinishedAt are set to the given time.
type AgentSessionUpdate struct {
	State        *AgentState
	StateDetail  *string
	HostPID      *int
	HostSeenAt   *time.Time
	WorktreePath *string
	Branch       *string
	BaseCommit   *string
	FinishedAt   *time.Time
}
