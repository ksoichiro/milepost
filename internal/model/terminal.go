package model

import (
	"strings"
	"time"
)

// The states of a terminal. It is starting until its host has asked for work
// the first time.
const (
	TerminalStarting = "starting"
	TerminalRunning  = "running"
	TerminalEnded    = "ended"
)

// MaxOpenTerminals is how many terminals may be open at once. Each keeps its
// last output in the server's memory.
const MaxOpenTerminals = 10

// TerminalTokenPrefix starts the token of a terminal's host.
const TerminalTokenPrefix = "mptt_" //nolint:gosec // the prefix, not a token

// IsTerminalToken tells the token of a terminal's host from the other kinds by
// its form. It does not say that the token is valid.
func IsTerminalToken(token string) bool { return strings.HasPrefix(token, TerminalTokenPrefix) }

// Terminal is a shell the owner opened from the web UI, in the worktree of a
// session or in the repository of a project.
type Terminal struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Project   string `json:"project" doc:"Prefix of the project"`
	SessionID string `json:"session_id,omitempty"`
	TaskID    string `json:"task_id,omitempty" doc:"Display ID of the session's task"`
	RunnerID  string `json:"runner_id"`
	Runner    string `json:"runner" doc:"Name of the machine, local for the server's own"`
	Dir       string `json:"dir"`
	State     string `json:"state" enum:"starting,running,ended"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	EndReason string `json:"end_reason,omitempty"`
	// Silent is filled in by the server: whether its host has not been heard of
	// for a while.
	Silent    bool       `json:"silent" doc:"The machine has not answered for a while"`
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

// TerminalCreate is what the store needs for a new terminal.
type TerminalCreate struct {
	ProjectID, SessionID, RunnerID, Dir string
}

// TerminalOpen asks for a terminal in one place.
type TerminalOpen struct {
	SessionID string `json:"session_id,omitempty" doc:"Open it in the worktree of this agent session"`
	Project   string `json:"project,omitempty" doc:"Open it in the repository of the project with this prefix"`
	Cols      int    `json:"cols,omitempty" minimum:"0" maximum:"1000"`
	Rows      int    `json:"rows,omitempty" minimum:"0" maximum:"1000"`
}

// TerminalEvent is one thing the host of a terminal has to do. Data is written
// to the shell, Cols and Rows set the size, Close ends the shell.
type TerminalEvent struct {
	Seq   int64  `json:"seq"`
	Data  []byte `json:"data,omitempty"`
	Cols  int    `json:"cols,omitempty"`
	Rows  int    `json:"rows,omitempty"`
	Close bool   `json:"close,omitempty"`
}

// TerminalPoll asks for the events after a number. The numbers start again with
// each server process, which Epoch tells apart.
type TerminalPoll struct {
	Epoch string `json:"epoch,omitempty"`
	After int64  `json:"after,omitempty" minimum:"0"`
	Wait  int    `json:"wait,omitempty" minimum:"0" maximum:"60" doc:"Seconds to wait for an event"`
}

// TerminalPollReply is the answer to TerminalPoll.
type TerminalPollReply struct {
	Epoch  string          `json:"epoch"`
	Events []TerminalEvent `json:"events"`
	// Next is the offset of the output the server wants next. A server that has
	// started again wants all that is left.
	Next int64 `json:"next"`
}

// TerminalOutput is output of the shell. Offset counts the bytes since it
// started. Output with another Epoch than the server's is not taken, so that a
// server that has started again first gets what is left from before.
type TerminalOutput struct {
	Epoch  string `json:"epoch,omitempty"`
	Offset int64  `json:"offset" minimum:"0"`
	Data   []byte `json:"data" maxLength:"262144"`
}

// TerminalOutputReply says which offset the server wants next.
type TerminalOutputReply struct {
	Epoch string `json:"epoch"`
	Next  int64  `json:"next"`
}

// TerminalExit says how the shell ended.
type TerminalExit struct {
	Code  int    `json:"code"`
	Error string `json:"error,omitempty" maxLength:"2000"`
}
