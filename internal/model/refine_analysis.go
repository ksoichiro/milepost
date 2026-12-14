package model

import "time"

// Analysis states and triggers.
const (
	AnalysisRunning   = "running"
	AnalysisSucceeded = "succeeded"
	AnalysisFailed    = "failed"

	AnalysisManual = "manual"
	AnalysisAuto   = "auto"

	SuggestionPending  = "pending"
	SuggestionApproved = "approved"
	SuggestionRejected = "rejected"
)

// Limits of one analysis window and of the stored texts.
const (
	DefaultAnalysisPeriodDays = 7
	DefaultAnalysisMaxRuns    = 100
	MaxAnalysisPeriodDays     = 90
	MaxAnalysisMaxRuns        = 500
	// MaxAnalysisInputBytes caps the data one analysis prompt carries.
	MaxAnalysisInputBytes = 64 << 10
	// MaxAnalysisAnswerBytes cuts an answer shown in the analysis data.
	MaxAnalysisAnswerBytes = 300
	// MaxSuggestionText and MaxSuggestionRationale bound a suggestion.
	MaxSuggestionText      = 500
	MaxSuggestionRationale = 1000
	// MaxRejectReason bounds the reason a suggestion was rejected for.
	MaxRejectReason = 1000
	// MaxRejectedBytes caps the rejected suggestions one analysis prompt carries.
	MaxRejectedBytes = 4000
	// MaxLearnedBytes caps the approved rules one refine prompt carries.
	MaxLearnedBytes = 4000
	// MaxAnalysisSuggestions is how many suggestions one analysis keeps.
	MaxAnalysisSuggestions = 5
	// AnalysisListLimit is how many analyses the list endpoint returns.
	AnalysisListLimit = 20
)

// AnalysisAutoActor is the actor of analyses the server starts on its own.
const AnalysisAutoActor = "milepost-auto-refine"

// RefineAnalysis is one run that looked at past refine blanks.
type RefineAnalysis struct {
	ID          string     `json:"id"`
	ProjectID   string     `json:"project_id"`
	State       string     `json:"state" enum:"running,succeeded,failed"`
	Trigger     string     `json:"trigger" enum:"manual,auto"`
	Actor       string     `json:"actor"`
	Backend     string     `json:"backend"`
	PeriodDays  int        `json:"period_days"`
	MaxRuns     int        `json:"max_runs"`
	Refinements int        `json:"refinements"`
	Blanks      int        `json:"blanks"`
	Error       string     `json:"error"`
	CreatedAt   time.Time  `json:"created_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	// Suggestions are in creation order. Never null.
	Suggestions []RefineSuggestion `json:"suggestions"`
}

// RefineSuggestion is an instruction an analysis proposed. Only approved ones
// reach the refine prompt.
type RefineSuggestion struct {
	ID         string `json:"id"`
	AnalysisID string `json:"analysis_id"`
	ProjectID  string `json:"project_id"`
	Text       string `json:"text"`
	Rationale  string `json:"rationale"`
	// RejectReason is the owner's reason while the status is rejected, else "".
	RejectReason string     `json:"reject_reason"`
	Status       string     `json:"status" enum:"pending,approved,rejected"`
	DecidedAt    *time.Time `json:"decided_at"`
	CreatedAt    time.Time  `json:"created_at"`
}

// CreateRefineAnalysisInput is the body of a manual start. Omitted fields mean the
// defaults (7 days, 100 runs).
type CreateRefineAnalysisInput struct {
	PeriodDays *int `json:"period_days,omitempty" required:"false" minimum:"1" maximum:"90"`
	MaxRuns    *int `json:"max_runs,omitempty" required:"false" minimum:"1" maximum:"500"`
}

// UpdateRefineSuggestionInput changes a suggestion's status or text.
// RejectReason is stored only when the suggestion ends up rejected and is
// cleared when it leaves that status.
type UpdateRefineSuggestionInput struct {
	Status       *string `json:"status,omitempty" required:"false" enum:"pending,approved,rejected"`
	Text         *string `json:"text,omitempty" required:"false"`
	RejectReason *string `json:"reject_reason,omitempty" required:"false"`
}

// RejectedSuggestion is a rejected suggestion as the analysis prompt gets it.
type RejectedSuggestion struct {
	Text   string
	Reason string
}

// AnalysisBlank is one blank of a refinement and what became of it.
type AnalysisBlank struct {
	Label string
	// Fate is "open", "answered" or "removed".
	Fate   string
	Answer string
}

// AnalysisRefinement is one analysed refinement.
type AnalysisRefinement struct {
	Title  string
	Blanks []AnalysisBlank
}

// AnalysisInput is what an analysis run reads, newest refinement first.
type AnalysisInput struct {
	Refinements []AnalysisRefinement
	// Blanks counts the blanks in Refinements.
	Blanks int
}

// Fates of a blank in AnalysisBlank.
const (
	BlankOpen     = "open"
	BlankAnswered = "answered"
	BlankRemoved  = "removed"
)

// AnalysisFinished is an automatic analysis that ended with suggestions, handed
// to the push notifier.
type AnalysisFinished struct {
	AnalysisID    string
	ProjectPrefix string
	Suggestions   int
}
