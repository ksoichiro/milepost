package store

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
)

// Commit counts of ProjectBranchGraph. One git log reads them, so the bound
// is about what a screen can draw, not about git cost.
const (
	DefaultGraphCommits = 300
	MaxGraphCommits     = 3000
)

// ProjectBranchGraph describes the commit graph of a project's local
// branches with the branches as labels. limit 0 uses DefaultGraphCommits.
// Git problems are notes in the result, never errors.
func (s *Store) ProjectBranchGraph(ctx context.Context, prefix string, limit int) (*model.BranchGraph, error) {
	if limit == 0 {
		limit = DefaultGraphCommits
	}
	if limit < 0 || limit > MaxGraphCommits {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalid, MaxGraphCommits)
	}
	p, records, order, err := s.projectBranchRecords(ctx, prefix)
	if err != nil {
		return nil, err
	}
	repo, err := s.repositoryOf(ctx, p.ID, p.RepoPath)
	if err != nil {
		return nil, err
	}
	out := &model.BranchGraph{Commits: []model.GraphCommit{}, Branches: []model.ProjectBranch{},
		Unplaced: []model.ProjectBranch{}, Tags: []model.GraphTag{}, RepoPath: repo.path}
	g, ok := repo.git.(gitstate.Grapher)
	if !ok {
		out.Error = "branch graph is not available"
		return out, nil
	}
	// Judging the labels costs a few git commands each, like a list page.
	ctx, cancel := context.WithTimeout(ctx, gitstate.ListDeadline)
	defer cancel()
	res := g.Graph(ctx, out.RepoPath, limit)
	out.Error = res.Error
	out.Truncated = res.Truncated
	out.WebURL = res.WebURL
	if res.Tags != nil {
		out.Tags = res.Tags
	}
	if res.Commits != nil {
		out.Commits = res.Commits
	}
	// The labels are judged together: main is worked out once and the
	// branches are checked concurrently.
	type label struct{ name, sha string }
	var labels []label
	exists := map[string]bool{}
	for _, b := range res.Refs {
		exists[b.Name] = true
		// The main branch is what the others merge into; it has no merge state of its own.
		if b.Name != res.Main {
			labels = append(labels, label{b.Name, ""})
		}
	}
	// A failed read has no refs either: listing every record as gone would
	// bury the note.
	var gone []goneBranch
	if res.Error == "" {
		gone = placeGone(out, order, records, exists)
		for _, g := range gone {
			labels = append(labels, label{g.name, g.sha})
		}
	}
	merges := evaluateAll(ctx, repo, len(labels), func(i int) (string, string) { return labels[i].name, labels[i].sha })
	byLabel := make(map[string]model.BranchMerge, len(labels))
	for i, l := range labels {
		byLabel[l.name] = merges[i]
	}
	for _, b := range res.Refs {
		at := b.CommittedAt
		pb := model.ProjectBranch{Name: b.Name, Exists: true, Tip: b.Tip, Subject: b.Subject, CommittedAt: &at,
			Worktree: b.Worktree, Tasks: branchTasks(records[b.Name])}
		if b.Name == res.Main {
			pb.Merge = model.BranchMerge{Stage: model.BranchStageBranch, Tip: b.Tip}
		} else {
			pb.Merge = byLabel[b.Name]
		}
		out.Branches = append(out.Branches, pb)
	}
	for _, g := range gone {
		at := g.commit.CommittedAt
		out.Branches = append(out.Branches, model.ProjectBranch{Name: g.name, Tip: g.sha, Subject: g.commit.Subject,
			CommittedAt: &at, Merge: byLabel[g.name], Tasks: branchTasks(records[g.name])})
	}
	prs, err := s.projectPullRequests(ctx, p.ID, out.WebURL)
	if err != nil {
		return nil, err
	}
	fillCommitTasks(out, records, prs)
	return out, nil
}

// evaluateAll judges n branches, item(i) naming the i-th. It uses the batch
// interface when the evaluator has one and falls back to one call per branch.
func evaluateAll(ctx context.Context, repo repository, n int, item func(i int) (name, sha string)) []model.BranchMerge {
	items := make([]gitstate.EvalItem, n)
	for i := range items {
		items[i].Branch, items[i].HeadSHA = item(i)
	}
	if b, ok := repo.git.(gitstate.BatchEvaluator); ok {
		return b.EvaluateMany(ctx, repo.path, items)
	}
	res := make([]model.BranchMerge, n)
	for i, it := range items {
		if ctx.Err() != nil {
			res[i] = model.BranchMerge{Stage: model.BranchStageBranch, Error: "not judged: the branch graph took too long"}
			continue
		}
		res[i] = repo.git.Evaluate(ctx, repo.path, it.Branch, it.HeadSHA)
	}
	return res
}

// goneBranch is a recorded branch that git no longer has but whose recorded
// commit is in the graph.
type goneBranch struct {
	name, sha string
	commit    model.GraphCommit
}

// placeGone finds the recorded branches that git no longer has on their
// recorded commit when it is in the graph, and lists the rest as unplaced.
// The caller judges and adds the placed ones.
func placeGone(out *model.BranchGraph, order []string, records map[string][]recordedBranch, exists map[string]bool) []goneBranch {
	inGraph := map[string]model.GraphCommit{}
	for _, c := range out.Commits {
		inGraph[c.SHA] = c
	}
	var placedGone []goneBranch
	for _, name := range order {
		if exists[name] {
			continue
		}
		sha := recordedHead(records[name])
		c, placed := inGraph[sha]
		if !placed {
			// There can be hundreds of these, so they are not judged.
			out.Unplaced = append(out.Unplaced, model.ProjectBranch{Name: name, Tip: sha, Tasks: branchTasks(records[name])})
			continue
		}
		placedGone = append(placedGone, goneBranch{name: name, sha: sha, commit: c})
	}
	return placedGone
}

type recordedPR struct {
	recordID, url, displayID, title string
	number                          int64
}

// projectPullRequests reads the pull requests recorded on the project's tasks.
// With a known webURL, those of other repositories are left out, so the same
// number elsewhere does not match.
func (s *Store) projectPullRequests(ctx context.Context, projectID, webURL string) (map[int64][]recordedPR, error) {
	prs := map[int64][]recordedPR{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(
			`SELECT pr.id, pr.url, pr.number, p.prefix || '-' || t.number, t.title
			 FROM pull_requests pr JOIN tasks t ON t.id = pr.task_id
			 JOIN projects p ON p.id = t.project_id
			 WHERE t.project_id = ? ORDER BY pr.created_at, pr.id`, projectID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r recordedPR
			if err := rows.Scan(&r.recordID, &r.url, &r.number, &r.displayID, &r.title); err != nil {
				return err
			}
			if webURL != "" && !strings.HasPrefix(r.url, webURL+"/") {
				continue
			}
			prs[r.number] = append(prs[r.number], r)
		}
		return rows.Err()
	})
	return prs, err
}

var (
	prNumberRe = regexp.MustCompile(`#(\d+)\b`)
	// GitHub's merge commit and git's own merge message name the branch.
	mergedBranchRes = []*regexp.Regexp{
		regexp.MustCompile(`^Merge pull request #\d+ from [^/\s]+/(\S+)`),
		regexp.MustCompile(`^Merge branch '([^']+)'`),
	}
)

// fillCommitTasks adds to each commit the tasks milepost knows for it: through a
// recorded pull request named as #N in its subject, through the branch its
// merge subject names, or as the recorded merge commit of a branch. Tasks
// already on a label of the commit are not repeated.
func fillCommitTasks(out *model.BranchGraph, records map[string][]recordedBranch, prs map[int64][]recordedPR) {
	mergedBy := map[string][]recordedBranch{}
	for _, rs := range records {
		for _, r := range rs {
			if r.mergeCommit != "" {
				mergedBy[r.mergeCommit] = append(mergedBy[r.mergeCommit], r)
			}
		}
	}
	onLabels := map[string]map[string]bool{}
	for _, b := range out.Branches {
		if onLabels[b.Tip] == nil {
			onLabels[b.Tip] = map[string]bool{}
		}
		for _, t := range b.Tasks {
			onLabels[b.Tip][t.DisplayID] = true
		}
	}
	for i := range out.Commits {
		c := &out.Commits[i]
		c.Tasks = []model.ProjectBranchTask{}
		c.PullRequests = []model.GraphPullRequest{}
		seen := map[string]bool{}
		for id := range onLabels[c.SHA] {
			seen[id] = true
		}
		add := func(t model.ProjectBranchTask) {
			if !seen[t.DisplayID] {
				seen[t.DisplayID] = true
				c.Tasks = append(c.Tasks, t)
			}
		}
		for _, m := range prNumberRe.FindAllStringSubmatch(c.Subject, -1) {
			n, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil {
				continue
			}
			for _, pr := range prs[n] {
				if !slices.ContainsFunc(c.PullRequests, func(g model.GraphPullRequest) bool { return g.URL == pr.url }) {
					c.PullRequests = append(c.PullRequests, model.GraphPullRequest{Number: n, URL: pr.url})
				}
				add(model.ProjectBranchTask{DisplayID: pr.displayID, Title: pr.title, RecordID: pr.recordID})
			}
		}
		for _, re := range mergedBranchRes {
			if m := re.FindStringSubmatch(c.Subject); m != nil {
				for _, t := range branchTasks(records[m[1]]) {
					add(t)
				}
			}
		}
		for _, t := range branchTasks(mergedBy[c.SHA]) {
			add(t)
		}
	}
}
