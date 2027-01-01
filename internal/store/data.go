package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/cron"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/snapshot"
)

// Export returns every project (archived included) with its types, statuses,
// milestones, tasks, comments and activity, plus all relations. Events are an
// outbox and are not part of the snapshot. All of it is in memory at once, so
// the server uses ExportStream.
func (s *Store) Export(ctx context.Context) (*model.Snapshot, error) {
	var snap *model.Snapshot
	err := s.ExportStream(ctx, func(src snapshot.Source) error {
		var err error
		snap, err = snapshot.Collect(src)
		return err
	})
	if err != nil {
		return nil, err
	}
	return snap, nil
}

// ExportStream calls fn with a source that reads the tasks from the database
// one at a time. The source sees one state of the database and is only valid
// until fn returns. The WAL cannot shrink until then, so fn must not wait for
// a client.
func (s *Store) ExportStream(ctx context.Context, fn func(snapshot.Source) error) error {
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		head, err := exportHead(tx)
		if err != nil {
			return err
		}
		return fn(&dbSource{tx: tx, head: head})
	})
	if err != nil {
		return fmt.Errorf("export: %w", err)
	}
	return nil
}

// dbSource reads each result set completely before the next query so that
// only one is open on the transaction at a time.
type dbSource struct {
	tx   *sql.Tx
	head *model.Snapshot
}

func (d *dbSource) Head() *model.Snapshot { return d.head }

func (d *dbSource) EachTask(fn func(project int, t *model.TaskSnapshot) error) error {
	for i, p := range d.head.Projects {
		ids, err := queryAll(d.tx, `SELECT id FROM tasks WHERE project_id = ? ORDER BY number`, func(r rowScanner) (*string, error) {
			var id string
			return &id, r.Scan(&id)
		}, p.ID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			t, err := exportTask(d.tx, id)
			if err != nil {
				return fmt.Errorf("task %s: %w", id, err)
			}
			if err := fn(i, t); err != nil {
				return err
			}
		}
	}
	return nil
}

// exportTask reads a task with everything that belongs to it.
func exportTask(tx *sql.Tx, id string) (*model.TaskSnapshot, error) {
	task, err := scanTask(tx.QueryRow(taskSelect+` WHERE t.id = ?`, id))
	if err != nil {
		return nil, err
	}
	labels, err := loadTaskLabels(tx, []string{id})
	if err != nil {
		return nil, err
	}
	task.Labels = orEmpty(labels[id])
	t := &model.TaskSnapshot{Task: *task, Images: []model.Image{}}
	if t.Comments, err = queryAll(tx, commentSelect+` WHERE task_id = ? ORDER BY created_at, id`, scanComment, id); err != nil {
		return nil, err
	}
	if t.Activity, err = queryAll(tx, activitySelect+` WHERE task_id = ? ORDER BY created_at, id`, scanActivity, id); err != nil {
		return nil, err
	}
	if t.PullRequests, err = queryAll(tx, `SELECT `+prCols+` FROM pull_requests WHERE task_id = ? ORDER BY created_at, id`, scanPullRequest, id); err != nil {
		return nil, err
	}
	if t.Branches, err = queryAll(tx, `SELECT `+branchCols+` FROM task_branches WHERE task_id = ? ORDER BY created_at, id`, scanBranchSnapshot, id); err != nil {
		return nil, err
	}
	imgs, err := queryAll(tx, `SELECT task_id, comment_id, image_id FROM task_images WHERE task_id = ? ORDER BY position`, scanImageRow, id)
	if err != nil {
		return nil, err
	}
	ofComment := map[string][]model.Image{}
	for _, r := range imgs {
		if r.commentID == "" {
			t.Images = append(t.Images, newImage(r.imageID))
		} else {
			ofComment[r.commentID] = append(ofComment[r.commentID], newImage(r.imageID))
		}
	}
	for i := range t.Comments {
		if imgs, ok := ofComment[t.Comments[i].ID]; ok {
			t.Comments[i].Images = imgs
		}
	}
	t.Comments, t.Activity = orEmpty(t.Comments), orEmpty(t.Activity)
	t.PullRequests, t.Branches = orEmpty(t.PullRequests), orEmpty(t.Branches)
	return t, nil
}

// orEmpty makes a missing list an empty one, which is [] in JSON and not null.
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// exportHead reads everything but the tasks.
func exportHead(tx *sql.Tx) (*model.Snapshot, error) {
	snap := &model.Snapshot{
		Version:    model.SnapshotVersion,
		ExportedAt: time.Now().UTC(),
		Projects:   []model.ProjectSnapshot{},
		Relations:  []model.Relation{},
	}
	projects, err := queryAll(tx, `SELECT `+projectCols+` FROM projects ORDER BY prefix`, scanProject)
	if err != nil {
		return nil, err
	}
	types, err := queryAll(tx, `SELECT `+typeCols+` FROM task_types ORDER BY rank, id`, scanType)
	if err != nil {
		return nil, err
	}
	statuses, err := queryAll(tx, `SELECT `+statusCols+` FROM statuses ORDER BY rank, id`, scanStatus)
	if err != nil {
		return nil, err
	}
	milestones, err := queryAll(tx, `SELECT `+milestoneCols+` FROM milestones ORDER BY rank, id`, scanMilestone)
	if err != nil {
		return nil, err
	}
	labels, err := queryAll(tx, `SELECT `+labelCols+` FROM labels ORDER BY lower(name), id`, scanLabel)
	if err != nil {
		return nil, err
	}
	relations, err := queryAll(tx,
		`SELECT task_a_id, task_b_id, kind, created_at FROM relations ORDER BY task_a_id, task_b_id, kind`, scanRelation)
	if err != nil {
		return nil, err
	}
	aliases, err := queryAll(tx,
		`SELECT project_id, number, task_id, created_at FROM task_aliases ORDER BY project_id, number`, scanAliasRow)
	if err != nil {
		return nil, err
	}

	reviews, err := queryAll(tx,
		`SELECT project_id, merge_commit, verdict, note, actor, created_at, updated_at FROM merge_reviews
		 ORDER BY project_id, merge_commit`, scanMergeReviewRow)
	if err != nil {
		return nil, err
	}

	autoMerges, err := queryAll(tx,
		`SELECT project_id, merge_commit, created_at FROM auto_merges ORDER BY project_id, merge_commit`, scanAutoMergeRow)
	if err != nil {
		return nil, err
	}

	ownerMerges, err := queryAll(tx,
		`SELECT project_id, merge_commit, created_at FROM owner_merges ORDER BY project_id, merge_commit`, scanAutoMergeRow)
	if err != nil {
		return nil, err
	}

	schedules, err := queryAll(tx, `SELECT `+scheduleCols+` FROM schedules ORDER BY created_at, id`, scanSchedule)
	if err != nil {
		return nil, err
	}
	scheduleRuns, err := queryAll(tx,
		`SELECT task_id, schedule_id, slot_at, created_at FROM schedule_runs ORDER BY schedule_id, slot_at, task_id`, scanScheduleRun)
	if err != nil {
		return nil, err
	}

	byProject := map[string]*model.ProjectSnapshot{}
	for _, p := range projects {
		snap.Projects = append(snap.Projects, model.ProjectSnapshot{
			Project:      p,
			TaskTypes:    []model.TaskType{},
			Statuses:     []model.Status{},
			Milestones:   []model.Milestone{},
			Labels:       []model.Label{},
			Tasks:        []model.TaskSnapshot{},
			Schedules:    []model.Schedule{},
			ScheduleRuns: []model.ScheduleRun{},
		})
	}
	for i := range snap.Projects {
		byProject[snap.Projects[i].ID] = &snap.Projects[i]
	}
	for _, x := range types {
		p := byProject[x.ProjectID]
		p.TaskTypes = append(p.TaskTypes, x)
	}
	for _, x := range statuses {
		p := byProject[x.ProjectID]
		p.Statuses = append(p.Statuses, x)
	}
	for _, x := range milestones {
		p := byProject[x.ProjectID]
		p.Milestones = append(p.Milestones, x)
	}
	for _, x := range labels {
		p := byProject[x.ProjectID]
		p.Labels = append(p.Labels, x)
	}
	scheduleProject := map[string]string{}
	for _, x := range schedules {
		p := byProject[x.ProjectID]
		p.Schedules = append(p.Schedules, x)
		scheduleProject[x.ID] = x.ProjectID
	}
	for _, x := range scheduleRuns {
		p := byProject[scheduleProject[x.ScheduleID]]
		p.ScheduleRuns = append(p.ScheduleRuns, x)
	}
	for _, a := range aliases {
		p := byProject[a.projectID]
		p.TaskAliases = append(p.TaskAliases, a.alias)
	}
	for _, r := range reviews {
		p := byProject[r.projectID]
		p.MergeReviews = append(p.MergeReviews, r.review)
	}
	for _, r := range autoMerges {
		p := byProject[r.projectID]
		p.AutoMerges = append(p.AutoMerges, r.merge)
	}
	for _, r := range ownerMerges {
		p := byProject[r.projectID]
		p.OwnerMerges = append(p.OwnerMerges, r.merge)
	}
	snap.Relations = append(snap.Relations, relations...)
	if snap.WorkKinds, err = listWorkKindsTx(tx); err != nil {
		return nil, err
	}
	if snap.SavedFilters, err = listSavedFiltersTx(tx); err != nil {
		return nil, err
	}
	return snap, nil
}

// aliasRow is a task_aliases row with the project it belongs to.
type aliasRow struct {
	projectID string
	alias     model.TaskAlias
}

func scanAliasRow(r rowScanner) (*aliasRow, error) {
	var a aliasRow
	var created string
	if err := r.Scan(&a.projectID, &a.alias.Number, &a.alias.TaskID, &created); err != nil {
		return nil, err
	}
	at, err := parseTime(created)
	if err != nil {
		return nil, err
	}
	a.alias.CreatedAt = at
	return &a, nil
}

// mergeReviewRow is a merge_reviews row with the project it belongs to.
type mergeReviewRow struct {
	projectID string
	review    model.MergeReviewSnapshot
}

func scanMergeReviewRow(r rowScanner) (*mergeReviewRow, error) {
	var m mergeReviewRow
	var created, updated string
	if err := r.Scan(&m.projectID, &m.review.MergeCommit, &m.review.Verdict, &m.review.Note, &m.review.Actor,
		&created, &updated); err != nil {
		return nil, err
	}
	var err error
	if m.review.CreatedAt, m.review.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &m, nil
}

// autoMergeRow is an auto_merges row with the project it belongs to.
type autoMergeRow struct {
	projectID string
	merge     model.AutoMergeSnapshot
}

func scanAutoMergeRow(r rowScanner) (*autoMergeRow, error) {
	var a autoMergeRow
	var created string
	if err := r.Scan(&a.projectID, &a.merge.MergeCommit, &created); err != nil {
		return nil, err
	}
	var err error
	if a.merge.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	return &a, nil
}

// queryAll runs q with args and scans every row with scan.
func queryAll[T any](tx *sql.Tx, q string, scan func(rowScanner) (*T, error), args ...any) ([]T, error) {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

type imageRow struct{ taskID, commentID, imageID string }

func scanImageRow(r rowScanner) (*imageRow, error) {
	var x imageRow
	if err := r.Scan(&x.taskID, &x.commentID, &x.imageID); err != nil {
		return nil, err
	}
	return &x, nil
}

const activitySelect = `SELECT id, task_id, actor, at, field, old_value, new_value FROM activity`

func scanActivity(r rowScanner) (*model.Activity, error) {
	var a model.Activity
	var at string
	var oldV, newV sql.NullString
	if err := r.Scan(&a.ID, &a.TaskID, &a.Actor, &at, &a.Field, &oldV, &newV); err != nil {
		return nil, err
	}
	var err error
	if a.At, err = parseTime(at); err != nil {
		return nil, err
	}
	a.OldValue, a.NewValue = nullStr(oldV), nullStr(newV)
	return &a, nil
}

const prCols = `id, task_id, url, number, branch, agent_id, actor, created_at, updated_at`

func scanPullRequest(r rowScanner) (*model.PullRequestSnapshot, error) {
	var p model.PullRequestSnapshot
	var created, updated string
	if err := r.Scan(&p.ID, &p.TaskID, &p.URL, &p.Number, &p.Branch, &p.AgentID, &p.Actor, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	if p.CreatedAt, p.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &p, nil
}

const branchCols = `id, task_id, branch, head_sha, agent_id, actor, merge_commit, created_at, updated_at`

func scanBranchSnapshot(r rowScanner) (*model.TaskBranchSnapshot, error) {
	var b model.TaskBranchSnapshot
	var created, updated string
	if err := r.Scan(&b.ID, &b.TaskID, &b.Branch, &b.HeadSHA, &b.AgentID, &b.Actor, &b.MergeCommit, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	if b.CreatedAt, b.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &b, nil
}

func scanRelation(r rowScanner) (*model.Relation, error) {
	var rel model.Relation
	var created string
	if err := r.Scan(&rel.TaskAID, &rel.TaskBID, &rel.Kind, &created); err != nil {
		return nil, err
	}
	var err error
	rel.CreatedAt, err = parseTime(created)
	if err != nil {
		return nil, err
	}
	return &rel, nil
}

// Import loads a snapshot that is in memory. See ImportSource.
func (s *Store) Import(ctx context.Context, snap *model.Snapshot) error {
	if snap == nil {
		return fmt.Errorf("%w: unsupported snapshot version", ErrInvalid)
	}
	return s.ImportSource(ctx, snapshot.FromModel(snap))
}

// ImportSource loads a snapshot into an empty database in one transaction,
// preserving IDs, numbers, ranks, actors and timestamps, then rebuilds the
// search index. It returns ErrConflict when any project already exists. It
// reads the tasks of src twice: to check all of them, then to insert them.
func (s *Store) ImportSource(ctx context.Context, src snapshot.Source) error {
	if v := src.Head().Version; v < 1 || v > model.SnapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version", ErrInvalid)
	}
	if err := validateSnapshot(ctx, src); err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&n); err != nil {
			return fmt.Errorf("count projects: %w", err)
		}
		if n > 0 {
			return fmt.Errorf("%w: import requires an empty database", ErrConflict)
		}
		// Tasks may reference parents that are inserted later.
		if _, err := tx.Exec(`PRAGMA defer_foreign_keys = ON`); err != nil {
			return fmt.Errorf("defer foreign keys: %w", err)
		}
		if err := insertSnapshot(tx, src); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: %v", ErrInvalid, err)
			}
			return fmt.Errorf("import: %w", err)
		}
		return nil
	})
}

// snapshotTasks is what validateSnapshot keeps of the tasks of a project.
type snapshotTasks struct {
	types, statuses, milestones, labels map[string]bool
	ids                                 map[string]bool
	numbers                             map[int64]bool
}

// validateSnapshot checks referential integrity before anything is written. Of
// the tasks it keeps the IDs and the numbers only.
func validateSnapshot(ctx context.Context, src snapshot.Source) error {
	snap := src.Head()
	invalid := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
	}
	seen := map[string]string{} // id -> kind, for duplicate detection
	claim := func(kind, id string) error {
		if id == "" {
			return invalid("%s has an empty id", kind)
		}
		if prev, ok := seen[id]; ok {
			return invalid("duplicate id %s (%s and %s)", id, prev, kind)
		}
		seen[id] = kind
		return nil
	}
	kindNames := map[string]bool{}
	for _, k := range snap.WorkKinds {
		if err := claim("work kind", k.ID); err != nil {
			return err
		}
		if _, err := model.NormalizeWorkKind(model.CreateWorkKindInput{Name: k.Name, Color: k.Color, Description: k.Description,
			RefineInstructions: k.RefineInstructions, AgentInstructions: k.AgentInstructions, SkipAutoStart: k.SkipAutoStart}); err != nil {
			return invalid("%s", err.Error())
		}
		if kindNames[strings.ToLower(k.Name)] {
			return invalid("duplicate work kind %q", k.Name)
		}
		kindNames[strings.ToLower(k.Name)] = true
	}
	for _, p := range snap.Projects {
		for _, n := range p.WorkKinds {
			if !kindNames[strings.ToLower(n)] {
				return invalid("project %s uses work kind %q, which the snapshot does not define", p.Prefix, n)
			}
		}
	}
	prefixes := map[string]bool{}
	taskIDs := map[string]bool{}
	inbox := ""
	projects := make([]snapshotTasks, len(snap.Projects))
	for i, p := range snap.Projects {
		if err := claim("project", p.ID); err != nil {
			return err
		}
		// The API refuses such a prefix on create, and the Markdown export
		// turns it into a directory name.
		if !model.ValidPrefix(p.Prefix) {
			return invalid("invalid project prefix %q", p.Prefix)
		}
		if prefixes[p.Prefix] {
			return invalid("duplicate project prefix %s", p.Prefix)
		}
		prefixes[p.Prefix] = true
		if p.Integration != "" && !model.ValidIntegration(p.Integration) {
			return invalid("project %s has unknown integration %q", p.Prefix, p.Integration)
		}
		if _, err := normalizeMergeMethod(p.MergeMethod); err != nil {
			return invalid("project %s has unknown merge method %q", p.Prefix, p.MergeMethod)
		}
		if _, err := normalizeAutoMerge(p.AutoMerge); err != nil {
			return invalid("project %s has unknown auto merge mode %q", p.Prefix, p.AutoMerge)
		}
		source, err := normalizeCheckSource(p.AutoMergeCheckSource)
		if err != nil {
			return invalid("project %s has unknown auto merge check source %q", p.Prefix, p.AutoMergeCheckSource)
		}
		integrationMode := p.Integration
		if integrationMode == "" {
			integrationMode = model.IntegrationPR
		}
		if err := checkSourceFits(source, integrationMode); err != nil {
			return invalid("project %s: %v", p.Prefix, err)
		}
		if _, err := normalizeInstructionPaths(p.InstructionPaths); err != nil {
			return invalid("project %s: %v", p.Prefix, err)
		}
		if p.Inbox {
			if inbox != "" {
				return invalid("projects %s and %s are both the inbox", inbox, p.Prefix)
			}
			inbox = p.Prefix
			if err := checkInbox(p.Prefix, true, p.RepoPath != nil && *p.RepoPath != "", p.ArchivedAt != nil); err != nil {
				return err
			}
		}
		types, statuses, milestones := map[string]bool{}, map[string]bool{}, map[string]bool{}
		for _, x := range p.TaskTypes {
			if err := claim("task type", x.ID); err != nil {
				return err
			}
			if x.ProjectID != p.ID {
				return invalid("task type %s belongs to another project", x.ID)
			}
			types[x.ID] = true
		}
		for _, x := range p.Statuses {
			if err := claim("status", x.ID); err != nil {
				return err
			}
			if x.ProjectID != p.ID {
				return invalid("status %s belongs to another project", x.ID)
			}
			if _, err := model.ParseCategory(string(x.Category)); err != nil {
				return invalid("status %s: %v", x.ID, err)
			}
			statuses[x.ID] = true
		}
		for _, x := range p.Milestones {
			if err := claim("milestone", x.ID); err != nil {
				return err
			}
			if x.ProjectID != p.ID {
				return invalid("milestone %s belongs to another project", x.ID)
			}
			milestones[x.ID] = true
		}
		labelIDs := map[string]bool{}
		for _, x := range p.Labels {
			if err := claim("label", x.ID); err != nil {
				return err
			}
			if x.ProjectID != p.ID {
				return invalid("label %s belongs to another project", x.ID)
			}
			if err := validLabelColor(x.Color); err != nil {
				return invalid("label %s: invalid color", x.ID)
			}
			labelIDs[x.ID] = true
		}
		projects[i] = snapshotTasks{types: types, statuses: statuses, milestones: milestones, labels: labelIDs,
			ids: map[string]bool{}, numbers: map[int64]bool{}}
	}
	parents := map[string]string{}
	if err := src.EachTask(func(i int, t *model.TaskSnapshot) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, own := &snap.Projects[i], projects[i]
		if err := claim("task", t.ID); err != nil {
			return err
		}
		taskIDs[t.ID] = true
		own.ids[t.ID] = true
		own.numbers[t.Number] = true
		if t.ParentID != nil {
			parents[t.ID] = *t.ParentID
		}
		switch {
		case t.ProjectID != p.ID:
			return invalid("task %s belongs to another project", t.ID)
		case t.Number >= p.NextTaskNumber:
			return invalid("task %s number %d is not below next_task_number %d", t.ID, t.Number, p.NextTaskNumber)
		case !own.types[t.TypeID]:
			return invalid("task %s has unknown type %s", t.ID, t.TypeID)
		case !own.statuses[t.StatusID]:
			return invalid("task %s has unknown status %s", t.ID, t.StatusID)
		case t.MilestoneID != nil && !own.milestones[*t.MilestoneID]:
			return invalid("task %s has unknown milestone %s", t.ID, *t.MilestoneID)
		}
		for _, l := range t.Labels {
			if !own.labels[l.ID] {
				return invalid("task %s has unknown label %s", t.ID, l.ID)
			}
		}
		if t.Priority != nil {
			if _, err := model.ParsePriority(string(*t.Priority)); err != nil {
				return invalid("task %s: %v", t.ID, err)
			}
		}
		for _, c := range t.Comments {
			if err := claim("comment", c.ID); err != nil {
				return err
			}
			if c.TaskID != t.ID {
				return invalid("comment %s belongs to another task", c.ID)
			}
		}
		prURLs := map[string]bool{}
		for _, pr := range t.PullRequests {
			if err := claim("pull request", pr.ID); err != nil {
				return err
			}
			if pr.TaskID != t.ID {
				return invalid("pull request %s belongs to another task", pr.ID)
			}
			// Imported rows bypass LinkPullRequest, so enforce its invariants here.
			u, n, err := NormalizePRURL(pr.URL)
			if err != nil || u != pr.URL || n != pr.Number {
				return invalid("pull request %s has a malformed url or number", pr.ID)
			}
			if prURLs[pr.URL] {
				return invalid("pull request %s duplicates url %s on task %s", pr.ID, pr.URL, t.ID)
			}
			prURLs[pr.URL] = true
		}
		branchNames := map[string]bool{}
		for _, b := range t.Branches {
			if err := claim("branch", b.ID); err != nil {
				return err
			}
			if b.TaskID != t.ID {
				return invalid("branch %s belongs to another task", b.ID)
			}
			// Imported rows bypass RecordBranch, so enforce its invariants here.
			name, nameErr := normalizeBranch(b.Branch)
			sha, shaErr := normalizeHeadSHA(b.HeadSHA)
			if nameErr != nil || shaErr != nil || name != b.Branch || sha != b.HeadSHA {
				return invalid("branch %s has a malformed name or head_sha", b.ID)
			}
			if b.MergeCommit != "" && !shaPattern.MatchString(b.MergeCommit) {
				return invalid("branch %s has a malformed merge_commit", b.ID)
			}
			if branchNames[b.Branch] {
				return invalid("branch %s duplicates name %s on task %s", b.ID, b.Branch, t.ID)
			}
			branchNames[b.Branch] = true
		}
		for _, a := range t.Activity {
			if err := claim("activity", a.ID); err != nil {
				return err
			}
			if a.TaskID != t.ID {
				return invalid("activity %s belongs to another task", a.ID)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	// Aliases are checked once every task ID is known: an alias points at a
	// task that now lives in another project.
	for i, p := range snap.Projects {
		numbers := projects[i].numbers
		for _, a := range p.TaskAliases {
			switch {
			case a.Number <= 0 || a.Number >= p.NextTaskNumber:
				return invalid("task alias %s-%d is not between 1 and next_task_number %d", p.Prefix, a.Number, p.NextTaskNumber)
			case numbers[a.Number]:
				return invalid("task alias %s-%d duplicates a task or alias number", p.Prefix, a.Number)
			case !taskIDs[a.TaskID]:
				return invalid("task alias %s-%d references an unknown task %s", p.Prefix, a.Number, a.TaskID)
			}
			numbers[a.Number] = true
		}
	}
	for _, p := range snap.Projects {
		commits := map[string]bool{}
		for _, r := range p.MergeReviews {
			switch {
			case !shaPattern.MatchString(r.MergeCommit):
				return invalid("merge review %q of %s has a malformed merge_commit", r.MergeCommit, p.Prefix)
			case r.Verdict != model.MergedVerdictOK && r.Verdict != model.MergedVerdictProblem:
				return invalid("merge review %s of %s has an unknown verdict %q", r.MergeCommit, p.Prefix, r.Verdict)
			case commits[r.MergeCommit]:
				return invalid("merge review %s of %s is duplicated", r.MergeCommit, p.Prefix)
			}
			commits[r.MergeCommit] = true
		}
	}
	for _, p := range snap.Projects {
		commits := map[string]bool{}
		for _, a := range p.AutoMerges {
			switch {
			case !shaPattern.MatchString(a.MergeCommit):
				return invalid("auto merge %q of %s has a malformed merge_commit", a.MergeCommit, p.Prefix)
			case commits[a.MergeCommit]:
				return invalid("auto merge %s of %s is duplicated", a.MergeCommit, p.Prefix)
			}
			commits[a.MergeCommit] = true
		}
		commits = map[string]bool{}
		for _, a := range p.OwnerMerges {
			switch {
			case !shaPattern.MatchString(a.MergeCommit):
				return invalid("owner merge %q of %s has a malformed merge_commit", a.MergeCommit, p.Prefix)
			case commits[a.MergeCommit]:
				return invalid("owner merge %s of %s is duplicated", a.MergeCommit, p.Prefix)
			}
			commits[a.MergeCommit] = true
		}
	}
	// Schedules come after every task ID is known: a run points at a task that
	// may be in another project than its schedule.
	scheduleIDs := map[string]bool{}
	templates := map[string]bool{}
	for i, p := range snap.Projects {
		statusIDs, inProject := projects[i].statuses, projects[i].ids
		for _, x := range p.Schedules {
			if err := claim("schedule", x.ID); err != nil {
				return err
			}
			switch {
			case x.ProjectID != p.ID:
				return invalid("schedule %s belongs to another project", x.ID)
			case !inProject[x.TemplateTaskID]:
				return invalid("schedule %s has unknown template task %s", x.ID, x.TemplateTaskID)
			case templates[x.TemplateTaskID]:
				return invalid("schedule %s shares template task %s", x.ID, x.TemplateTaskID)
			case x.StatusID != nil && !statusIDs[*x.StatusID]:
				return invalid("schedule %s has unknown status %s", x.ID, *x.StatusID)
			}
			if _, err := cron.Parse(x.Cron); err != nil {
				return invalid("schedule %s: %v", x.ID, err)
			}
			templates[x.TemplateTaskID] = true
			scheduleIDs[x.ID] = true
		}
	}
	runTasks := map[string]bool{}
	for _, p := range snap.Projects {
		for _, x := range p.ScheduleRuns {
			switch {
			case !scheduleIDs[x.ScheduleID]:
				return invalid("schedule run of task %s references an unknown schedule %s", x.TaskID, x.ScheduleID)
			case !taskIDs[x.TaskID]:
				return invalid("schedule run references an unknown task %s", x.TaskID)
			case runTasks[x.TaskID]:
				return invalid("task %s has more than one schedule run", x.TaskID)
			}
			runTasks[x.TaskID] = true
		}
	}
	// After every project: a parent may be a task of any project.
	for id, parent := range parents {
		if !taskIDs[parent] {
			return invalid("task %s has unknown parent %s", id, parent)
		}
	}
	for _, r := range snap.Relations {
		if !taskIDs[r.TaskAID] || !taskIDs[r.TaskBID] {
			return invalid("relation %s/%s references an unknown task", r.TaskAID, r.TaskBID)
		}
		if r.Kind == relationRelated && r.TaskAID >= r.TaskBID {
			return invalid("relation %s/%s must list the smaller task id first", r.TaskAID, r.TaskBID)
		}
	}
	return nil
}

func insertSnapshot(tx *sql.Tx, src snapshot.Source) error {
	snap := src.Head()
	for _, f := range snap.SavedFilters {
		if _, err := tx.Exec(`INSERT INTO saved_filters (`+savedFilterCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			f.ID, f.Name, f.Query, f.Text, f.Judge, formatTime(f.CreatedAt), formatTime(f.UpdatedAt)); err != nil {
			return fmt.Errorf("insert saved filter %s: %w", f.Name, err)
		}
	}
	for _, k := range snap.WorkKinds {
		if _, err := tx.Exec(`INSERT INTO work_kinds (`+workKindCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			k.ID, k.Name, k.Color, k.Description, k.RefineInstructions, k.AgentInstructions, k.SkipAutoStart,
			formatTime(k.CreatedAt), formatTime(k.UpdatedAt)); err != nil {
			return fmt.Errorf("insert work kind %s: %w", k.Name, err)
		}
	}
	for _, p := range snap.Projects {
		files := p.AgentLocalFiles
		if files == nil {
			files = []string{}
		}
		localFiles, err := json.Marshal(files)
		if err != nil {
			return fmt.Errorf("encode agent_local_files of %s: %w", p.Prefix, err)
		}
		paths := p.InstructionPaths
		if paths == nil {
			paths = []string{}
		}
		instructionPaths, err := json.Marshal(paths)
		if err != nil {
			return fmt.Errorf("encode instruction_paths of %s: %w", p.Prefix, err)
		}
		kinds := p.WorkKinds
		if kinds == nil {
			kinds = []string{}
		}
		workKinds, err := json.Marshal(kinds)
		if err != nil {
			return fmt.Errorf("encode work_kinds of %s: %w", p.Prefix, err)
		}
		integration := p.Integration
		if integration == "" {
			integration = model.IntegrationPR
		}
		autoMerge, _ := normalizeAutoMerge(p.AutoMerge)
		checkSource, _ := normalizeCheckSource(p.AutoMergeCheckSource)
		if _, err := tx.Exec(`INSERT INTO projects (`+projectCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Prefix, p.Name, p.Description, p.NextTaskNumber, optTime(p.ArchivedAt),
			formatTime(p.CreatedAt), formatTime(p.UpdatedAt), p.RepoPath, p.RefineLanguage, p.RefineAutoApply, p.RefineAutoStart, p.RefineAutoBackend, p.RefineInstructions, p.RefineAnalysisEnabled, p.RefineReviewToTodo, p.MergedReviewEnabled, string(localFiles), string(instructionPaths), integration, p.MergeMethod, p.LaunchTemplate, p.RepoManaged, p.RepoCloneURL, p.Inbox, p.InboxAutoMove, p.InboxAutoSort, p.AgentAutoStart, string(workKinds), autoMerge, p.AutoMergeCheckCommand, checkSource, p.AgentAutoStartUnblocked, p.AutoCloseMerged); err != nil {
			return fmt.Errorf("insert project %s: %w", p.Prefix, err)
		}
		for _, x := range p.TaskTypes {
			if _, err := tx.Exec(`INSERT INTO task_types (`+typeCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				x.ID, x.ProjectID, x.Name, x.Rank, x.IsDefault, formatTime(x.CreatedAt), formatTime(x.UpdatedAt)); err != nil {
				return fmt.Errorf("insert task type %s: %w", x.ID, err)
			}
		}
		for _, x := range p.Statuses {
			if _, err := tx.Exec(`INSERT INTO statuses (`+statusCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				x.ID, x.ProjectID, x.Name, string(x.Category), x.Rank, x.IsDefault,
				formatTime(x.CreatedAt), formatTime(x.UpdatedAt)); err != nil {
				return fmt.Errorf("insert status %s: %w", x.ID, err)
			}
		}
		for _, x := range p.Milestones {
			if _, err := tx.Exec(`INSERT INTO milestones (`+milestoneCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				x.ID, x.ProjectID, x.Name, x.Description, x.Rank, x.TargetDate, optTime(x.CompletedAt),
				formatTime(x.CreatedAt), formatTime(x.UpdatedAt)); err != nil {
				return fmt.Errorf("insert milestone %s: %w", x.ID, err)
			}
		}
		for _, x := range p.Labels {
			if _, err := tx.Exec(`INSERT INTO labels (`+labelCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				x.ID, x.ProjectID, x.Name, x.Color, x.Description,
				formatTime(x.CreatedAt), formatTime(x.UpdatedAt)); err != nil {
				return fmt.Errorf("insert label %s: %w", x.ID, err)
			}
		}
	}
	if err := src.EachTask(func(_ int, t *model.TaskSnapshot) error {
		if err := insertTask(tx, t); err != nil {
			return err
		}
		return insertFTS(tx, t.ID)
	}); err != nil {
		return err
	}
	// After every project's tasks, since an alias points into another project.
	for _, p := range snap.Projects {
		for _, a := range p.TaskAliases {
			if _, err := tx.Exec(`INSERT INTO task_aliases (project_id, number, task_id, created_at) VALUES (?, ?, ?, ?)`,
				p.ID, a.Number, a.TaskID, formatTime(a.CreatedAt)); err != nil {
				return fmt.Errorf("insert task alias %s-%d: %w", p.Prefix, a.Number, err)
			}
		}
	}
	for _, p := range snap.Projects {
		for _, r := range p.MergeReviews {
			if _, err := tx.Exec(`INSERT INTO merge_reviews (project_id, merge_commit, verdict, note, actor, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				p.ID, r.MergeCommit, r.Verdict, r.Note, r.Actor, formatTime(r.CreatedAt), formatTime(r.UpdatedAt)); err != nil {
				return fmt.Errorf("insert merge review %s of %s: %w", r.MergeCommit, p.Prefix, err)
			}
		}
	}
	for _, p := range snap.Projects {
		for _, a := range p.AutoMerges {
			if _, err := tx.Exec(`INSERT INTO auto_merges (project_id, merge_commit, created_at) VALUES (?, ?, ?)`,
				p.ID, a.MergeCommit, formatTime(a.CreatedAt)); err != nil {
				return fmt.Errorf("insert auto merge %s of %s: %w", a.MergeCommit, p.Prefix, err)
			}
		}
		for _, a := range p.OwnerMerges {
			if _, err := tx.Exec(`INSERT INTO owner_merges (project_id, merge_commit, created_at) VALUES (?, ?, ?)`,
				p.ID, a.MergeCommit, formatTime(a.CreatedAt)); err != nil {
				return fmt.Errorf("insert owner merge %s of %s: %w", a.MergeCommit, p.Prefix, err)
			}
		}
	}
	// After every task, since a run may point at a task of another project.
	for _, p := range snap.Projects {
		for _, x := range p.Schedules {
			if _, err := tx.Exec(`INSERT INTO schedules (`+scheduleCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				x.ID, x.ProjectID, x.TemplateTaskID, x.Cron, x.StatusID, x.Enabled, x.SkipIfOpen,
				formatTime(x.HandledUntil), formatTime(x.CreatedAt), formatTime(x.UpdatedAt)); err != nil {
				return fmt.Errorf("insert schedule %s: %w", x.ID, err)
			}
		}
	}
	for _, p := range snap.Projects {
		for _, x := range p.ScheduleRuns {
			if _, err := tx.Exec(`INSERT INTO schedule_runs (task_id, schedule_id, slot_at, created_at) VALUES (?, ?, ?, ?)`,
				x.TaskID, x.ScheduleID, formatTime(x.SlotAt), formatTime(x.CreatedAt)); err != nil {
				return fmt.Errorf("insert schedule run of %s: %w", x.TaskID, err)
			}
		}
	}
	for _, r := range snap.Relations {
		if _, err := tx.Exec(`INSERT INTO relations (task_a_id, task_b_id, kind, created_at) VALUES (?, ?, ?, ?)`,
			r.TaskAID, r.TaskBID, r.Kind, formatTime(r.CreatedAt)); err != nil {
			return fmt.Errorf("insert relation: %w", err)
		}
	}
	return nil
}

func insertTask(tx *sql.Tx, t *model.TaskSnapshot) error {
	var priority string
	if t.Priority != nil {
		priority = string(*t.Priority)
	}
	if _, err := tx.Exec(
		`INSERT INTO tasks (id, project_id, number, title, summary, body, type_id, status_id, priority, rank,
		                    parent_id, milestone_id, completed_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.ProjectID, t.Number, t.Title, t.Summary, derefStr(t.Body), t.TypeID, t.StatusID, priority, t.Rank,
		t.ParentID, t.MilestoneID, optTime(t.CompletedAt), formatTime(t.CreatedAt), formatTime(t.UpdatedAt)); err != nil {
		return fmt.Errorf("insert task %s: %w", t.DisplayID, err)
	}
	for _, l := range t.Labels {
		if _, err := tx.Exec(`INSERT INTO task_labels (task_id, label_id) VALUES (?, ?)`, t.ID, l.ID); err != nil {
			return fmt.Errorf("insert task label %s: %w", l.ID, err)
		}
	}
	for _, c := range t.Comments {
		if _, err := tx.Exec(`INSERT INTO comments (id, task_id, body, actor, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			c.ID, c.TaskID, c.Body, c.Actor, formatTime(c.CreatedAt), formatTime(c.UpdatedAt)); err != nil {
			return fmt.Errorf("insert comment %s: %w", c.ID, err)
		}
	}
	if _, err := setImages(tx, t.ID, "", imageIDs(t.Images)); err != nil {
		return fmt.Errorf("insert images of %s: %w", t.DisplayID, err)
	}
	for _, c := range t.Comments {
		if _, err := setImages(tx, t.ID, c.ID, imageIDs(c.Images)); err != nil {
			return fmt.Errorf("insert images of comment %s: %w", c.ID, err)
		}
	}
	for _, a := range t.Activity {
		at := formatTime(a.At)
		if _, err := tx.Exec(
			`INSERT INTO activity (id, task_id, actor, at, field, old_value, new_value, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			a.ID, a.TaskID, a.Actor, at, a.Field, a.OldValue, a.NewValue, at, at); err != nil {
			return fmt.Errorf("insert activity %s: %w", a.ID, err)
		}
	}
	for _, pr := range t.PullRequests {
		if _, err := tx.Exec(`INSERT INTO pull_requests (`+prCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			pr.ID, pr.TaskID, pr.URL, pr.Number, pr.Branch, pr.AgentID, pr.Actor,
			formatTime(pr.CreatedAt), formatTime(pr.UpdatedAt)); err != nil {
			return fmt.Errorf("insert pull request %s: %w", pr.ID, err)
		}
	}
	for _, b := range t.Branches {
		if _, err := tx.Exec(`INSERT INTO task_branches (`+branchCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			b.ID, b.TaskID, b.Branch, b.HeadSHA, b.AgentID, b.Actor, b.MergeCommit,
			formatTime(b.CreatedAt), formatTime(b.UpdatedAt)); err != nil {
			return fmt.Errorf("insert branch %s: %w", b.ID, err)
		}
	}
	return nil
}

// optTime returns the stored form of an optional time, or nil for NULL.
func optTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return formatTime(*t)
}

// Backup writes a consistent copy of the database to
// <dir>/milepost-<YYYYMMDD-HHMMSS>.db (UTC) using VACUUM INTO and returns its
// path. VACUUM INTO only reads the source, but it cannot run inside a
// transaction, so it goes through the pool directly instead of withTx.
func (s *Store) Backup(ctx context.Context, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create backup directory: %w", err)
	}
	path := filepath.Join(dir, "milepost-"+time.Now().UTC().Format("20060102-150405")+".db")
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	return path, nil
}

func imageIDs(imgs []model.Image) []string {
	ids := make([]string, len(imgs))
	for i, im := range imgs {
		ids[i] = im.ID
	}
	return ids
}
