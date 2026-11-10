package model

import "time"

// Decisions of an inbox sort.
const (
	SortMove = "move"
	SortStay = "stay"
)

// What became of an inbox sort that succeeded.
const (
	// SortMoved: the task was moved to the chosen project.
	SortMoved = "moved"
	// SortStayed: the task stays in the inbox with its candidates.
	SortStayed = "stayed"
	// SortRefused: the move rules refused the chosen project.
	SortRefused = "refused"
	// SortDiscarded: the task left the inbox or closed while the run went, so
	// nothing was changed.
	SortDiscarded = "discarded"
)

// How far the read step got with the links of the task.
const (
	SortReadNone        = "none"
	SortReadUnavailable = "unavailable"
	SortReadDone        = "read"
	SortReadUnread      = "unread"
	SortReadFailed      = "failed"
)

// Limits on what a sort stores and shows.
const (
	MaxSortCandidates     = 5
	MaxSortReason         = 600
	MaxSortReadText       = 16 << 10
	SortProjectTaskTitles = 30
)

// SortCommentPrefix starts every comment an inbox sort writes, so later runs
// leave them out of their prompt.
const SortCommentPrefix = "Inbox sort: "

// SortCandidate is a project the run offers for the task.
type SortCandidate struct {
	Project string `json:"project" doc:"Project prefix"`
	Reason  string `json:"reason"`
}

// InboxSort is one AI run that rewrites an inbox task and picks its project.
type InboxSort struct {
	ID        string  `json:"id"`
	TaskID    string  `json:"task_id"`
	State     string  `json:"state" enum:"running,succeeded,failed"`
	Actor     string  `json:"actor"`
	Backend   string  `json:"backend"`
	BaseTitle string  `json:"base_title"`
	BaseBody  *string `json:"base_body"`
	ReadState string  `json:"read_state" enum:",none,unavailable,read,unread,failed"`
	Decision  string  `json:"decision" enum:",move,stay"`
	// Project is the prefix the run chose for a move, else empty.
	Project string `json:"project"`
	// Candidates are the projects offered when the task stays. A move that
	// was not carried out lists its project first. Never null.
	Candidates    []SortCandidate `json:"candidates"`
	Reason        string          `json:"reason"`
	ProposedTitle string          `json:"proposed_title"`
	ProposedBody  string          `json:"proposed_body"`
	Outcome       string          `json:"outcome" enum:",moved,stayed,refused,discarded"`
	// MovedTo is the task's display ID after the move.
	MovedTo string `json:"moved_to"`
	// Rewritten says whether the title and body were replaced.
	Rewritten   bool       `json:"rewritten"`
	CommentID   *string    `json:"comment_id"`
	ErrorKind   string     `json:"error_kind"`
	ErrorDetail string     `json:"error_detail"`
	CreatedAt   time.Time  `json:"created_at"`
	FinishedAt  *time.Time `json:"finished_at"`
}

// SortProject is a project the sort step may choose.
type SortProject struct {
	Prefix, Name, Description, Instructions string
	// Titles are the titles of its latest open tasks, newest first.
	Titles []string
}

// SortInput is what a sort run reads: the inbox task, in the shape Refine
// reads a task (so images and comments go the same way), and the projects
// it may go to.
type SortInput struct {
	SortID   string
	Language string
	Task     RefineContext
	Projects []SortProject
}

// SortResult is what a run returns, as the store applies it.
type SortResult struct {
	ReadState, ReadText string
	Decision, Project   string
	Candidates          []SortCandidate
	Reason              string
	Title, Body         string
}
