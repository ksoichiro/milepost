package model

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Limits of a work kind's fields, in bytes. The instructions share the refine
// instructions' cap because both are sent with every run.
const (
	MaxWorkKindName        = 50
	MaxWorkKindDescription = 200
)

var workKindColorRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// WorkKind is a kind of work defined for the whole server. A project that
// lists its name in work_kinds lets refine pick it as a label and adds its
// instructions to refine and agent prompts for tasks with that label.
type WorkKind struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
	// RefineInstructions are followed by refine when it picks this label or the
	// task already has it.
	RefineInstructions string `json:"refine_instructions"`
	// AgentInstructions follow the Launch template in the first prompt of an
	// agent session on a task with this label.
	AgentInstructions string `json:"agent_instructions"`
	// SkipAutoStart keeps tasks with this label out of the auto start
	// scheduler. The Start agent button and bulk start still take them.
	SkipAutoStart bool      `json:"skip_auto_start"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// WorkKindPreset is a built-in kind the owner can add with one click.
type WorkKindPreset struct {
	Name               string `json:"name"`
	Color              string `json:"color"`
	Description        string `json:"description"`
	RefineInstructions string `json:"refine_instructions"`
	AgentInstructions  string `json:"agent_instructions"`
	SkipAutoStart      bool   `json:"skip_auto_start"`
}

// WorkKindPresets are the built-in kinds.
var WorkKindPresets = []WorkKindPreset{
	{
		Name:        "review",
		Color:       "#bc4c00",
		Description: "Reviews someone else's pull request as the reviewer",
		RefineInstructions: "This task asks for a code review of an existing pull request as the reviewer; it does not build or change anything. " +
			"Do not turn the body into an implementation plan. Write down the target pull request (its URL or number), " +
			"what the review should focus on, and when the review is done. " +
			"When the target pull request is not named, leave a blank asking for it.",
		// Posting to GitHub speaks for the owner in public, so the agent only
		// reports and the owner decides what to post.
		AgentInstructions: "This task is a code review of an existing pull request, as the reviewer. Do not change the code, commit, push or open a pull request. " +
			"Find the target pull request in the task and read its description, diff and existing discussion (for example with gh pr view and gh pr diff). " +
			"Report your findings in this conversation and as a comment on the task, most important first, each with the file and line and a suggested fix. " +
			"Do not post comments or reviews on GitHub unless the owner asks you to.",
	},
	{
		Name:        "review-fix",
		Color:       "#9a6700",
		Description: "Responds to review comments received on an existing pull request",
		RefineInstructions: "This task responds to review comments on an existing pull request; it does not build something new. " +
			"Do not turn the body into an implementation plan. Write down the target pull request (its URL or number), " +
			"the review comments to address, and when the task is done. " +
			"When the target pull request is not named, leave a blank asking for it.",
		AgentInstructions: "This task responds to review comments on an existing pull request. Do not start a new feature. " +
			"Find the target pull request in the task, check out its branch, read the unresolved review comments, " +
			"then fix the code or reply to each comment. Push to the pull request's branch instead of opening a new pull request.",
	},
	{
		Name:        "decision",
		Color:       "#8250df",
		Description: "Decides something and records it; no code is written",
		RefineInstructions: "This task exists to decide something and record the decision; it does not build anything. " +
			"Do not turn the body into an implementation plan. Write it as Purpose, What is known, Options with a recommendation, and What to decide. " +
			"Leave each point the owner must settle as a blank.",
		// Ask chats cannot write files, so the record lives in milepost and the
		// implementation task carries it into the design document.
		AgentInstructions: "This task is to decide something, not to implement it. Do not change files, commit, push or open a pull request. " +
			"Compare the options, give a recommendation with the reason, and settle it with the owner in this conversation. " +
			"When something is decided, comment the decision with its reason, set the summary to the decision in one line, and move the task to a done status. " +
			"When the owner's answer settles an open question blank in the body, replace that blank with update_task as **label:** answer. " +
			"Then run search_tasks for an existing task that must act on the decision (children, related and blocking tasks first). " +
			"If one exists, comment on it and update its body. Only when none exists, create an implementation task in the project of the repository it changes and relate it to this task. " +
			"Write the decision into that body as Decision (source: this task's title), and when it changes the design document, say the pull request of that task updates it.",
		// The agent stops at its first question and waits for the owner, so a
		// night start only leaves a worktree and an In Progress task behind.
		SkipAutoStart: true,
	},
}

// WorkKindPresetNamed returns the preset with the given name, ignoring case.
func WorkKindPresetNamed(name string) (WorkKindPreset, bool) {
	name = strings.TrimSpace(name)
	for _, p := range WorkKindPresets {
		if strings.EqualFold(p.Name, name) {
			return p, true
		}
	}
	return WorkKindPreset{}, false
}

// WorkKindsResponse is the body of GET /api/v1/work-kinds.
type WorkKindsResponse struct {
	WorkKinds []WorkKind       `json:"work_kinds"`
	Presets   []WorkKindPreset `json:"presets"`
}

// CreateWorkKindInput is the request body for creating a work kind.
type CreateWorkKindInput struct {
	Name               string `json:"name"`
	Color              string `json:"color,omitempty" required:"false"`
	Description        string `json:"description,omitempty" required:"false"`
	RefineInstructions string `json:"refine_instructions,omitempty" required:"false"`
	AgentInstructions  string `json:"agent_instructions,omitempty" required:"false"`
	SkipAutoStart      bool   `json:"skip_auto_start,omitempty" required:"false"`
}

// UpdateWorkKindInput is the request body for updating a work kind. Omitted
// fields are left alone; an empty string clears all but the name.
type UpdateWorkKindInput struct {
	Name               *string `json:"name,omitempty" required:"false"`
	Color              *string `json:"color,omitempty" required:"false"`
	Description        *string `json:"description,omitempty" required:"false"`
	RefineInstructions *string `json:"refine_instructions,omitempty" required:"false"`
	AgentInstructions  *string `json:"agent_instructions,omitempty" required:"false"`
	SkipAutoStart      *bool   `json:"skip_auto_start,omitempty" required:"false"`
}

// NormalizeWorkKind trims the fields of a kind and checks them. The error
// text is meant for the owner.
func NormalizeWorkKind(k CreateWorkKindInput) (CreateWorkKindInput, error) {
	k.Name = strings.TrimSpace(k.Name)
	k.Color = strings.TrimSpace(k.Color)
	k.Description = strings.TrimSpace(k.Description)
	k.RefineInstructions = strings.TrimSpace(k.RefineInstructions)
	k.AgentInstructions = strings.TrimSpace(k.AgentInstructions)
	switch {
	case k.Name == "":
		return k, fmt.Errorf("work kind name is required")
	case len(k.Name) > MaxWorkKindName:
		return k, fmt.Errorf("work kind name is %d bytes, the limit is %d", len(k.Name), MaxWorkKindName)
	case strings.ContainsAny(k.Name, ",\n\r\t"):
		return k, fmt.Errorf("work kind name %q must not contain commas or line breaks", k.Name)
	case k.Color != "" && !workKindColorRE.MatchString(k.Color):
		return k, fmt.Errorf("work kind color %q must be #rrggbb", k.Color)
	case len(k.Description) > MaxWorkKindDescription:
		return k, fmt.Errorf("work kind description is %d bytes, the limit is %d", len(k.Description), MaxWorkKindDescription)
	case len(k.RefineInstructions) > MaxRefineInstructions:
		return k, fmt.Errorf("refine instructions are %d bytes, the limit is %d", len(k.RefineInstructions), MaxRefineInstructions)
	case len(k.AgentInstructions) > MaxRefineInstructions:
		return k, fmt.Errorf("agent instructions are %d bytes, the limit is %d", len(k.AgentInstructions), MaxRefineInstructions)
	}
	if _, ok := RefineLabelNamed(k.Name); ok {
		return k, fmt.Errorf("%q is a built-in refine label and cannot be a work kind", k.Name)
	}
	return k, nil
}

// AgentWorkKindInstructions joins the agent instructions of the kinds, in the
// project's order, whose label the task carries. The web builds the same text
// for the Start agent dialog.
func AgentWorkKindInstructions(kinds []WorkKind, projectKinds []string, taskLabels []string) string {
	var parts []string
	for _, name := range projectKinds {
		if !containsFold(taskLabels, name) {
			continue
		}
		for _, k := range kinds {
			if strings.EqualFold(k.Name, name) && k.AgentInstructions != "" {
				parts = append(parts, k.AgentInstructions)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// AppendWorkKindInstructions adds the instructions after the rendered Launch
// template, separated by a blank line.
func AppendWorkKindInstructions(prompt, instructions string) string {
	if instructions == "" {
		return prompt
	}
	return strings.TrimRight(prompt, "\n") + "\n\n" + instructions
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
