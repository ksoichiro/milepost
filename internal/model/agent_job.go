package model

import (
	"encoding/json"
	"time"
)

// Agent job kinds and states.
const (
	AgentJobFinish = "finish"
	AgentJobStart  = "start"
	// AgentJobMerge stands for a merge without a finish on Remote Runners.
	AgentJobMerge     = "merge"
	AgentJobRunning   = "running"
	AgentJobSucceeded = "succeeded"
	AgentJobFailed    = "failed"
)

// AgentJob is background work on a task, such as merging its pull requests and
// moving it to a status. Merge and Status are the request, Merged,
// KeptWorktrees and Error the result.
type AgentJob struct {
	ID            string     `json:"id"`
	TaskID        string     `json:"task_id"`
	DisplayID     string     `json:"display_id"`
	Kind          string     `json:"kind"`
	State         string     `json:"state"`
	Actor         string     `json:"actor"`
	Merge         []string   `json:"merge" doc:"Pull request URLs to merge"`
	Status        string     `json:"status" doc:"Status name to move the task to; empty for none"`
	SessionID     string     `json:"session_id" doc:"The session a start job brings up; empty for other kinds"`
	Merged        []string   `json:"merged"`
	KeptWorktrees []string   `json:"kept_worktrees"`
	Error         string     `json:"error" doc:"Empty unless the job failed"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at"`
	// Plan is what the worker of the job goes on from after a restart of the
	// server. It is empty for a job that fails with the server.
	Plan json.RawMessage `json:"-"`
}

// AgentJobFilter selects jobs, newest first. A zero Limit means 50.
type AgentJobFilter struct {
	Task  *DisplayID
	State string
	Limit int
}
