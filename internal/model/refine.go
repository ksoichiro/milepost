package model

import (
	"strings"
	"time"
)

// RefineActor writes the refine proposal and failure comments of a claude run.
const RefineActor = "claude-code"

// RefineAutoActor is the actor of runs the server starts on its own and of the
// comments that say they switched Backend.
const RefineAutoActor = "milepost-auto-refine"

// RefineSwitchCommentPrefix starts the comment automatic refine writes when it
// used another Backend. Later runs leave it out of their prompt.
const RefineSwitchCommentPrefix = "Auto refine used "

// RefineCodexActor writes those of a codex run.
const RefineCodexActor = "codex"

// RefineActorFor is the actor of the comments a run on the backend writes, so
// the task shows which CLI produced them. An empty backend is claude.
func RefineActorFor(backend string) string {
	if backend == RefineBackendCodex {
		return RefineCodexActor
	}
	return RefineActor
}

// RefinementState is the lifecycle state of a refinement run.
type RefinementState string

const (
	RefinementRunning   RefinementState = "running"
	RefinementSucceeded RefinementState = "succeeded"
	RefinementFailed    RefinementState = "failed"
)

// RefineErrorKind classifies why a refinement failed.
type RefineErrorKind string

const (
	RefineErrorUsageLimit    RefineErrorKind = "usage_limit"
	RefineErrorAuth          RefineErrorKind = "auth"
	RefineErrorTimeout       RefineErrorKind = "timeout"
	RefineErrorNotFound      RefineErrorKind = "not_found"
	RefineErrorRepoMissing   RefineErrorKind = "repo_missing"
	RefineErrorInvalidOutput RefineErrorKind = "invalid_output"
	RefineErrorAPI           RefineErrorKind = "api_error"
	RefineErrorInterrupted   RefineErrorKind = "interrupted"
	// RefineErrorCancelled: the owner stopped the run.
	RefineErrorCancelled RefineErrorKind = "cancelled"
	RefineErrorOther     RefineErrorKind = "other"
)

// ObjectionKind says how a task no longer fits the repository.
type ObjectionKind string

const (
	ObjectionResolved ObjectionKind = "resolved"
	ObjectionGone     ObjectionKind = "gone"
	ObjectionConflict ObjectionKind = "conflict"
)

// Valid reports whether k is one of the known kinds.
func (k ObjectionKind) Valid() bool {
	switch k {
	case ObjectionResolved, ObjectionGone, ObjectionConflict:
		return true
	}
	return false
}

// Label is the fixed English name shown to readers, or "" for an unknown kind.
// The comment writer and the API response both use it so the web UI does not
// keep its own copy.
func (k ObjectionKind) Label() string {
	switch k {
	case ObjectionResolved:
		return "already resolved"
	case ObjectionGone:
		return "target gone"
	case ObjectionConflict:
		return "conflicts with the repository"
	}
	return ""
}

// Objection is a refine run's warning that the task no longer fits the
// repository, with the evidence in Reason.
type Objection struct {
	Kind   ObjectionKind
	Reason string
}

// Refinement is one refine run on a task. It is output only.
type Refinement struct {
	ID     string          `json:"id"`
	TaskID string          `json:"task_id"`
	State  RefinementState `json:"state"`
	Actor  string          `json:"actor"`
	// Backend is the CLI that ran it: "claude" or "codex".
	Backend         string         `json:"backend"`
	BaseTitle       string         `json:"base_title"`
	BaseBody        *string        `json:"base_body"`
	ProposedTitle   *string        `json:"proposed_title"`
	ProposedBody    *string        `json:"proposed_body"`
	ObjectionKind   *ObjectionKind `json:"objection_kind"`
	ObjectionReason *string        `json:"objection_reason"`
	// ObjectionLabel is ObjectionKind's display name; null for no objection or an unknown kind.
	ObjectionLabel *string `json:"objection_label"`
	// ProposedLabel is the kind label (see RefineLabels) applied with the proposal.
	ProposedLabel    *string          `json:"proposed_label"`
	ErrorKind        *RefineErrorKind `json:"error_kind"`
	ErrorDetail      *string          `json:"error_detail"`
	CommentID        *string          `json:"comment_id"`
	StartedAt        time.Time        `json:"started_at"`
	ProcessStartedAt *time.Time       `json:"process_started_at"`
	FinishedAt       *time.Time       `json:"finished_at"`
	AppliedAt        *time.Time       `json:"applied_at"`
	DismissedAt      *time.Time       `json:"dismissed_at"`
	// AutoApplied marks an apply made by the server, ReviewedAt when the owner acknowledged it.
	AutoApplied bool       `json:"auto_applied"`
	ReviewedAt  *time.Time `json:"reviewed_at"`
	// SignInRetryAt is when automatic refine tries this failed run again, once
	// the owner has signed the CLI in. Null when no retry is pending.
	SignInRetryAt *time.Time `json:"sign_in_retry_at"`
}

// RefineContext is what the refine manager needs to build a prompt. An empty
// string means none (or, for Language, the global default).
type RefineContext struct {
	RefinementID       string `json:"refinement_id"`
	DisplayID          string `json:"display_id"`
	Title              string `json:"title"`
	Body               string `json:"body"`
	ProjectName        string `json:"project_name"`
	ProjectDescription string `json:"project_description"`
	RepoPath           string `json:"repo_path"`
	Language           string `json:"language"`
	// Instructions is the project's refine_instructions.
	Instructions string `json:"instructions"`
	// WorkKinds are the work kinds the project uses, in its order.
	WorkKinds []RefineWorkKind `json:"work_kinds"`
	// Learned are the approved suggestions of the project's analyses, oldest
	// first, within MaxLearnedBytes.
	Learned []string `json:"learned"`
	Model   string   `json:"model"`
	// Images is how many images the body has.
	Images int `json:"images"`
	// TaskID is the task's internal ID, which names its image directory. The
	// manager resolves ImageIDs against it.
	TaskID string `json:"-"`
	// ImageIDs are the body's image ids, in order.
	ImageIDs []string `json:"-"`
	// Attached holds the bytes of the images the run can actually see, by
	// image id. The manager fills it. An image of the task that is missing
	// here is counted but not shown (a runner without image input shows none).
	Attached map[string]RefineImage `json:"-"`
	// Comments are oldest first, without the output of earlier runs.
	Comments []RefineComment `json:"comments"`
	// Related are the tasks linked to the task (related links, parent and
	// children), at most RefineMaxRelated.
	Related []RefineRelated `json:"related"`
}

// RefineWorkKind is a work kind as the refine prompt shows it. OnTask is set
// when the task already has its label.
type RefineWorkKind struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Instructions string `json:"instructions"`
	OnTask       bool   `json:"on_task"`
}

// Limits on what the refine prompt carries about related tasks.
const (
	RefineMaxRelated      = 20
	RefineMaxRelatedPRs   = 5
	RefineMaxRelatedTitle = 200
)

// RefineRelated is a task linked to the refined one, as the prompt shows it.
// Link is "related", "parent" or "child". Bodies and comments are left out.
type RefineRelated struct {
	DisplayID    string            `json:"display_id"`
	Title        string            `json:"title"`
	Status       string            `json:"status"`
	Link         string            `json:"link"`
	PullRequests []RefineRelatedPR `json:"pull_requests"`
}

// RefineRelatedPR is a pull request recorded on a related task. State is
// "open", "draft", "merged", "closed" or "unknown" (not checked yet).
type RefineRelatedPR struct {
	URL   string `json:"url"`
	State string `json:"state"`
}

// RefineComment is one task comment given to the refine prompt.
type RefineComment struct {
	// ID is only used to attach the image count; the prompt does not show it.
	ID        string    `json:"-"`
	Actor     string    `json:"actor"`
	CreatedAt time.Time `json:"created_at"`
	Body      string    `json:"body"`
	// Images is how many images the comment has.
	Images int `json:"images"`
	// ImageIDs are the comment's image ids, in order.
	ImageIDs []string `json:"-"`
}

// RefineImage is an image file loaded for a refine run.
type RefineImage struct {
	MediaType string
	Data      []byte
}

// RunningRefinement is one in-progress run shown in the refine status.
// Queued means the claude process has not started yet.
type RunningRefinement struct {
	RefinementID  string    `json:"refinement_id"`
	DisplayID     string    `json:"display_id"`
	Title         string    `json:"title"`
	ProjectPrefix string    `json:"project_prefix"`
	Queued        bool      `json:"queued"`
	StartedAt     time.Time `json:"started_at"`
	// RunnerWait is set while a call of the run waits in the queue.
	RunnerWait *RunnerWait `json:"runner_wait,omitempty" required:"false" doc:"What the run waits for, when that is a runner"`
}

// RefineOutcome is how a finished refinement ended, as a notification names it.
type RefineOutcome string

const (
	// RefineApplied: succeeded and the server applied the proposal itself.
	RefineApplied RefineOutcome = "applied"
	// RefineRefined: succeeded and the proposal waits for the owner.
	RefineRefined RefineOutcome = "refined"
	// RefineFailed: failed, including a run interrupted by a server restart.
	RefineFailed RefineOutcome = "failed"
)

// RefineFinished is a refinement that just reached its final state, handed to
// the push notifier. Title is the task's title after the write.
type RefineFinished struct {
	RefinementID  string
	DisplayID     string
	ProjectPrefix string
	Title         string
	Outcome       RefineOutcome
}

// RefineStatus reports whether refine can start and what is running.
type RefineStatus struct {
	Available       bool   `json:"available"`
	Reason          string `json:"reason,omitempty"`
	DefaultLanguage string `json:"default_language"`
	// Model is the effective model of the default backend, nil when the CLI's
	// own default applies.
	Model *string `json:"model"`
	// DefaultBackend is the backend a start without a choice uses.
	DefaultBackend string `json:"default_backend"`
	// Backends lists claude and codex with whether each can run where the work
	// would go: on a listed runner, or on the server without a list.
	Backends []RefineBackendStatus `json:"backends"`
	// RunnerList says that a runner list decided the availability, not the CLIs
	// of the server.
	RunnerList bool                `json:"runner_list" required:"false"`
	Running    []RunningRefinement `json:"running"`
	// SortReadTools are the [sort] read_tools the read step of an inbox sort
	// may call with claude. Never null.
	SortReadTools []string `json:"sort_read_tools" required:"false"`
	// SortCodexRead says whether the read step runs with codex ([sort] codex_read).
	SortCodexRead bool `json:"sort_codex_read" required:"false"`
}

// RefineBackendStatus says whether one refine CLI can run.
type RefineBackendStatus struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	// Reason says why the CLI cannot run, empty when it can.
	Reason string `json:"reason,omitempty"`
}

// Settings holds the server-wide settings. Nil means unset.
type Settings struct {
	RefineLightModel             *string `json:"refine_light_model"`
	RefineLightModelDefault      string  `json:"refine_light_model_default"`
	RefineCodexLightModel        *string `json:"refine_codex_light_model"`
	RefineCodexLightModelDefault string  `json:"refine_codex_light_model_default"`
	RefineModel                  *string `json:"refine_model"`
	RefineModelDefault           *string `json:"refine_model_default"`
	// RefineCheckModel is the stored model of the blank-label check. The
	// default is never null: the config value, else DefaultCheckModel.
	RefineCheckModel        *string `json:"refine_check_model"`
	RefineCheckModelDefault string  `json:"refine_check_model_default"`
	// The same two settings for the codex backend. Their defaults are nil
	// when Codex chooses.
	RefineCodexModel             *string `json:"refine_codex_model"`
	RefineCodexModelDefault      *string `json:"refine_codex_model_default"`
	RefineCodexCheckModel        *string `json:"refine_codex_check_model"`
	RefineCodexCheckModelDefault *string `json:"refine_codex_check_model_default"`
	PRWatchMinutes               int     `json:"pr_watch_minutes"`
	// AgentEventsRetentionDays is how long the long text of a finished agent
	// session is kept; 0 keeps it for ever.
	AgentEventsRetentionDays int `json:"agent_events_retention_days"`
	// RefineAutoStartDelay is the stored wait before automatic refine as a
	// duration such as "5m". The default is never null: the config value,
	// else DefaultRefineAutoStartDelay.
	RefineAutoStartDelay        *string `json:"refine_auto_start_delay"`
	RefineAutoStartDelayDefault string  `json:"refine_auto_start_delay_default"`
	// RefineAutoStartLimit is the stored number of runs one tick may start.
	// The default is never null: the config value, else DefaultRefineAutoStartLimit.
	RefineAutoStartLimit        *int `json:"refine_auto_start_limit"`
	RefineAutoStartLimitDefault int  `json:"refine_auto_start_limit_default"`
	// RefineAutoFallbacks are the Backends automatic refine tries, in order,
	// after the project's own choice while that one is at its usage limit.
	// Never null: empty means no fallback.
	RefineAutoFallbacks []string `json:"refine_auto_fallbacks"`
	// MergeMethod is the stored server-wide merge method of Merge and Merge
	// and finish. The default is always "merge".
	MergeMethod        *string `json:"merge_method"`
	MergeMethodDefault string  `json:"merge_method_default"`
	// LaunchTemplate is the stored server-wide Launch template, the first prompt
	// of Start agent and of automatic starts for a project without its own. The
	// default is the built-in text, never null.
	LaunchTemplate        *string `json:"launch_template"`
	LaunchTemplateDefault string  `json:"launch_template_default"`
	// The agent defaults stored from Preferences, and the config values used
	// when none is stored. They prefill the Start agent dialog.
	AgentModel         *string `json:"agent_model"`
	AgentModelDefault  *string `json:"agent_model_default"`
	AgentEffort        *string `json:"agent_effort"`
	AgentEffortDefault *string `json:"agent_effort_default"`
	AgentMode          *string `json:"agent_mode"`
	AgentModeDefault   *string `json:"agent_mode_default"`
	// The backend of the dialog, and the Codex Model, Effort and Mode, which
	// are kept apart from the Claude ones above (the choices differ).
	AgentBackend            *string `json:"agent_backend"`
	AgentBackendDefault     *string `json:"agent_backend_default"`
	AgentCodexModel         *string `json:"agent_codex_model"`
	AgentCodexModelDefault  *string `json:"agent_codex_model_default"`
	AgentCodexEffort        *string `json:"agent_codex_effort"`
	AgentCodexEffortDefault *string `json:"agent_codex_effort_default"`
	AgentCodexMode          *string `json:"agent_codex_mode"`
	AgentCodexModeDefault   *string `json:"agent_codex_mode_default"`
	// AgentAutoResume is the stored choice to resume sessions stopped by the
	// usage limit (null while none is stored), and the config value used then.
	AgentAutoResume        *bool `json:"agent_auto_resume"`
	AgentAutoResumeDefault bool  `json:"agent_auto_resume_default"`
	// AgentAutoStart is the scheduler setting. The status is read-only and
	// comes from the running scheduler.
	AgentAutoStart       AutoStartSettings `json:"agent_auto_start"`
	AgentAutoStartStatus AutoStartStatus   `json:"agent_auto_start_status"`
}

// UpdateSettingsInput is the PATCH /settings body. Absent fields stay as they
// are. An empty RefineModel or agent value clears the stored value.
type UpdateSettingsInput struct {
	RefineLightModel      *string `json:"refine_light_model,omitempty" doc:"model alias or ID; empty disables switching"`
	RefineCodexLightModel *string `json:"refine_codex_light_model,omitempty" doc:"model ID; empty disables switching"`
	RefineModel           *string `json:"refine_model,omitempty" doc:"claude model alias or ID; empty clears"`
	RefineCheckModel      *string `json:"refine_check_model,omitempty" doc:"claude model alias or ID; empty clears"`
	// The same for the codex backend.
	RefineCodexModel      *string `json:"refine_codex_model,omitempty" doc:"codex model; empty clears"`
	RefineCodexCheckModel *string `json:"refine_codex_check_model,omitempty" doc:"codex model; empty clears"`
	PRWatchMinutes        *int    `json:"pr_watch_minutes,omitempty"`
	// AgentEventsRetentionDays is 0 (keep for ever) to 3650.
	AgentEventsRetentionDays *int `json:"agent_events_retention_days,omitempty" doc:"days after an agent session ended before its long text is omitted, 0 to 3650; 0 keeps it"`
	// RefineAutoStartDelay is a duration of at least 1m, such as "10m"; empty clears.
	RefineAutoStartDelay *string `json:"refine_auto_start_delay,omitempty" doc:"duration such as 10m, at least 1m; empty clears"`
	// RefineAutoStartLimit is 1 to 20; 0 clears.
	RefineAutoStartLimit *int `json:"refine_auto_start_limit,omitempty" doc:"runs one tick may start, 1 to 20; 0 clears"`
	// RefineAutoFallbacks replaces the whole list; an empty list clears it.
	RefineAutoFallbacks *[]string `json:"refine_auto_fallbacks,omitempty" doc:"claude or codex, in priority order, tried by automatic refine while the project's Backend is at its usage limit; empty clears"`
	MergeMethod         *string   `json:"merge_method,omitempty" doc:"merge, squash or rebase; empty clears"`
	LaunchTemplate      *string   `json:"launch_template,omitempty" doc:"first prompt of Start agent, with {id}, {title}, {url} and {language}; empty restores the built-in text"`
	// AgentAutoStart replaces the whole auto start setting.
	AgentAutoStart   *AutoStartSettings `json:"agent_auto_start,omitempty"`
	AgentModel       *string            `json:"agent_model,omitempty" doc:"fable, opus, sonnet or haiku; empty clears"`
	AgentEffort      *string            `json:"agent_effort,omitempty" doc:"low, medium, high, xhigh or max; empty clears"`
	AgentMode        *string            `json:"agent_mode,omitempty" doc:"auto, acceptEdits, manual or plan; empty clears"`
	AgentBackend     *string            `json:"agent_backend,omitempty" doc:"claude or codex; empty clears"`
	AgentCodexModel  *string            `json:"agent_codex_model,omitempty" doc:"a Codex model of the Start agent dialog; empty clears"`
	AgentCodexEffort *string            `json:"agent_codex_effort,omitempty" doc:"low, medium, high, xhigh, max or ultra; empty clears"`
	AgentCodexMode   *string            `json:"agent_codex_mode,omitempty" doc:"workspace-write, read-only, auto-review or full-access; empty clears"`
	// AgentAutoResume cannot be cleared once stored, only changed.
	AgentAutoResume *bool `json:"agent_auto_resume,omitempty" doc:"resume sessions stopped by the usage limit after it resets"`
}

// BinaryStatus is the detection result of one CLI the server drives.
type BinaryStatus struct {
	Name      string `json:"name" enum:"claude,codex"`
	Available bool   `json:"available"`
	// Path is the resolved binary, empty when it was not found.
	Path string `json:"path,omitempty"`
	// Version is the first line of `--version`. Empty when the CLI was not
	// found or the version could not be read (VersionError says why).
	Version      string `json:"version,omitempty"`
	VersionError string `json:"version_error,omitempty"`
	// Reason says why the CLI was not found.
	Reason     string    `json:"reason,omitempty"`
	DetectedAt time.Time `json:"detected_at"`
}

// BinariesStatus lists claude and codex as the server last detected them.
type BinariesStatus struct {
	Binaries []BinaryStatus `json:"binaries"`
}

// RefineLabel is one entry of the fixed kind label set that refine picks from.
// The label is created in the project only when a proposal naming it is
// applied, so projects that never refine get no labels.
type RefineLabel struct {
	Name, Color, Description string
}

// RefineLabels is the kind label set, based on Conventional Commits types.
// "fix" is named bug because that is how a task reads. build, ci and style
// fold into chore.
var RefineLabels = []RefineLabel{
	{"bug", "#d73a4a", "Fixes a defect"},
	{"feat", "#1f883d", "New feature or capability"},
	{"docs", "#0969da", "Documentation only"},
	{"refactor", "#8250df", "Restructuring without behavior change"},
	{"perf", "#bf8700", "Performance improvement"},
	{"test", "#0e8a7d", "Adding or fixing tests"},
	{"chore", "#6e7781", "Maintenance that fits no other kind"},
}

// RefineLabelNamed returns the set entry with the given name, ignoring case
// and surrounding space.
func RefineLabelNamed(name string) (RefineLabel, bool) {
	name = strings.TrimSpace(name)
	for _, l := range RefineLabels {
		if strings.EqualFold(l.Name, name) {
			return l, true
		}
	}
	return RefineLabel{}, false
}
