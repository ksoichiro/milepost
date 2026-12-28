package model

import (
	"encoding/json"
	"slices"
)

// RunnerAIPayload is the payload of every ai.* job. It is typed input: the
// runner builds the prompt and the command line itself.
type RunnerAIPayload struct {
	// Backend is the CLI to run, claude or codex.
	Backend string `json:"backend"`
	// Model is empty for the default of the CLI.
	Model string `json:"model,omitempty"`
	// TimeoutMS bounds the refine run, counted from its start on the runner.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
	// Context is the task a run is about, for the kinds that show a whole task.
	Context *RunnerTaskContext `json:"context,omitempty"`
	// Input is what the kind needs besides.
	Input json.RawMessage `json:"input,omitempty"`
}

// RunnerTaskContext carries a RefineContext to a runner. The prompt marshals a
// RefineContext as it is, so the fields it must not show are not in its JSON
// and travel here beside it.
type RunnerTaskContext struct {
	RefineContext
	TaskID   string   `json:"task_id"`
	ImageIDs []string `json:"image_ids,omitempty"`
	// CommentRefs has one entry per comment, in the same order.
	CommentRefs []RunnerCommentRef `json:"comment_refs,omitempty"`
	// AttachedIDs are the images the run shows and the runner may fetch.
	AttachedIDs []string `json:"attached_ids,omitempty"`
}

// RunnerCommentRef is what RefineComment leaves out of its JSON.
type RunnerCommentRef struct {
	ID       string   `json:"id"`
	ImageIDs []string `json:"image_ids,omitempty"`
}

// PackRefineContext returns rc in the form that survives JSON. Of the attached
// images only the IDs are kept.
func PackRefineContext(rc RefineContext) RunnerTaskContext {
	out := RunnerTaskContext{RefineContext: rc, TaskID: rc.TaskID, ImageIDs: rc.ImageIDs}
	for _, c := range rc.Comments {
		out.CommentRefs = append(out.CommentRefs, RunnerCommentRef{ID: c.ID, ImageIDs: c.ImageIDs})
	}
	for id := range rc.Attached {
		out.AttachedIDs = append(out.AttachedIDs, id)
	}
	slices.Sort(out.AttachedIDs)
	return out
}

// Unpack returns the RefineContext, without the bytes of the images.
func (c RunnerTaskContext) Unpack() RefineContext {
	rc := c.RefineContext
	rc.TaskID, rc.ImageIDs, rc.Attached = c.TaskID, c.ImageIDs, nil
	rc.Comments = slices.Clone(rc.Comments)
	for i := range rc.Comments {
		if i < len(c.CommentRefs) {
			rc.Comments[i].ID, rc.Comments[i].ImageIDs = c.CommentRefs[i].ID, c.CommentRefs[i].ImageIDs
		}
	}
	return rc
}

// RunnerWork is a piece of work that runs through the queue, stored until it
// is final so that a restarted server can go on with it. Its jobs have keys
// that begin with Key and a slash.
type RunnerWork struct {
	Key string
	// State is what the owner of the work needs to go on.
	State json.RawMessage
	// Running and Backend are those of the record the work is about, a
	// refinement for example. They are read, not saved.
	Running bool
	Backend string
}

// Kinds of runner work, the part of the key before the ID.
const (
	RunnerWorkRefinement = "refinement"
	RunnerWorkAnalysis   = "analysis"
	RunnerWorkScan       = "scan"
	RunnerWorkSearch     = "search"
	RunnerWorkSort       = "sort"
)

// RunnerChoice says where a job would run now.
type RunnerChoice struct {
	// Queued is false when no runner list is set: the work then runs in the
	// server itself.
	Queued bool
	// RunnerID and Name are empty when no listed runner could run it, which
	// Reason then explains.
	RunnerID, Name string
	// RepoPath is the project's checkout on it, empty without a project.
	RepoPath string
	// Online is whether that runner would take the job now.
	Online bool
	Reason string
}
