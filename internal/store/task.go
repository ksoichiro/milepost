package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/rank"
)

// taskCols and taskFrom are shared by every task query so that scanTask sees
// one column layout. Later list and search queries append WHERE/ORDER BY.
// The last column is refine_pending: the newest succeeded refinement is
// waiting for Apply (neither applied nor dismissed) or was auto-applied and
// not yet reviewed, the rule the detail's proposal card and Open questions
// review box use. Then comes refine_failed: the newest refinement of any
// state failed, unless the owner stopped it.
// After it comes agent_state: the badge of the newest session that is not
// finished (design 4.6), or NULL. The last column is resume_at of that same
// session ("" when none is pending).
const (
	// agentBadge maps the state of session a to its list badge (design 4.6).
	// A failed session stays failed. Otherwise an attention mark (milepost gave up
	// on a pull request) needs the owner whatever the session is doing.
	agentBadge = `CASE WHEN a.state = 'failed' THEN 'failed' WHEN a.attention <> '' THEN 'needs_you'
			ELSE CASE a.state
				WHEN 'starting' THEN 'working' WHEN 'running' THEN 'working'
				WHEN 'requires_action' THEN 'needs_you'
				WHEN 'idle' THEN 'your_turn' WHEN 'stopped' THEN 'your_turn'
				WHEN 'failed' THEN 'failed' END END`
	taskCols = `t.id, t.project_id, p.prefix, t.number, t.title, t.summary, t.body,
		t.type_id, ty.name, t.status_id, st.name, st.category, t.priority, t.rank,
		t.parent_id, pp.prefix, pt.number, t.milestone_id, m.name,
		t.completed_at, t.created_at, t.updated_at,
		COALESCE((SELECT r.dismissed_at IS NULL AND (r.applied_at IS NULL OR r.reviewed_at IS NULL) FROM refinements r
			WHERE r.task_id = t.id AND r.state = 'succeeded'
			ORDER BY r.started_at DESC, r.id DESC LIMIT 1), 0),
		COALESCE((SELECT r.state = 'failed' AND COALESCE(r.error_kind, '') <> 'cancelled' FROM refinements r
			WHERE r.task_id = t.id
			ORDER BY r.started_at DESC, r.id DESC LIMIT 1), 0),
		(SELECT ` + agentBadge + `
			FROM agent_sessions a WHERE a.task_id = t.id AND a.state <> 'finished'
			ORDER BY a.created_at DESC, a.id DESC LIMIT 1),
		(SELECT CASE WHEN ` + autoResumeOnSQL + ` THEN a.resume_at ELSE '' END
			FROM agent_sessions a WHERE a.task_id = t.id AND a.state <> 'finished'
			ORDER BY a.created_at DESC, a.id DESC LIMIT 1)`
	taskFrom = ` FROM tasks t
		JOIN projects p ON p.id = t.project_id
		JOIN task_types ty ON ty.id = t.type_id
		JOIN statuses st ON st.id = t.status_id
		LEFT JOIN milestones m ON m.id = t.milestone_id
		LEFT JOIN tasks pt ON pt.id = t.parent_id
		LEFT JOIN projects pp ON pp.id = pt.project_id`
	taskSelect = `SELECT ` + taskCols + taskFrom
)

// scanTask scans one row produced by taskSelect.
func scanTask(r rowScanner) (*model.Task, error) {
	var t model.Task
	var body, cat, prio string
	var parentID, parentPrefix, milestoneID, milestoneName, completed sql.NullString
	var parentNumber sql.NullInt64
	var agentState, agentResume sql.NullString
	var created, updated string
	if err := r.Scan(&t.ID, &t.ProjectID, &t.Prefix, &t.Number, &t.Title, &t.Summary, &body,
		&t.TypeID, &t.TypeName, &t.StatusID, &t.StatusName, &cat, &prio, &t.Rank,
		&parentID, &parentPrefix, &parentNumber, &milestoneID, &milestoneName,
		&completed, &created, &updated, &t.RefinePending, &t.RefineFailed, &agentState, &agentResume); err != nil {
		return nil, err
	}
	if agentState.Valid {
		t.AgentState = &agentState.String
	}
	if agentResume.Valid && agentResume.String != "" {
		r, err := parseTime(agentResume.String)
		if err != nil {
			return nil, err
		}
		t.AgentResumeAt = &r
	}
	t.DisplayID = model.DisplayID{Prefix: t.Prefix, Number: t.Number}.String()
	if body != "" {
		t.Body = &body
	}
	t.StatusCategory = model.Category(cat)
	if prio != "" {
		p := model.Priority(prio)
		t.Priority = &p
	}
	if parentID.Valid {
		t.ParentID = &parentID.String
		d := model.DisplayID{Prefix: parentPrefix.String, Number: parentNumber.Int64}.String()
		t.ParentDisplayID = &d
	}
	if milestoneID.Valid {
		t.MilestoneID = &milestoneID.String
		t.MilestoneName = &milestoneName.String
	}
	if completed.Valid {
		c, err := parseTime(completed.String)
		if err != nil {
			return nil, err
		}
		t.CompletedAt = &c
	}
	var err error
	if t.CreatedAt, t.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &t, nil
}

// taskByDisplayID is the one resolver from a display ID to a task: a live
// task with that number in the project, else a task that moved out of the
// project and kept the number as an alias. The task comes back under its
// current display ID, which differs from id in the second case.
func taskByDisplayID(tx *sql.Tx, id model.DisplayID) (*model.Task, error) {
	t, err := scanTask(tx.QueryRow(taskSelect+` WHERE p.prefix = ? AND t.number = ?`, id.Prefix, id.Number))
	if errors.Is(err, sql.ErrNoRows) {
		t, err = scanTask(tx.QueryRow(taskSelect+` WHERE t.id = (SELECT a.task_id FROM task_aliases a
			JOIN projects ap ON ap.id = a.project_id WHERE ap.prefix = ? AND a.number = ?)`, id.Prefix, id.Number))
	}
	if err != nil {
		return nil, notFoundIfNoRows(err, "task "+id.String())
	}
	return t, nil
}

func taskByID(tx *sql.Tx, id string) (*model.Task, error) {
	t, err := scanTask(tx.QueryRow(taskSelect+` WHERE t.id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "task "+id)
	}
	return t, nil
}

// appendActivity records one field change on a task. Nil values mean unset.
func appendActivity(tx *sql.Tx, taskID, actor, field string, oldValue, newValue *string) error {
	now := nowString()
	_, err := tx.Exec(
		`INSERT INTO activity (id, task_id, actor, at, field, old_value, new_value, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ulid.Make().String(), taskID, actor, now, field, oldValue, newValue, now, now)
	if err != nil {
		return fmt.Errorf("insert activity: %w", err)
	}
	return nil
}

// activityMergeWindow bounds how long a title or body edit keeps folding into
// the previous activity row. The web UI autosaves while typing, so without it
// a single edit session leaves dozens of rows. A variable so tests can shrink it.
var activityMergeWindow = 10 * time.Minute

// recordChange logs a field change, folding title and body edits into the
// task's latest activity row when it is the same actor editing the same field
// within activityMergeWindow. Only the newest row qualifies, so a status change
// in between keeps the history in order.
func recordChange(tx *sql.Tx, taskID, actor string, c fieldChange) error {
	if c.field != "title" && c.field != "summary" && c.field != "body" {
		return appendActivity(tx, taskID, actor, c.field, c.old, c.new)
	}
	var id, lastActor, field, at string
	var oldValue, newValue *string
	err := tx.QueryRow(
		`SELECT id, actor, field, at, old_value, new_value FROM activity WHERE task_id = ? ORDER BY at DESC, id DESC LIMIT 1`,
		taskID).Scan(&id, &lastActor, &field, &at, &oldValue, &newValue)
	if errors.Is(err, sql.ErrNoRows) {
		return appendActivity(tx, taskID, actor, c.field, c.old, c.new)
	}
	if err != nil {
		return fmt.Errorf("load last activity: %w", err)
	}
	last, err := parseTime(at)
	if err != nil {
		return err
	}
	// A body row without a new value predates value tracking, so its old side
	// is unknown and must not be folded into.
	legacyBody := c.field == "body" && newValue == nil
	if lastActor != actor || field != c.field || legacyBody || time.Since(last) > activityMergeWindow {
		return appendActivity(tx, taskID, actor, c.field, c.old, c.new)
	}
	// Editing back to where the folded run started leaves no change. A body
	// has no value when empty, so nil and "" count as equal there.
	reverted := oldValue != nil && c.new != nil && *oldValue == *c.new
	if c.field == "body" {
		reverted = derefStr(oldValue) == derefStr(c.new)
	}
	if reverted {
		if _, err := tx.Exec(`DELETE FROM activity WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete activity: %w", err)
		}
		return nil
	}
	now := nowString()
	if _, err := tx.Exec(`UPDATE activity SET at = ?, new_value = ?, updated_at = ? WHERE id = ?`,
		now, c.new, now, id); err != nil {
		return fmt.Errorf("merge activity: %w", err)
	}
	return nil
}

// appendEvent writes an event row with a JSON-encoded payload. The actor goes
// in its own column, so payloads never repeat it. Payloads stay minimal:
//
//   - task.*: display_id, plus fields (changed field names) on task.updated
//   - comment.added: display_id and comment_id
//   - relation.added and relation.removed: display_id, other_display_id and
//     kind. A relation is undirected, so the event is oriented by ULID: task_id
//     and display_id are the task with the smaller ULID, other_display_id is
//     the other one.
//   - milestone.*, task_type.*, status.*: id and name
//   - schedule.*: id and template_display_id; task_id is the template
//   - project.*: prefix, plus old_prefix on project.updated when it changed
func appendEvent(tx *sql.Tx, actor, eventType, projectID string, taskID *string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal event payload: %w", err)
	}
	now := nowString()
	_, err = tx.Exec(
		`INSERT INTO events (id, at, type, project_id, task_id, actor, payload, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ulid.Make().String(), now, eventType, projectID, taskID, actor, string(b), now, now)
	if err != nil {
		return fmt.Errorf("insert event: %w", err)
	}
	return nil
}

// strOrNil returns a pointer to s, or nil when s is empty.
func strOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// parseOptionalPriority validates a priority name; nil stays nil.
func parseOptionalPriority(p *string) (string, error) {
	if p == nil {
		return "", nil
	}
	v, err := model.ParsePriority(*p)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return string(v), nil
}

// resolveParent resolves a parent display ID. The parent may be in any
// project (an undertaking groups tasks of several repositories). selfID is the
// task being updated ("" on create); the walk up from the proposed parent
// rejects the task itself and any descendant of it.
func resolveParent(tx *sql.Tx, selfID, parent string) (*model.Task, error) {
	did, err := model.ParseDisplayID(parent)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	p, err := taskByDisplayID(tx, did)
	if err != nil {
		return nil, invalidIfNotFound(err)
	}
	for cur := p; cur != nil; {
		if selfID != "" && cur.ID == selfID {
			return nil, fmt.Errorf("%w: parent %s would create a cycle", ErrInvalid, did)
		}
		if cur.ParentID == nil {
			break
		}
		if cur, err = taskByID(tx, *cur.ParentID); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// invalidIfNotFound turns ErrNotFound from a lookup of a referenced row into ErrInvalid.
func invalidIfNotFound(err error) error {
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return err
}

// CreateTask creates a task in the project with the given prefix.
func (s *Store) CreateTask(ctx context.Context, actor, prefix string, in model.CreateTaskInput) (*model.Task, error) {
	var out *model.Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = createTaskTx(tx, actor, prefix, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// createTaskTx is CreateTask inside a transaction, so a schedule can create
// its template and its generated tasks together with its own rows. Input is
// validated before the first write, so a refusal leaves tx usable.
func createTaskTx(tx *sql.Tx, actor, prefix string, in model.CreateTaskInput) (*model.Task, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	summary, err := normalizeSummary(in.Summary)
	if err != nil {
		return nil, err
	}
	prio, err := parseOptionalPriority(in.Priority)
	if err != nil {
		return nil, err
	}
	if in.Position != "" && in.Position != "top" && in.Position != "bottom" {
		return nil, fmt.Errorf("%w: position must be top or bottom", ErrInvalid)
	}
	p, err := projectByPrefix(tx, prefix)
	if err != nil {
		return nil, err
	}
	var typ *model.TaskType
	if in.Type != nil {
		typ, err = resolveType(tx, p.ID, *in.Type)
	} else {
		typ, err = defaultType(tx, p.ID)
	}
	if err != nil {
		return nil, err
	}
	var st *model.Status
	if in.Status != nil {
		st, err = resolveStatus(tx, p.ID, *in.Status)
	} else {
		st, err = defaultStatus(tx, p.ID)
	}
	if err != nil {
		return nil, err
	}
	labels, err := resolveLabels(tx, p.ID, in.Labels)
	if err != nil {
		return nil, err
	}
	var milestoneID, parentID any
	if in.Milestone != nil {
		m, err := resolveMilestone(tx, p.ID, *in.Milestone)
		if err != nil {
			return nil, err
		}
		milestoneID = m.ID
	}
	if in.Parent != nil {
		parent, err := resolveParent(tx, "", *in.Parent)
		if err != nil {
			return nil, err
		}
		parentID = parent.ID
	}
	rnk, err := newTaskRank(tx, p.ID, in.Position == "top")
	if err != nil {
		return nil, err
	}
	now := nowString()
	var completed any
	if st.Category.IsFinished() {
		completed = now
	}
	id := ulid.Make().String()
	if _, err := tx.Exec(
		`INSERT INTO tasks (id, project_id, number, title, summary, body, type_id, status_id, priority, rank,
		                    parent_id, milestone_id, completed_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, p.ID, p.NextTaskNumber, title, summary, derefStr(in.Body), typ.ID, st.ID, prio, rnk,
		parentID, milestoneID, completed, now, now); err != nil {
		return nil, fmt.Errorf("insert task: %w", err)
	}
	if _, err := tx.Exec(`UPDATE projects SET next_task_number = next_task_number + 1 WHERE id = ?`, p.ID); err != nil {
		return nil, fmt.Errorf("advance task number: %w", err)
	}
	for _, l := range labels {
		if _, err := tx.Exec(`INSERT INTO task_labels (task_id, label_id) VALUES (?, ?)`, id, l.ID); err != nil {
			return nil, fmt.Errorf("insert task label: %w", err)
		}
	}
	if err := appendActivity(tx, id, actor, "created", nil, nil); err != nil {
		return nil, err
	}
	did := model.DisplayID{Prefix: p.Prefix, Number: p.NextTaskNumber}.String()
	if err := appendEvent(tx, actor, "task.created", p.ID, &id, map[string]any{"display_id": did}); err != nil {
		return nil, err
	}
	if err := upsertFTS(tx, id); err != nil {
		return nil, err
	}
	if err := linkNewTask(tx, actor, p, id, in); err != nil {
		return nil, err
	}
	return taskWithLabels(tx, id)
}

// newTaskRank returns a rank above the first or below the last task of the project.
func newTaskRank(tx *sql.Tx, projectID string, top bool) (string, error) {
	if !top {
		return nextRank(tx, "tasks", projectID)
	}
	var first sql.NullString
	if err := tx.QueryRow(`SELECT MIN(rank) FROM tasks WHERE project_id = ?`, projectID).Scan(&first); err != nil {
		return "", err
	}
	if !first.Valid {
		return rank.Initial(), nil
	}
	return rank.Between("", first.String)
}

// GetTask returns a task with its parent, children, relations, comments and activity.
func (s *Store) GetTask(ctx context.Context, id model.DisplayID) (*model.TaskDetail, error) {
	var out *model.TaskDetail
	var repoPath string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		if err := fillLabels(tx, t); err != nil {
			return err
		}
		d := &model.TaskDetail{Task: *t, Children: []model.Task{}, Related: []model.RelatedTask{},
			Images: []model.Image{}, Comments: []model.Comment{}, Activity: []model.Activity{}, Refinements: []model.Refinement{},
			PullRequests: []model.PullRequest{}, Branches: []model.TaskBranch{}, AgentSessions: []model.AgentSession{}}
		if t.ParentID != nil {
			if d.Parent, err = taskByID(tx, *t.ParentID); err != nil {
				return err
			}
		}
		if err := loadChildren(tx, d); err != nil {
			return err
		}
		if d.Related, err = loadRelated(tx, t.ID); err != nil {
			return err
		}
		if d.Comments, err = loadComments(tx, t.ID); err != nil {
			return err
		}
		if d.Images, _, err = loadTaskImages(tx, t.ID); err != nil {
			return err
		}
		if err := loadActivity(tx, d); err != nil {
			return err
		}
		if d.Refinements, err = loadRefinements(tx, t.ID); err != nil {
			return err
		}
		if d.PullRequests, err = loadPullRequests(tx, t.ID); err != nil {
			return err
		}
		if d.Branches, err = loadBranches(tx, t.ID); err != nil {
			return err
		}
		if len(d.Branches) > 0 {
			if repoPath, err = projectRepoPath(tx, t.ProjectID); err != nil {
				return err
			}
		}
		if d.AgentSessions, err = s.loadAgentSessions(tx, t.ID); err != nil {
			return err
		}
		if err := loadScheduleLinks(tx, d); err != nil {
			return err
		}
		out = d
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out.Branches) > 0 {
		repo, err := s.repositoryOf(ctx, out.ProjectID, &repoPath)
		if err != nil {
			return nil, err
		}
		gctx, cancel := repo.incidental(ctx)
		defer cancel()
		s.fillBranchMerge(gctx, repo, out.Branches)
		s.fillBranchBases(gctx, out.ProjectID, repo, out.Branches)
	}
	merges := make([]*model.BranchMerge, len(out.Branches))
	for i := range out.Branches {
		merges[i] = &out.Branches[i].Merge
	}
	s.fillMergeReviews(ctx, out.ProjectID, merges)
	return out, nil
}

// Descendants returns every task below the given one, in any project, depth
// first with siblings in rank order: the map of an undertaking (cross-project
// tree design 2.5). The callers build the tree from parent_id.
func (s *Store) Descendants(ctx context.Context, id model.DisplayID) ([]model.Task, error) {
	out := []model.Task{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		root, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		// The path joins rank and ID per level with a space, which sorts below
		// every base62 rank digit, so a parent comes before its children and
		// a shorter rank before a longer one it prefixes. The ID breaks ties
		// between projects, whose ranks are independent.
		rows, err := tx.Query(`WITH RECURSIVE tree(id, path) AS (
				SELECT id, rank || ' ' || id FROM tasks WHERE parent_id = ?
				UNION ALL
				SELECT c.id, tree.path || ' ' || c.rank || ' ' || c.id FROM tasks c JOIN tree ON c.parent_id = tree.id
				-- Writes refuse cycles, but a restored snapshot is not checked for
				-- them, and an unbounded walk would never end.
				WHERE instr(tree.path, c.id) = 0)
			`+taskSelect+` JOIN tree ON tree.id = t.id ORDER BY tree.path`, root.ID)
		if err != nil {
			return fmt.Errorf("descendants: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			t, err := scanTask(rows)
			if err != nil {
				return err
			}
			out = append(out, *t)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func loadChildren(tx *sql.Tx, d *model.TaskDetail) error {
	rows, err := tx.Query(taskSelect+` WHERE t.parent_id = ? ORDER BY t.rank`, d.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		c, err := scanTask(rows)
		if err != nil {
			return err
		}
		d.Children = append(d.Children, *c)
	}
	return rows.Err()
}

func loadActivity(tx *sql.Tx, d *model.TaskDetail) error {
	rows, err := tx.Query(
		`SELECT id, task_id, actor, at, field, old_value, new_value FROM activity WHERE task_id = ? ORDER BY at, id`, d.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var a model.Activity
		var at string
		var oldV, newV sql.NullString
		if err := rows.Scan(&a.ID, &a.TaskID, &a.Actor, &at, &a.Field, &oldV, &newV); err != nil {
			return err
		}
		if a.At, err = parseTime(at); err != nil {
			return err
		}
		a.OldValue, a.NewValue = nullStr(oldV), nullStr(newV)
		d.Activity = append(d.Activity, a)
	}
	return rows.Err()
}

func nullStr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	return &n.String
}

// fieldChange is one changed field destined for the activity log.
type fieldChange struct {
	field    string
	old, new *string
}

// UpdateTask applies the non-nil fields of in to a task.
func (s *Store) UpdateTask(ctx context.Context, actor string, id model.DisplayID, in model.UpdateTaskInput) (*model.Task, error) {
	if (in.Body != nil && in.ClearBody) || (in.Priority != nil && in.ClearPriority) ||
		(in.Parent != nil && in.ClearParent) || (in.Milestone != nil && in.ClearMilestone) {
		return nil, fmt.Errorf("%w: a clear flag cannot be combined with a value for the same field", ErrInvalid)
	}
	if in.Title != nil && strings.TrimSpace(*in.Title) == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	if err := checkLabelEdit(in); err != nil {
		return nil, err
	}
	prio, err := parseOptionalPriority(in.Priority)
	if err != nil {
		return nil, err
	}
	// A move is validated up front like MoveTask does. It runs after the field
	// changes inside the same transaction, so a drop across groups is atomic.
	hasMove := in.After != nil || in.Before != nil || in.Position != nil
	var target moveTarget
	if hasMove {
		if target, err = parseMove(model.MoveInput{After: in.After, Before: in.Before, Position: in.Position}); err != nil {
			return nil, err
		}
	}
	var out *model.Task
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if err := guardChatEdit(ctx, tx, id, in); err != nil {
			return err
		}
		out, err = updateTaskTx(tx, actor, id, in, prio, hasMove, target)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// updateTaskTx applies in to the task inside an open transaction. prio is the
// already-parsed priority and target the already-parsed move.
func updateTaskTx(tx *sql.Tx, actor string, id model.DisplayID, in model.UpdateTaskInput, prio string, hasMove bool, target moveTarget) (*model.Task, error) {
	cur, err := taskByDisplayID(tx, id)
	if err != nil {
		return nil, err
	}
	if in.ExpectedUpdatedAt != nil && !in.ExpectedUpdatedAt.Equal(cur.UpdatedAt) {
		return nil, fmt.Errorf("%w: task %s was modified at %s", ErrConflict, id, cur.UpdatedAt.Format(time.RFC3339Nano))
	}
	var changes []fieldChange
	title, body := cur.Title, derefStr(cur.Body)
	typeID, statusID := cur.TypeID, cur.StatusID
	priority := string(derefPriority(cur.Priority))
	parentID, milestoneID := cur.ParentID, cur.MilestoneID
	completed := cur.CompletedAt != nil
	category := cur.StatusCategory
	priorityChanged := false

	if in.Title != nil && strings.TrimSpace(*in.Title) != cur.Title {
		nt := strings.TrimSpace(*in.Title)
		changes = append(changes, fieldChange{"title", &cur.Title, &nt})
		title = nt
	}
	summary := cur.Summary
	if in.Summary != nil {
		ns, err := normalizeSummary(in.Summary)
		if err != nil {
			return nil, err
		}
		if ns != cur.Summary {
			old := cur.Summary
			changes = append(changes, fieldChange{"summary", &old, &ns})
			summary = ns
		}
	}
	bodyChanged := false
	if in.Body != nil && *in.Body != body {
		body, bodyChanged = *in.Body, true
	} else if in.ClearBody && body != "" {
		body, bodyChanged = "", true
	}
	if in.Type != nil {
		t, err := resolveType(tx, cur.ProjectID, *in.Type)
		if err != nil {
			return nil, err
		}
		if t.ID != cur.TypeID {
			changes = append(changes, fieldChange{"type", &cur.TypeName, &t.Name})
			typeID = t.ID
		}
	}
	if in.Status != nil {
		st, err := resolveStatus(tx, cur.ProjectID, *in.Status)
		if err != nil {
			return nil, err
		}
		if st.ID != cur.StatusID {
			changes = append(changes, fieldChange{"status", &cur.StatusName, &st.Name})
			statusID = st.ID
			completed = st.Category.IsFinished()
			category = st.Category
		}
	}
	if in.Priority != nil || in.ClearPriority {
		if prio != priority {
			changes = append(changes, fieldChange{"priority", strOrNil(priority), strOrNil(prio)})
			priority = prio
			priorityChanged = true
		}
	}
	if in.Milestone != nil {
		m, err := resolveMilestone(tx, cur.ProjectID, *in.Milestone)
		if err != nil {
			return nil, err
		}
		if cur.MilestoneID == nil || *cur.MilestoneID != m.ID {
			changes = append(changes, fieldChange{"milestone", cur.MilestoneName, &m.Name})
			milestoneID = &m.ID
		}
	} else if in.ClearMilestone && cur.MilestoneID != nil {
		changes = append(changes, fieldChange{"milestone", cur.MilestoneName, nil})
		milestoneID = nil
	}
	if in.Parent != nil {
		pt, err := resolveParent(tx, cur.ID, *in.Parent)
		if err != nil {
			return nil, err
		}
		if cur.ParentID == nil || *cur.ParentID != pt.ID {
			changes = append(changes, fieldChange{"parent", cur.ParentDisplayID, &pt.DisplayID})
			parentID = &pt.ID
		}
	} else if in.ClearParent && cur.ParentID != nil {
		changes = append(changes, fieldChange{"parent", cur.ParentDisplayID, nil})
		parentID = nil
	}
	if bodyChanged {
		// Full text on both sides: the web UI diffs them. Autosave folds rows
		// (see recordChange), so storage stays bounded.
		changes = append(changes, fieldChange{"body", cur.Body, strOrNil(body)})
	}
	if err := fillLabels(tx, cur); err != nil {
		return nil, err
	}
	labels := in.Labels
	if len(in.AddLabels) > 0 || len(in.RemoveLabels) > 0 {
		names, err := editedLabelNames(tx, cur, in.AddLabels, in.RemoveLabels)
		if err != nil {
			return nil, err
		}
		labels = &names
	}
	if labels != nil {
		c, err := setTaskLabels(tx, cur, *labels)
		if err != nil {
			return nil, err
		}
		if c != nil {
			changes = append(changes, *c)
		}
	}
	if in.ImageIDs != nil {
		changed, err := setImages(tx, cur.ID, "", *in.ImageIDs)
		if err != nil {
			return nil, err
		}
		if changed {
			changes = append(changes, fieldChange{"images", nil, nil})
		}
	}
	if len(changes) == 0 && !hasMove {
		return cur, nil
	}

	if len(changes) > 0 {
		now := nowString()
		var completedAt any
		switch {
		case completed && cur.CompletedAt != nil:
			completedAt = formatTime(*cur.CompletedAt)
		case completed:
			completedAt = now
		}
		if _, err := tx.Exec(
			`UPDATE tasks SET title = ?, summary = ?, body = ?, type_id = ?, status_id = ?, priority = ?, parent_id = ?,
			                  milestone_id = ?, completed_at = ?, updated_at = ? WHERE id = ?`,
			title, summary, body, typeID, statusID, priority, parentID, milestoneID, completedAt, now, cur.ID); err != nil {
			return nil, fmt.Errorf("update task: %w", err)
		}
		if err := updateReleasesTx(tx, cur.ID, cur.StatusCategory, category); err != nil {
			return nil, err
		}
		fields := make([]string, 0, len(changes))
		for _, c := range changes {
			if err := recordChange(tx, cur.ID, actor, c); err != nil {
				return nil, err
			}
			fields = append(fields, c.field)
		}
		if err := appendEvent(tx, actor, "task.updated", cur.ProjectID, &cur.ID,
			map[string]any{"display_id": cur.DisplayID, "fields": fields}); err != nil {
			return nil, err
		}
	}
	if hasMove {
		if err := applyTaskMove(tx, actor, cur, target); err != nil {
			return nil, err
		}
	} else if priorityChanged {
		if err := moveToPriorityGroupEnd(tx, actor, cur, priority); err != nil {
			return nil, err
		}
	}
	if err := upsertFTS(tx, cur.ID); err != nil {
		return nil, err
	}
	return taskWithLabels(tx, cur.ID)
}

// moveToPriorityGroupEnd places t after the last task that already has the
// priority, so a task that joins a group by a priority change lands below the
// entries the owner has already ranked there. An empty group has no neighbour
// to be placed against, so the rank stays. Callers that name a position skip
// this.
func moveToPriorityGroupEnd(tx *sql.Tx, actor string, t *model.Task, priority string) error {
	var lastID string
	err := tx.QueryRow(`SELECT id FROM tasks WHERE project_id = ? AND id <> ? AND priority = ?
		ORDER BY rank DESC, id DESC LIMIT 1`, t.ProjectID, t.ID, priority).Scan(&lastID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Placing after that task, not after the project end, keeps the new rank
	// below the next task of any other priority, like an explicit move does.
	r, err := rankBetweenNeighbours(tx, "tasks", t.ProjectID, t.ID, lastID, "after")
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tasks SET rank = ? WHERE id = ?`, r, t.ID); err != nil {
		return fmt.Errorf("move task: %w", err)
	}
	return appendEvent(tx, actor, "task.moved", t.ProjectID, &t.ID,
		map[string]any{"display_id": t.DisplayID})
}

// taskWithLabels is taskByID plus the task's labels.
func taskWithLabels(tx *sql.Tx, id string) (*model.Task, error) {
	t, err := taskByID(tx, id)
	if err != nil {
		return nil, err
	}
	if err := fillLabels(tx, t); err != nil {
		return nil, err
	}
	return t, nil
}

func derefPriority(p *model.Priority) model.Priority {
	if p == nil {
		return ""
	}
	return *p
}

// DeleteTask removes a task together with its comments, activity and relations.
// A task that still has children is ErrConflict.
func (s *Store) DeleteTask(ctx context.Context, actor string, id model.DisplayID) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		return deleteTaskTx(tx, actor, t)
	})
}

// deleteTaskTx is DeleteTask for a resolved task, shared with DeleteSchedule.
func deleteTaskTx(tx *sql.Tx, actor string, t *model.Task) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM tasks WHERE parent_id = ?`, t.ID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: task %s has %d child task(s)", ErrConflict, t.DisplayID, n)
	}
	// comments, activity, relations and pull requests go with the task through ON DELETE CASCADE.
	if _, err := tx.Exec(`DELETE FROM tasks WHERE id = ?`, t.ID); err != nil {
		return fmt.Errorf("delete task: %w", err)
	}
	if err := deleteFTS(tx, t.ID); err != nil {
		return err
	}
	return appendEvent(tx, actor, "task.deleted", t.ProjectID, &t.ID,
		map[string]any{"display_id": t.DisplayID})
}

// maxSummaryLen is the longest summary in characters (runes, not bytes).
const maxSummaryLen = 200

// normalizeSummary trims a summary and refuses what would not fit on one map
// row. A nil summary is the empty one.
func normalizeSummary(in *string) (string, error) {
	if in == nil {
		return "", nil
	}
	s := strings.TrimSpace(*in)
	if strings.ContainsAny(s, "\r\n") {
		return "", fmt.Errorf("%w: summary must be one line", ErrInvalid)
	}
	if utf8.RuneCountInString(s) > maxSummaryLen {
		return "", fmt.Errorf("%w: summary must be at most %d characters", ErrInvalid, maxSummaryLen)
	}
	return s, nil
}
