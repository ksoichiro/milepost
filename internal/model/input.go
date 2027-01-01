package model

import "time"

// CreateProjectInput is the request body for creating a project.
type CreateProjectInput struct {
	Prefix      string `json:"prefix"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// RepoPath and RefineLanguage: an empty string means unset.
	RepoPath       *string `json:"repo_path,omitempty"`
	RefineLanguage *string `json:"refine_language,omitempty"`
	// RefineAutoApply defaults to true when omitted.
	RefineAutoApply *bool `json:"refine_auto_apply,omitempty" required:"false"`
	// RefineAutoStart defaults to false when omitted and needs RepoPath.
	RefineAutoStart *bool `json:"refine_auto_start,omitempty" required:"false"`
	// AgentAutoStart defaults to false when omitted and needs RepoPath.
	AgentAutoStart *bool `json:"agent_auto_start,omitempty" required:"false"`
	// AgentAutoStartUnblocked defaults to false when omitted.
	AgentAutoStartUnblocked *bool `json:"agent_auto_start_unblocked,omitempty" required:"false"`
	// RefineAutoBackend is "claude", "codex" or empty (the server default).
	RefineAutoBackend *string `json:"refine_auto_backend,omitempty" required:"false"`
	// RefineInstructions is appended to the refine prompt; empty means none.
	RefineInstructions *string `json:"refine_instructions,omitempty" required:"false"`
	// LaunchTemplate is the Start agent prompt template; empty means the default.
	LaunchTemplate *string `json:"launch_template,omitempty" required:"false"`
	// RefineAnalysisEnabled defaults to true when omitted.
	RefineAnalysisEnabled *bool `json:"refine_analysis_enabled,omitempty" required:"false"`
	// RefineReviewToTodo defaults to true when omitted.
	RefineReviewToTodo *bool `json:"refine_review_to_todo,omitempty" required:"false"`
	// MergedReviewEnabled defaults to true when omitted.
	MergedReviewEnabled *bool `json:"merged_review_enabled,omitempty" required:"false"`
	// AgentLocalFiles defaults to DefaultAgentLocalFiles when omitted.
	AgentLocalFiles *[]string `json:"agent_local_files,omitempty" required:"false"`
	// InstructionPaths defaults to none, which means DefaultInstructionPaths.
	InstructionPaths *[]string `json:"instruction_paths,omitempty" required:"false"`
	// Integration is "pr" (default) or "local-merge".
	Integration *string `json:"integration,omitempty" required:"false"`
	// MergeMethod is "merge", "squash" or "rebase"; empty (default) follows the server-wide setting.
	MergeMethod *string `json:"merge_method,omitempty" required:"false"`
	// AutoMerge is "off" (default), "docs_tests" or "code".
	AutoMerge *string `json:"auto_merge,omitempty" required:"false"`
	// AutoMergeCheckCommand defaults to empty.
	AutoMergeCheckCommand *string `json:"auto_merge_check_command,omitempty" required:"false"`
	// AutoMergeCheckSource is "command" (default) or "github_ci", which needs
	// integration "pr".
	AutoMergeCheckSource *string `json:"auto_merge_check_source,omitempty" required:"false"`
	// AutoCloseMerged defaults to false when omitted.
	AutoCloseMerged *bool `json:"auto_close_merged,omitempty" required:"false"`
	// WorkKinds are names of existing work kinds; omitted means none.
	WorkKinds *[]string `json:"work_kinds,omitempty" required:"false"`
}

// CreateRepositoryInput is the request body of Create repository.
type CreateRepositoryInput struct {
	// URL is the remote to clone (https://, ssh:// or user@host:path). Empty
	// creates a new local repository with git init.
	URL string `json:"url,omitempty" required:"false"`
}

// LaunchProjectInput is the request body for launching a project. An agent on
// a runner may send it, so it has no other setting of a project: some of them
// run commands.
type LaunchProjectInput struct {
	Prefix      string `json:"prefix"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty" required:"false"`
	// RefineLanguage is empty for the server default.
	RefineLanguage string `json:"refine_language,omitempty" required:"false"`
}

// The steps of a project launch that can fail after the project was created.
const (
	LaunchStepRepository = "repository"
	LaunchStepAutoStart  = "auto_start"
)

// ProjectLaunch is how far the launch of a project got. Without Incomplete and
// without a repo_creation in the project everything is done.
type ProjectLaunch struct {
	Project    *Project          `json:"project"`
	Incomplete *LaunchIncomplete `json:"incomplete,omitempty" required:"false" doc:"The step that failed after the project was created"`
}

// LaunchIncomplete names the step that failed. The ones after it were not tried.
type LaunchIncomplete struct {
	Step   string `json:"step" enum:"repository,auto_start"`
	Reason string `json:"reason"`
}

// UpdateProjectInput is the request body for updating a project.
type UpdateProjectInput struct {
	Prefix      *string `json:"prefix,omitempty"`
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Archived    *bool   `json:"archived,omitempty"`
	// RepoPath and RefineLanguage: an empty string clears the value.
	RepoPath        *string `json:"repo_path,omitempty"`
	RefineLanguage  *string `json:"refine_language,omitempty"`
	RefineAutoApply *bool   `json:"refine_auto_apply,omitempty" required:"false"`
	RefineAutoStart *bool   `json:"refine_auto_start,omitempty" required:"false"`
	AgentAutoStart  *bool   `json:"agent_auto_start,omitempty" required:"false"`
	// AgentAutoStartUnblocked also starts a todo task outside the auto start
	// windows right after its prerequisite is finished.
	AgentAutoStartUnblocked *bool `json:"agent_auto_start_unblocked,omitempty" required:"false"`
	// RefineAutoBackend is "claude", "codex"; empty clears (the server default).
	RefineAutoBackend *string `json:"refine_auto_backend,omitempty" required:"false"`
	// RefineInstructions replaces the text when set (an empty string clears it).
	RefineInstructions *string `json:"refine_instructions,omitempty" required:"false"`
	// LaunchTemplate replaces the template when set (an empty string clears it).
	LaunchTemplate        *string `json:"launch_template,omitempty" required:"false"`
	RefineAnalysisEnabled *bool   `json:"refine_analysis_enabled,omitempty" required:"false"`
	RefineReviewToTodo    *bool   `json:"refine_review_to_todo,omitempty" required:"false"`
	MergedReviewEnabled   *bool   `json:"merged_review_enabled,omitempty" required:"false"`
	// AgentLocalFiles replaces the list when set (an empty array clears it).
	AgentLocalFiles *[]string `json:"agent_local_files,omitempty" required:"false"`
	// InstructionPaths replaces the list when set (an empty array restores the default).
	InstructionPaths *[]string `json:"instruction_paths,omitempty" required:"false"`
	// Integration is "pr" or "local-merge".
	Integration *string `json:"integration,omitempty" required:"false"`
	// MergeMethod is "merge", "squash" or "rebase"; empty clears it.
	MergeMethod *string `json:"merge_method,omitempty" required:"false"`
	// AutoMerge is "off", "docs_tests" or "code"; empty means off.
	AutoMerge *string `json:"auto_merge,omitempty" required:"false"`
	// AutoMergeCheckCommand replaces the command; empty clears it.
	AutoMergeCheckCommand *string `json:"auto_merge_check_command,omitempty" required:"false"`
	// AutoMergeCheckSource is "command" or "github_ci"; empty means command.
	// "github_ci" needs integration "pr".
	AutoMergeCheckSource *string `json:"auto_merge_check_source,omitempty" required:"false"`
	AutoCloseMerged      *bool   `json:"auto_close_merged,omitempty" required:"false"`
	// Inbox true makes this project the inbox and clears the flag on the
	// previous one. Refused for a project with repo_path or archived.
	Inbox *bool `json:"inbox,omitempty" required:"false"`
	// InboxAutoMove sets whether a sort moves the task to the project it picked.
	InboxAutoMove *bool `json:"inbox_auto_move,omitempty" required:"false"`
	// InboxAutoSort sets whether the server sorts the inbox's tasks on its own.
	InboxAutoSort *bool `json:"inbox_auto_sort,omitempty" required:"false"`
	// WorkKinds replaces the list of work kind names when set (an empty array
	// clears it).
	WorkKinds *[]string `json:"work_kinds,omitempty" required:"false"`
}

// CreateTaskInput is the request body for creating a task.
// Type, Status and Milestone are names, Parent is a display ID.
type CreateTaskInput struct {
	Title     string  `json:"title"`
	Summary   *string `json:"summary,omitempty" doc:"One line, at most 200 characters after trimming, no line break"`
	Body      *string `json:"body,omitempty"`
	Type      *string `json:"type,omitempty"`
	Status    *string `json:"status,omitempty"`
	Priority  *string `json:"priority,omitempty"`
	Parent    *string `json:"parent,omitempty"`
	Milestone *string `json:"milestone,omitempty"`
	Position  string  `json:"position,omitempty"` // "top" or "bottom" (default)
	// RelatedTo lists display IDs (any project) to link as related in the same
	// transaction as the insert, so a derived task never exists unlinked.
	RelatedTo []string `json:"related_to,omitempty"`
	// Labels are existing label names of the project to put on the new task.
	Labels []string `json:"labels,omitempty" doc:"Existing label names of the project; an unknown name is 422"`
	// AgentID is the milepost agent session of the caller (MILEPOST_AGENT_ID). When
	// RelatedTo is empty, the task of that session is linked if it is in the
	// same project. The caller's process fills it in, like a pull request's.
	AgentID string `json:"agent_id,omitempty"`
}

// UpdateTaskInput is the request body for updating a task.
// The Clear* flags set the corresponding field to null.
type UpdateTaskInput struct {
	Title          *string `json:"title,omitempty"`
	Summary        *string `json:"summary,omitempty" doc:"One line, at most 200 characters, no line break; empty clears it"`
	Body           *string `json:"body,omitempty"`
	Type           *string `json:"type,omitempty"`
	Status         *string `json:"status,omitempty"`
	Priority       *string `json:"priority,omitempty"`
	Parent         *string `json:"parent,omitempty"`
	Milestone      *string `json:"milestone,omitempty"`
	ClearBody      bool    `json:"clear_body,omitempty"`
	ClearPriority  bool    `json:"clear_priority,omitempty"`
	ClearParent    bool    `json:"clear_parent,omitempty"`
	ClearMilestone bool    `json:"clear_milestone,omitempty"`
	// Labels replaces the task's labels with these existing label names (an
	// empty array removes them all).
	Labels *[]string `json:"labels,omitempty" required:"false"`
	// AddLabels and RemoveLabels change the task's labels without replacing
	// them, so two writers adding different labels do not undo each other.
	// They cannot be combined with Labels, nor name the same label twice.
	AddLabels    []string `json:"add_labels,omitempty" doc:"Existing label names to add; cannot be combined with labels"`
	RemoveLabels []string `json:"remove_labels,omitempty" doc:"Existing label names to remove; one the task lacks is ignored"`
	// ImageIDs replaces the images of the description with these ids of
	// uploaded images (an empty array removes them all).
	ImageIDs          *[]string  `json:"image_ids,omitempty" required:"false" maxItems:"10"`
	ExpectedUpdatedAt *time.Time `json:"expected_updated_at,omitempty"`
	// After, Before and Position reposition the task in the same transaction as
	// the field changes (at most one may be set), like MoveInput.
	After    *string `json:"after,omitempty"`
	Before   *string `json:"before,omitempty"`
	Position *string `json:"position,omitempty"`
	// StopSessions confirms that closing the task may cut off an agent turn in
	// progress. It is read by the server, not stored.
	StopSessions bool `json:"stop_sessions,omitempty"`
}

// DeleteTaskResult is what deleting a task reports. KeptWorktrees lists the
// worktrees of the task's agent sessions that were left on disk (uncommitted
// changes, or the agent did not stop), since the task can no longer carry a
// comment about them.
type DeleteTaskResult struct {
	KeptWorktrees []string `json:"kept_worktrees"`
}

// MoveInput positions an item relative to a neighbour (display ID or ID) or at an end.
type MoveInput struct {
	After    *string `json:"after,omitempty"`
	Before   *string `json:"before,omitempty"`
	Position *string `json:"position,omitempty"`
}

// MoveTaskToProjectInput names the project a task moves to.
type MoveTaskToProjectInput struct {
	Project string `json:"project" doc:"prefix of the target project"`
}

// MoveChange is a field the move to another project changed or dropped
// because the target has no matching value. Nil means unset.
type MoveChange struct {
	Field string  `json:"field" enum:"type,status,milestone,labels"`
	Old   *string `json:"old"`
	New   *string `json:"new"`
}

// MoveTaskToProjectResult is the task under its new display ID, the ID it
// had before, and the fields the move changed.
type MoveTaskToProjectResult struct {
	Task         Task         `json:"task"`
	OldDisplayID string       `json:"old_display_id"`
	Changes      []MoveChange `json:"changes"`
}

// CreateTypeInput is the request body for creating a task type.
type CreateTypeInput struct {
	Name      string `json:"name"`
	IsDefault bool   `json:"is_default,omitempty"`
}

// UpdateTypeInput is the request body for updating a task type.
type UpdateTypeInput struct {
	Name      *string `json:"name,omitempty"`
	IsDefault *bool   `json:"is_default,omitempty"`
}

// CreateStatusInput is the request body for creating a status.
type CreateStatusInput struct {
	Name      string   `json:"name"`
	Category  Category `json:"category"`
	IsDefault bool     `json:"is_default,omitempty"`
}

// UpdateStatusInput is the request body for updating a status.
type UpdateStatusInput struct {
	Name      *string   `json:"name,omitempty"`
	Category  *Category `json:"category,omitempty"`
	IsDefault *bool     `json:"is_default,omitempty"`
}

// CreateLabelInput is the request body for creating a label.
type CreateLabelInput struct {
	Name        string `json:"name"`
	Color       string `json:"color,omitempty" doc:"#rrggbb, empty for the default color"`
	Description string `json:"description,omitempty"`
}

// UpdateLabelInput is the request body for updating a label.
type UpdateLabelInput struct {
	Name        *string `json:"name,omitempty"`
	Color       *string `json:"color,omitempty" doc:"#rrggbb, empty clears the color"`
	Description *string `json:"description,omitempty"`
}

// CreateMilestoneInput is the request body for creating a milestone.
type CreateMilestoneInput struct {
	Name        string  `json:"name"`
	Description string  `json:"description,omitempty"`
	TargetDate  *string `json:"target_date,omitempty"` // YYYY-MM-DD
}

// UpdateMilestoneInput is the request body for updating a milestone.
type UpdateMilestoneInput struct {
	Name            *string `json:"name,omitempty"`
	Description     *string `json:"description,omitempty"`
	TargetDate      *string `json:"target_date,omitempty"`
	ClearTargetDate bool    `json:"clear_target_date,omitempty"`
	Completed       *bool   `json:"completed,omitempty"`
}

// CreateCommentInput is the request body for adding a comment.
type CreateCommentInput struct {
	// Body may be empty when ImageIDs is not.
	Body     string   `json:"body"`
	ImageIDs []string `json:"image_ids,omitempty" maxItems:"10" doc:"Ids of images uploaded to the task"`
}

// UpdateCommentInput is the request body for editing a comment.
type UpdateCommentInput struct {
	Body string `json:"body"`
	// ImageIDs replaces the comment's images; absent keeps them.
	ImageIDs *[]string `json:"image_ids,omitempty" required:"false" maxItems:"10"`
}

// RelationInput is the request body for linking two tasks. Kind defaults to "related".
type RelationInput struct {
	Other string `json:"other"`
	Kind  string `json:"kind,omitempty" doc:"related (default), blocks (the task in the path blocks other), blocked_by (other blocks it), duplicates (the task in the path repeats other) or duplicated_by (other repeats it)"`
}

// ListOptions controls task listing: search query, sort key, cursor pagination.
type ListOptions struct {
	Query  string
	Sort   string
	Cursor string
	Limit  int
}

// Page is one page of a cursor-paginated list.
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor"`
}
