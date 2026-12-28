package store

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
)

const mergedDateLayout = "2006-01-02"

// ProjectMerged lists the merge commits of the project's main branch whose
// committer date falls on a day from..to (YYYY-MM-DD in the server's time
// zone, both inclusive), riskiest first. Empty from and to mean the last
// UnreviewedMergedDays days, today included, the period the unreviewed badge
// counts, so the default view lists what the badge counts.
// When both are empty and sha names a merge commit, the range is the day of
// that commit, so a link to one merge opens the right day; a sha that cannot
// be resolved falls back to that default range.
// Git problems are notes in the result, never errors.
func (s *Store) ProjectMerged(ctx context.Context, prefix, from, to, sha string) (*model.MergedList, error) {
	if from == "" && to == "" && sha != "" {
		from = s.mergedDay(ctx, prefix, sha)
	}
	start, end, err := mergedRange(time.Now(), from, to)
	if err != nil {
		return nil, err
	}
	p, records, _, err := s.projectBranchRecords(ctx, prefix)
	if err != nil {
		return nil, err
	}
	repo, err := s.repositoryOf(ctx, p.ID, p.RepoPath)
	if err != nil {
		return nil, err
	}
	out := &model.MergedList{Items: []model.MergedItem{}, RepoPath: repo.path,
		From: start.Format(mergedDateLayout), To: end.Format(mergedDateLayout)}
	m, ok := repo.git.(gitstate.MergedLister)
	if !ok {
		out.Error = "merged list is not available"
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, gitstate.ListDeadline)
	defer cancel()
	// until is the last second of the "to" day.
	res := m.Merged(ctx, out.RepoPath, start, end.AddDate(0, 0, 1).Add(-time.Second))
	out.Error = res.Error
	if len(res.Commits) == 0 {
		return out, nil
	}
	prs, err := s.projectPullRequests(ctx, p.ID, res.WebURL)
	if err != nil {
		return nil, err
	}
	// The graph code resolves tasks for its commits, so the merges ride on a
	// graph that has no labels.
	g := &model.BranchGraph{Commits: make([]model.GraphCommit, len(res.Commits))}
	for i, c := range res.Commits {
		g.Commits[i] = model.GraphCommit{SHA: c.SHA, Subject: c.Subject}
	}
	fillCommitTasks(g, records, prs)
	shas := make([]string, len(res.Commits))
	for i, c := range res.Commits {
		shas[i] = c.SHA
	}
	var reviews map[string]*model.MergedReview
	var autoMerged, ownerMerged map[string]bool
	if err := s.readTx(ctx, func(tx *sql.Tx) error {
		var err error
		if reviews, err = mergeReviews(tx, p.ID, shas); err != nil {
			return err
		}
		if autoMerged, err = autoMerges(tx, p.ID, shas); err != nil {
			return err
		}
		ownerMerged, err = ownerMerges(tx, p.ID, shas)
		return err
	}); err != nil {
		return nil, err
	}
	patterns := model.EffectiveInstructionPaths(p.InstructionPaths)
	for i, c := range res.Commits {
		kinds, instruction := classifyMergedFiles(patterns, c.Files)
		item := model.MergedItem{
			SHA: c.SHA, Subject: c.Subject, MergedAt: c.MergedAt.In(time.Local),
			Tasks: g.Commits[i].Tasks, PullRequests: g.Commits[i].PullRequests,
			Branch:           mergedBranchName(c.Subject),
			Diff:             model.MergedDiff{Files: c.FileCount, Additions: c.Additions, Deletions: c.Deletions},
			Kinds:            kinds,
			InstructionFiles: instruction,
			Review:           reviews[c.SHA],
			AutoMerged:       autoMerged[c.SHA],
			OwnerMerged:      ownerMerged[c.SHA],
			RevertCommand:    "git revert -m 1 " + c.SHA,
		}
		item.ReviewReasons = reviewReasons(item)
		item.Risk = model.MergedRisk{
			Instruction: len(instruction) > 0,
			NoTask:      len(item.Tasks) == 0,
			Changes:     c.Additions + c.Deletions,
			NotDocsOnly: !slices.Equal(kinds, []string{model.MergedKindDocs}),
		}
		out.Items = append(out.Items, item)
	}
	slices.SortStableFunc(out.Items, func(a, b model.MergedItem) int {
		if c := compareRisk(b.Risk, a.Risk); c != 0 {
			return c
		}
		return b.MergedAt.Compare(a.MergedAt)
	})
	return out, nil
}

// reviewReasons says why a merge needs the owner's review. A merge the owner
// made with Merge or Merge and finish has none: they looked at it before it
// went in. Every other merge has at least one, the path it took.
func reviewReasons(item model.MergedItem) []string {
	reasons := []string{}
	if item.OwnerMerged {
		return reasons
	}
	if item.AutoMerged {
		reasons = append(reasons, model.ReviewReasonAutoMerged)
	} else {
		reasons = append(reasons, model.ReviewReasonOutsideFinish)
	}
	if len(item.Tasks) == 0 {
		reasons = append(reasons, model.ReviewReasonNoTask)
	}
	if len(item.InstructionFiles) > 0 {
		reasons = append(reasons, model.ReviewReasonInstruction)
	}
	return reasons
}

// mergedDay is the day (YYYY-MM-DD, server time zone) of the merge commit sha,
// or "" when it is not a merge commit of main or git cannot tell.
func (s *Store) mergedDay(ctx context.Context, prefix, sha string) string {
	_, repo, full, err := s.mainMerge(ctx, prefix, sha)
	if err != nil {
		return ""
	}
	d, ok := repo.git.(gitstate.MergeDater)
	if !ok {
		return ""
	}
	at, err := d.CommitDate(ctx, repo.path, full)
	if err != nil {
		return ""
	}
	return at.In(time.Local).Format(mergedDateLayout)
}

// mergedRange resolves from and to into the first and last day of the range
// at midnight in the server's time zone. Empty values fall back to the other
// one, and to the last UnreviewedMergedDays days (today included) when both
// are empty.
func mergedRange(now time.Time, from, to string) (time.Time, time.Time, error) {
	if from == "" && to == "" {
		today := now.In(time.Local)
		from = today.AddDate(0, 0, -(UnreviewedMergedDays - 1)).Format(mergedDateLayout)
		to = today.Format(mergedDateLayout)
	}
	if from == "" {
		from = to
	}
	if to == "" {
		to = from
	}
	start, err := time.ParseInLocation(mergedDateLayout, from, time.Local)
	if err != nil {
		return start, start, fmt.Errorf("%w: from must be a date like 2006-01-02", ErrInvalid)
	}
	end, err := time.ParseInLocation(mergedDateLayout, to, time.Local)
	if err != nil {
		return start, end, fmt.Errorf("%w: to must be a date like 2006-01-02", ErrInvalid)
	}
	if end.Before(start) {
		return start, end, fmt.Errorf("%w: to must not be before from", ErrInvalid)
	}
	return start, end, nil
}

// compareRisk orders risks from low to high, field by field in the order of
// the design: instruction files, no task, size, not docs only.
func compareRisk(a, b model.MergedRisk) int {
	return cmp.Or(
		compareBool(a.Instruction, b.Instruction),
		compareBool(a.NoTask, b.NoTask),
		cmp.Compare(a.Changes, b.Changes),
		compareBool(a.NotDocsOnly, b.NotDocsOnly),
	)
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

// classifyMergedFiles puts each file in the first class whose rule matches
// and returns the classes present in a fixed order, with the files that match
// the instruction globs. The rules are code, not configuration, because milepost
// tracks its own layout here.
func classifyMergedFiles(instructionPatterns, files []string) (kinds, instruction []string) {
	instruction = model.MatchInstructionPaths(instructionPatterns, files)
	isInstruction := make(map[string]bool, len(instruction))
	for _, f := range instruction {
		isInstruction[f] = true
	}
	present := map[string]bool{}
	for _, f := range files {
		present[mergedKind(f, isInstruction[f])] = true
	}
	kinds = []string{}
	for _, k := range []string{model.MergedKindInstruction, model.MergedKindDocs, model.MergedKindWeb,
		model.MergedKindGo, model.MergedKindOther} {
		if present[k] {
			kinds = append(kinds, k)
		}
	}
	return kinds, instruction
}

func mergedKind(file string, instruction bool) string {
	base := path.Base(file)
	switch {
	case instruction:
		return model.MergedKindInstruction
	case strings.HasPrefix(file, "docs/") || strings.HasSuffix(file, ".md"):
		return model.MergedKindDocs
	case strings.HasPrefix(file, "web/"):
		return model.MergedKindWeb
	case strings.HasSuffix(file, ".go") || base == "go.mod" || base == "go.sum":
		return model.MergedKindGo
	}
	return model.MergedKindOther
}

// mergedBranchName reads the merged branch from a merge subject.
func mergedBranchName(subject string) string {
	for _, re := range mergedBranchRes {
		if m := re.FindStringSubmatch(subject); m != nil {
			return m[1]
		}
	}
	return ""
}
