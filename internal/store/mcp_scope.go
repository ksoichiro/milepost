package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
)

// MCPTasks is the task surface available to a scoped remote MCP grant.
// It never returns task relations, agent sessions, or local repository paths.
// It does return the GitHub URL of a granted project's repository.
type MCPTasks struct {
	store    *Store
	projects map[string]struct{}
	write    bool
	actor    string
}

type MCPProject struct {
	Prefix string `json:"prefix"`
	Name   string `json:"name"`
	// RepoURL is the GitHub URL of the origin remote, or empty when it cannot
	// be determined. A remote client finds the repository with it.
	RepoURL string `json:"repo_url"`
}

type MCPTask struct {
	ID     string  `json:"id"`
	Title  string  `json:"title"`
	Body   *string `json:"body"`
	Status string  `json:"status"`
}

type MCPComment struct {
	ID    string `json:"id"`
	Actor string `json:"actor"`
	Body  string `json:"body"`
}

type MCPTaskDetail struct {
	Task     MCPTask      `json:"task"`
	Comments []MCPComment `json:"comments"`
}

// MCPTasks binds immutable project IDs, access mode and actor from a verified grant.
func (s *Store) MCPTasks(projectIDs []string, write bool, actor string) *MCPTasks {
	t := &MCPTasks{store: s, projects: make(map[string]struct{}, len(projectIDs)), write: write, actor: actor}
	for _, id := range projectIDs {
		t.projects[id] = struct{}{}
	}
	return t
}

func (m *MCPTasks) allows(id string) bool {
	_, ok := m.projects[id]
	return ok
}

func (m *MCPTasks) project(tx *sql.Tx, prefix string) (*model.Project, error) {
	p, err := projectByPrefix(tx, prefix)
	if err != nil {
		return nil, err
	}
	if p.ArchivedAt != nil || !m.allows(p.ID) {
		return nil, ErrNotFound
	}
	return p, nil
}

func (m *MCPTasks) task(tx *sql.Tx, id model.DisplayID) (*model.Task, error) {
	t, err := taskByDisplayID(tx, id)
	if err != nil {
		return nil, err
	}
	if t.Prefix != id.Prefix || t.Number != id.Number || !m.allows(t.ProjectID) {
		return nil, ErrNotFound
	}
	p, err := m.project(tx, t.Prefix)
	if err != nil {
		return nil, err
	}
	if p.ID != t.ProjectID {
		return nil, ErrNotFound
	}
	return t, nil
}

func mcpTask(t *model.Task) MCPTask {
	return MCPTask{ID: t.DisplayID, Title: t.Title, Body: t.Body, Status: t.StatusName}
}

// Projects lists the granted projects. originURL returns the GitHub URL of the
// checkout at a path; the caller passes it because the checkout may be on
// another machine. It is called for granted projects only.
func (m *MCPTasks) Projects(ctx context.Context, originURL func(ctx context.Context, repo string) string) ([]MCPProject, error) {
	all, err := m.store.ListProjects(ctx, false)
	out := []MCPProject{}
	for _, p := range all {
		if m.allows(p.ID) {
			item := MCPProject{Prefix: p.Prefix, Name: p.Name}
			if p.RepoPath != nil {
				item.RepoURL = originURL(ctx, *p.RepoPath)
			}
			out = append(out, item)
		}
	}
	return out, err
}

// List applies the scope before pagination or literal text search.
func (m *MCPTasks) List(ctx context.Context, prefix, search string, limit, offset int) ([]MCPTask, error) {
	out := []MCPTask{}
	if limit < 0 || offset < 0 {
		return nil, ErrInvalid
	}
	if limit == 0 {
		limit = 50
	}
	limit = min(limit, 100)
	err := m.store.readTx(ctx, func(tx *sql.Tx) error {
		args := []any{}
		var ids []string
		if prefix != "" {
			p, err := m.project(tx, prefix)
			if err != nil {
				return err
			}
			ids = append(ids, p.ID)
		} else {
			for id := range m.projects {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return nil
		}
		var markers []string
		for _, id := range ids {
			markers = append(markers, "?")
			args = append(args, id)
		}
		args = append(args, search, search, search, limit, offset)
		rows, err := tx.QueryContext(ctx, taskSelect+` WHERE p.archived_at IS NULL AND t.project_id IN (`+strings.Join(markers, ",")+`)
			AND (instr(lower(t.title),lower(?))>0 OR instr(lower(coalesce(t.body,'')),lower(?))>0 OR EXISTS (SELECT 1 FROM comments WHERE task_id=t.id AND instr(lower(body),lower(?))>0))
			ORDER BY p.prefix,t.rank,t.number LIMIT ? OFFSET ?`, args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			t, err := scanTask(rows)
			if err != nil {
				return err
			}
			out = append(out, mcpTask(t))
		}
		return rows.Err()
	})
	return out, err
}

func (m *MCPTasks) Get(ctx context.Context, display string) (*MCPTaskDetail, error) {
	id, err := model.ParseDisplayID(display)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var out *MCPTaskDetail
	err = m.store.readTx(ctx, func(tx *sql.Tx) error {
		t, err := m.task(tx, id)
		if err != nil {
			return err
		}
		out = &MCPTaskDetail{Task: mcpTask(t), Comments: []MCPComment{}}
		rows, err := tx.QueryContext(ctx, `SELECT id,actor,body FROM comments WHERE task_id = ? ORDER BY created_at,id LIMIT 100`, t.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var c MCPComment
			if err := rows.Scan(&c.ID, &c.Actor, &c.Body); err != nil {
				return err
			}
			out.Comments = append(out.Comments, c)
		}
		return rows.Err()
	})
	return out, err
}

func (m *MCPTasks) Create(ctx context.Context, prefix, title, body string, status *string) (*MCPTask, error) {
	if !m.write {
		return nil, ErrForbidden
	}
	var out *model.Task
	err := m.store.withTx(ctx, func(tx *sql.Tx) error {
		p, err := m.project(tx, prefix)
		if err != nil {
			return err
		}
		if p.AgentAutoStart {
			var target *model.Status
			if status == nil {
				target, err = defaultStatus(tx, p.ID)
			} else {
				target, err = resolveStatus(tx, p.ID, *status)
			}
			if err != nil {
				return err
			}
			if target.Category == model.CategoryTodo {
				return fmt.Errorf("%w: choose a status that does not queue an agent", ErrConflict)
			}
		}
		out, err = createTaskTx(tx, m.actor, p.Prefix, model.CreateTaskInput{Title: title, Body: &body, Status: status})
		return err
	})
	if err != nil {
		return nil, err
	}
	result := mcpTask(out)
	return &result, nil
}

func (m *MCPTasks) Update(ctx context.Context, display string, title, body, status *string) (*MCPTask, error) {
	if !m.write {
		return nil, ErrForbidden
	}
	if title != nil && strings.TrimSpace(*title) == "" {
		return nil, ErrInvalid
	}
	id, err := model.ParseDisplayID(display)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	in := model.UpdateTaskInput{Title: title, Body: body, Status: status}
	if body != nil && *body == "" {
		in.Body = nil
		in.ClearBody = true
	}
	var out *model.Task
	err = m.store.withTx(ctx, func(tx *sql.Tx) error {
		task, err := m.task(tx, id)
		if err != nil {
			return err
		}
		// Scoped clients cannot close open agent sessions or delete their worktrees.
		if status != nil {
			target, err := resolveStatus(tx, task.ProjectID, *status)
			if err != nil {
				return err
			}
			if target.Category == model.CategoryTodo && task.StatusCategory != model.CategoryTodo {
				p, err := m.project(tx, task.Prefix)
				if err != nil {
					return err
				}
				if p.AgentAutoStart {
					return fmt.Errorf("%w: choose a status that does not queue an agent", ErrConflict)
				}
			}
			if target.Category.IsFinished() && !task.StatusCategory.IsFinished() {
				var active bool
				err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_sessions WHERE task_id = ? AND state != ?)`, task.ID, model.AgentFinished).Scan(&active)
				if err != nil {
					return err
				}
				if active {
					return fmt.Errorf("%w: finish agent sessions before closing the task", ErrConflict)
				}
			}
		}
		if err := guardChatEdit(ctx, tx, id, in); err != nil {
			return err
		}
		if out, err = updateTaskTx(tx, m.actor, id, in, "", false, moveTarget{}); err != nil {
			return err
		}
		if out.StatusCategory.IsFinished() && !task.StatusCategory.IsFinished() {
			// Scoped clients may not queue an agent, so the tasks this one blocked
			// wait for the auto start window.
			return dropReleasesByTx(tx, task.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := mcpTask(out)
	return &result, nil
}

func (m *MCPTasks) Comment(ctx context.Context, display, body string) (*MCPComment, error) {
	if !m.write {
		return nil, ErrForbidden
	}
	if err := requireCommentBody(body, 0); err != nil {
		return nil, err
	}
	id, err := model.ParseDisplayID(display)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var cid string
	err = m.store.withTx(ctx, func(tx *sql.Tx) error {
		t, err := m.task(tx, id)
		if err != nil {
			return err
		}
		cid, err = insertComment(tx, t, m.actor, body, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &MCPComment{ID: cid, Actor: m.actor, Body: body}, nil
}

// mcpScopeKey lets existing write operations reuse their validation and event
// handling while checking ownership in the same transaction as the write.
type mcpScopeKey struct{}

func (m *MCPTasks) writeContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, mcpScopeKey{}, m)
}

func mcpWriteTask(ctx context.Context, tx *sql.Tx, id model.DisplayID) (*model.Task, error) {
	if m, ok := ctx.Value(mcpScopeKey{}).(*MCPTasks); ok {
		if !m.write {
			return nil, ErrForbidden
		}
		return m.task(tx, id)
	}
	return taskByDisplayID(tx, id)
}

func mcpCheckEndpoints(ctx context.Context, tx *sql.Tx, a, b model.DisplayID) error {
	if _, ok := ctx.Value(mcpScopeKey{}).(*MCPTasks); !ok {
		return nil
	}
	if _, err := mcpWriteTask(ctx, tx, a); err != nil {
		return err
	}
	_, err := mcpWriteTask(ctx, tx, b)
	return err
}

func mcpCheckComment(ctx context.Context, tx *sql.Tx, id string) error {
	m, ok := ctx.Value(mcpScopeKey{}).(*MCPTasks)
	if !ok {
		return nil
	}
	if !m.write {
		return ErrForbidden
	}
	var taskID string
	if err := tx.QueryRowContext(ctx, `SELECT task_id FROM comments WHERE id = ?`, id).Scan(&taskID); err != nil {
		return notFoundIfNoRows(err, "comment")
	}
	t, err := taskByID(tx, taskID)
	if err != nil {
		return err
	}
	_, err = m.project(tx, t.Prefix)
	return err
}

func scopedDisplayID(value string) (model.DisplayID, error) {
	id, err := model.ParseDisplayID(value)
	if err != nil {
		return id, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return id, nil
}

func (m *MCPTasks) Move(ctx context.Context, display string, in model.MoveInput) (*MCPTask, error) {
	if !m.write {
		return nil, ErrForbidden
	}
	id, err := scopedDisplayID(display)
	if err != nil {
		return nil, err
	}
	t, err := m.store.MoveTask(m.writeContext(ctx), m.actor, id, in)
	if err != nil {
		return nil, err
	}
	out := mcpTask(t)
	return &out, nil
}

func (m *MCPTasks) Link(ctx context.Context, first, second, kind string, remove bool) error {
	if !m.write {
		return ErrForbidden
	}
	a, err := scopedDisplayID(first)
	if err != nil {
		return err
	}
	b, err := scopedDisplayID(second)
	if err != nil {
		return err
	}
	ctx = m.writeContext(ctx)
	if remove {
		return m.store.UnlinkTasks(ctx, m.actor, a, b, kind)
	}
	return m.store.LinkTasks(ctx, m.actor, a, b, kind)
}

func (m *MCPTasks) RecordPR(ctx context.Context, display, url, branch string) (bool, error) {
	if !m.write {
		return false, ErrForbidden
	}
	id, err := scopedDisplayID(display)
	if err != nil {
		return false, err
	}
	return m.store.LinkPullRequest(m.writeContext(ctx), m.actor, id, model.LinkPullRequestInput{URL: url, Branch: branch})
}

func (m *MCPTasks) RecordBranch(ctx context.Context, display, branch, head string) (bool, error) {
	if !m.write {
		return false, ErrForbidden
	}
	id, err := scopedDisplayID(display)
	if err != nil {
		return false, err
	}
	return m.store.RecordBranch(m.writeContext(ctx), m.actor, id, model.RecordBranchInput{Branch: branch, HeadSHA: head})
}

func (m *MCPTasks) Edit(ctx context.Context, commentID, body string) (*MCPComment, error) {
	if !m.write {
		return nil, ErrForbidden
	}
	c, err := m.store.UpdateComment(m.writeContext(ctx), m.actor, commentID, body)
	if err != nil {
		return nil, err
	}
	return &MCPComment{ID: c.ID, Actor: c.Actor, Body: c.Body}, nil
}

// Names returns project metadata without reading data from other projects.
func (m *MCPTasks) Names(ctx context.Context, prefix, kind string) ([]string, error) {
	var statement string
	switch kind {
	case "milestones":
		statement = `SELECT name FROM milestones WHERE project_id = ? ORDER BY rank`
	case "labels":
		statement = `SELECT name FROM labels WHERE project_id = ? ORDER BY name`
	case "statuses":
		statement = `SELECT name FROM statuses WHERE project_id = ? ORDER BY rank`
	case "task_types":
		statement = `SELECT name FROM task_types WHERE project_id = ? ORDER BY rank`
	default:
		return nil, ErrInvalid
	}
	out := []string{}
	err := m.store.readTx(ctx, func(tx *sql.Tx) error {
		p, err := m.project(tx, prefix)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, statement, p.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return err
			}
			out = append(out, name)
		}
		return rows.Err()
	})
	return out, err
}
