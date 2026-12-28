package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
)

// draftFileLimit caps the changed files listed in a prevention draft, so that
// a merge of thousands of files still makes a body that can be edited.
const draftFileLimit = 200

// MergedPreventionDraft builds the draft of a task that would prevent a
// problem found in a merge commit of the project's main branch. It creates
// nothing: the client saves the draft with the task create endpoint. sha may
// be abbreviated. note is the owner's note from the review panel, which may
// not be saved yet. defaultLanguage applies when the project sets none.
func (s *Store) MergedPreventionDraft(ctx context.Context, prefix, sha, note, defaultLanguage string) (*model.PreventionDraft, error) {
	p, repo, full, err := s.mainMerge(ctx, prefix, sha)
	if err != nil {
		return nil, err
	}
	r, ok := repo.git.(gitstate.MergeReader)
	if !ok {
		return nil, fmt.Errorf("%w: merge commit %s", ErrNotFound, sha)
	}
	gctx, cancel := context.WithTimeout(ctx, gitstate.ListDeadline)
	defer cancel()
	res := r.MergeCommit(gctx, repo.path, full)
	if len(res.Commits) == 0 {
		return nil, fmt.Errorf("read merge commit %s: %s", full, res.Error)
	}
	c := res.Commits[0]
	_, records, _, err := s.projectBranchRecords(ctx, prefix)
	if err != nil {
		return nil, err
	}
	prs, err := s.projectPullRequests(ctx, p.ID, res.WebURL)
	if err != nil {
		return nil, err
	}
	// Tasks are resolved as in the merged list, through a one-commit graph.
	g := &model.BranchGraph{Commits: []model.GraphCommit{{SHA: c.SHA, Subject: c.Subject}}}
	fillCommitTasks(g, records, prs)
	language := defaultLanguage
	if p.RefineLanguage != nil && *p.RefineLanguage != "" {
		language = *p.RefineLanguage
	}
	d := buildPreventionDraft(preventionSource{
		SHA: c.SHA, Subject: c.Subject, Branch: mergedBranchName(c.Subject),
		Tasks: g.Commits[0].Tasks, Note: note, Files: c.Files,
		InstructionPatterns: model.EffectiveInstructionPaths(p.InstructionPaths),
		Language:            language,
	})
	return &d, nil
}

// preventionSource is what a prevention draft is made of.
type preventionSource struct {
	SHA, Subject, Branch, Note string
	Tasks                      []model.ProjectBranchTask
	Files                      []string
	InstructionPatterns        []string
	// Language is a language name as in refine_language ("Japanese").
	Language string
}

// draftText is the fixed wording of a draft in one language. The draft is
// built without a model, so only the languages here are translated and any
// other one gets English.
type draftText struct {
	titlePrefix, merge, mergeCommit, branch, task, note, files, more, caught string
	checks                                                                   []string
}

var draftEnglish = draftText{
	titlePrefix: "Prevent: ", merge: "Merge", mergeCommit: "Merge commit", branch: "Branch",
	task: "Task", note: "Note", files: "Changed files", more: "and %d more",
	caught: "What should have caught this",
	checks: []string{"Lint", "Test", "Type check", "Instruction"},
}

var draftJapaneseText = draftText{
	titlePrefix: "再発防止: ", merge: "マージ", mergeCommit: "マージコミット", branch: "ブランチ",
	task: "タスク", note: "メモ", files: "変更ファイル", more: "ほか %d 件",
	caught: "何で防げたか",
	checks: []string{"Lint", "テスト", "型チェック", "指示"},
}

// draftJapanese reports whether a refine_language value names Japanese.
func draftJapanese(language string) bool {
	l := strings.ToLower(strings.TrimSpace(language))
	return l == "ja" || strings.HasPrefix(l, "ja-") || strings.HasPrefix(l, "ja_") ||
		strings.HasPrefix(l, "japanese") || strings.Contains(l, "日本語")
}

// buildPreventionDraft writes the draft of design section 5: the title from
// the first task or the merge subject, and a body with the merge, the tasks,
// the note, the changed files by kind and a section for the owner to fill in.
func buildPreventionDraft(src preventionSource) model.PreventionDraft {
	t := draftEnglish
	if draftJapanese(src.Language) {
		t = draftJapaneseText
	}
	subject := src.Subject
	related := []string{}
	for _, task := range src.Tasks {
		related = append(related, task.DisplayID)
	}
	if len(src.Tasks) > 0 {
		subject = src.Tasks[0].Title
	}

	var b strings.Builder
	fmt.Fprintf(&b, "## %s\n\n- %s: `%s`\n", t.merge, t.mergeCommit, src.SHA)
	if src.Branch != "" {
		fmt.Fprintf(&b, "- %s: `%s`\n", t.branch, src.Branch)
	}
	for _, task := range src.Tasks {
		// A bare display ID is linked by the Markdown renderer.
		fmt.Fprintf(&b, "- %s: %s %s\n", t.task, task.DisplayID, task.Title)
	}
	if note := strings.TrimSpace(src.Note); note != "" {
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", t.note, note)
	}
	if len(src.Files) > 0 {
		fmt.Fprintf(&b, "\n## %s\n", t.files)
		writeDraftFiles(&b, src.InstructionPatterns, src.Files, t.more)
	}
	fmt.Fprintf(&b, "\n## %s\n\n", t.caught)
	for _, c := range t.checks {
		fmt.Fprintf(&b, "- %s:\n", c)
	}
	return model.PreventionDraft{Title: t.titlePrefix + subject, Body: b.String(), RelatedTo: related}
}

// writeDraftFiles lists the files under a heading per kind, in the kind order
// of the merged list, and stops after draftFileLimit paths.
func writeDraftFiles(b *strings.Builder, patterns, files []string, more string) {
	isInstruction := map[string]bool{}
	for _, f := range model.MatchInstructionPaths(patterns, files) {
		isInstruction[f] = true
	}
	byKind := map[string][]string{}
	for _, f := range files {
		k := mergedKind(f, isInstruction[f])
		byKind[k] = append(byKind[k], f)
	}
	left := draftFileLimit
	for _, k := range []string{model.MergedKindInstruction, model.MergedKindDocs, model.MergedKindWeb,
		model.MergedKindGo, model.MergedKindOther} {
		if len(byKind[k]) == 0 || left == 0 {
			continue
		}
		fmt.Fprintf(b, "\n### %s\n\n", k)
		for _, f := range byKind[k] {
			if left == 0 {
				break
			}
			fmt.Fprintf(b, "- `%s`\n", f)
			left--
		}
	}
	if n := len(files) - draftFileLimit; n > 0 {
		fmt.Fprintf(b, "- "+more+"\n", n)
	}
}
