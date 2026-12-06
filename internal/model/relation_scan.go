package model

import "time"

// States of a RelationScan.
const (
	ScanRunning   = "running"
	ScanSucceeded = "succeeded"
	ScanFailed    = "failed"
)

// MaxRelationCandidates is the most candidates one scan keeps.
const MaxRelationCandidates = 10

// MaxCandidateReason is the longest reason stored for a candidate, in bytes.
const MaxCandidateReason = 600

// RelationScan is one on-demand AI comparison of a task with the other tasks of
// its project.
type RelationScan struct {
	ID      string `json:"id"`
	TaskID  string `json:"task_id"`
	State   string `json:"state" enum:"running,succeeded,failed"`
	Actor   string `json:"actor"`
	Backend string `json:"backend"`
	// Compared is how many tasks the model was shown.
	Compared   int        `json:"compared"`
	Error      string     `json:"error"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	// Candidates are in creation order. Never null.
	Candidates []RelationCandidate `json:"candidates"`
}

// RelationCandidate is a task the model found related to the scanned one. Kind
// is read from the scanned task's side, like the kind of a link request:
// duplicates means the scanned task repeats Other.
type RelationCandidate struct {
	ID        string     `json:"id"`
	ScanID    string     `json:"scan_id"`
	DisplayID string     `json:"display_id" doc:"Display ID of the other task"`
	Title     string     `json:"title" doc:"Current title of the other task"`
	Kind      string     `json:"kind" enum:"related,duplicates,duplicated_by"`
	Reason    string     `json:"reason"`
	Status    string     `json:"status" enum:"pending,linked,dismissed"`
	DecidedAt *time.Time `json:"decided_at"`
	CreatedAt time.Time  `json:"created_at"`
}

// UpdateRelationCandidateInput changes the status of a candidate. linked
// creates the relation; linked is final (unlink the relation to undo it).
type UpdateRelationCandidateInput struct {
	Status string `json:"status" enum:"pending,linked,dismissed"`
}

// ScanTask is one task shown to the model.
type ScanTask struct {
	DisplayID, Title, Body, Status string
	Comments                       []string
	// Category, Priority and Labels are filled for the AI search, which
	// judges by them; the relation scan leaves them empty.
	Category, Priority string
	Labels             []string
}

// ScanInput is what a relation scan reads.
type ScanInput struct {
	Subject ScanTask
	// Others are the project's other tasks that are not linked to Subject yet,
	// most recently updated first.
	Others []ScanTask
}
