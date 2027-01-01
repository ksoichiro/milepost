package agent

import (
	_ "embed"
	"fmt"
	"io/fs"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/plugins"
)

// ProjectContext is what `milepost agent context` prints at session start: the
// project of the repository, the language for milepost text and how to relate
// follow-up tasks. defaultLanguage is used when the project has none. Claude
// Code gets it from the SessionStart hook, Codex from CodexTaskInstructions.
func ProjectContext(p *model.Project, defaultLanguage string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "This repository is tracked in milepost as project %s (%s).\n", p.Prefix, p.Name)
	lang := defaultLanguage
	if p.RefineLanguage != nil && *p.RefineLanguage != "" {
		lang = *p.RefineLanguage
	}
	if lang != "" {
		fmt.Fprintf(&b, "Write milepost task titles, bodies and comments in %s.\n", lang)
	}
	b.WriteString("When you register a task that came out of the task you are working on, pass that task's ID in related_to of create_task (--related-to of milepost task create) and name that task in its body.\n")
	b.WriteString("Write each task you register so refine is not needed: a short title, a body under fitting headings, known facts, no guesses. When the work is clear, low priority and needs no decision from the owner (a test, a doc fix, a small bug with a known cause), register it with a status of category todo (list_statuses, --status of milepost task create) so an agent can pick it up. When the owner must decide something, keep the default Backlog status and write each open point as **[TBD: question]** in the task language. When only a result of the work, such as screenshots, lets the owner decide, write **[Ask during work: question]** instead (in Japanese **[実行中に確認: question]**, no other translation). Such a point alone does not keep a task in Backlog. The owner sees each question alone as one line of the Open questions list, without the body, so write it to be answerable by itself: name the thing it asks about (file, screen, setting, command) instead of pointing with \"the above\", \"this\" or \"it\", write every option of a choice by name and mark the recommended one with \"(recommended)\" right after its name, and never ask about what the implementer can decide while building it. Tell the owner which you chose and why.\n")
	return b.String()
}

// workflowSkill returns the body of the embedded milepost-workflow skill without
// its frontmatter. The skill file stays the only place the wording lives.
func workflowSkill() (string, error) {
	raw, err := fs.ReadFile(plugins.FS(), "skills/milepost-workflow/SKILL.md")
	if err != nil {
		return "", err
	}
	s := string(raw)
	if rest, ok := strings.CutPrefix(s, "---\n"); ok {
		if _, body, found := strings.Cut(rest, "\n---\n"); found {
			s = body
		}
	}
	return strings.TrimSpace(s) + "\n", nil
}

//go:embed codex_task_prompt.txt
var codexTaskPrompt string

// codexAskInstruction replaces the AskUserQuestion part of AskInstruction for
// Codex, which has no such tool (request_user_input fails outside Plan mode),
// and keeps the diagram part, which applies to both backends. A Codex session
// once ended its turn mid-task with only a progress report, so the Codex rules
// also say when a turn may end.
func codexAskInstruction() string {
	out := codexTaskPrompt
	if i := strings.Index(AskInstruction, "Diagrams and charts:"); i >= 0 {
		out += "\n" + AskInstruction[i:]
	}
	return strings.TrimRight(out, "\n")
}

// CodexTaskInstructions is the developer instructions of a Codex task
// session: the Codex ask and work rules, the project context and the
// milepost-workflow skill. A Codex session runs without the milepost plugin, so none
// of the last two would reach it otherwise. Developer instructions rank above
// AGENTS.md for Codex, which is why the work rules live here.
func CodexTaskInstructions(p *model.Project, defaultLanguage string) string {
	out := codexAskInstruction() + "\n" + ProjectContext(p, defaultLanguage)
	// The skill is embedded and checked by a test, so a read error is a build
	// defect. Keep the session usable with the rest.
	if skill, err := workflowSkill(); err == nil {
		out += "\n" + skill
	}
	return out
}
