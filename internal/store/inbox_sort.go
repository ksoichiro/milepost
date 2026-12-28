package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const inboxSortCols = `id, task_id, state, actor, backend, base_title, base_body, read_state, decision, project, candidates, reason, proposed_title, proposed_body, outcome, moved_to, rewritten, comment_id, error_kind, error_detail, created_at, finished_at`

func scanInboxSort(r rowScanner) (*model.InboxSort, error) {
	var x model.InboxSort
	var baseBody, commentID, finished sql.NullString
	var candidates, created string
	var rewritten int
	if err := r.Scan(&x.ID, &x.TaskID, &x.State, &x.Actor, &x.Backend, &x.BaseTitle, &baseBody, &x.ReadState, &x.Decision,
		&x.Project, &candidates, &x.Reason, &x.ProposedTitle, &x.ProposedBody, &x.Outcome, &x.MovedTo, &rewritten,
		&commentID, &x.ErrorKind, &x.ErrorDetail, &created, &finished); err != nil {
		return nil, err
	}
	if baseBody.Valid {
		x.BaseBody = &baseBody.String
	}
	if commentID.Valid {
		x.CommentID = &commentID.String
	}
	x.Rewritten = rewritten != 0
	if err := json.Unmarshal([]byte(candidates), &x.Candidates); err != nil {
		return nil, fmt.Errorf("decode inbox sort candidates: %w", err)
	}
	if x.Candidates == nil {
		x.Candidates = []model.SortCandidate{}
	}
	var err error
	if x.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if finished.Valid {
		t, err := parseTime(finished.String)
		if err != nil {
			return nil, err
		}
		x.FinishedAt = &t
	}
	return &x, nil
}

func inboxSortByID(tx *sql.Tx, id string) (*model.InboxSort, error) {
	x, err := scanInboxSort(tx.QueryRow(`SELECT `+inboxSortCols+` FROM inbox_sorts WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "inbox sort "+id)
	}
	return x, nil
}

// taskInInbox reports whether the task's project is the inbox.
func taskInInbox(tx *sql.Tx, t *model.Task) (bool, error) {
	var inbox int
	if err := tx.QueryRow(`SELECT inbox FROM projects WHERE id = ?`, t.ProjectID).Scan(&inbox); err != nil {
		return false, err
	}
	return inbox != 0, nil
}

// CreateInboxSort records a running sort of an inbox task. A task outside the
// inbox is ErrInvalid, a second sort while one runs ErrConflict.
func (s *Store) CreateInboxSort(ctx context.Context, actor string, id model.DisplayID, backend string) (*model.InboxSort, error) {
	var out *model.InboxSort
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		in, err := taskInInbox(tx, t)
		if err != nil {
			return err
		}
		if !in {
			return fmt.Errorf("%w: %s is not in the inbox", ErrInvalid, t.DisplayID)
		}
		sid := ulid.Make().String()
		if _, err := tx.Exec(
			`INSERT INTO inbox_sorts (id, task_id, state, actor, backend, base_title, base_body, created_at) VALUES (?, ?, 'running', ?, ?, ?, ?, ?)`,
			sid, t.ID, actor, backend, t.Title, t.Body, nowString()); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: %s is already being sorted", ErrConflict, t.DisplayID)
			}
			return fmt.Errorf("insert inbox sort: %w", err)
		}
		if err := appendEvent(tx, actor, "inbox_sort.started", t.ProjectID, &t.ID, map[string]any{"display_id": t.DisplayID}); err != nil {
			return err
		}
		out, err = inboxSortByID(tx, sid)
		return err
	})
	return out, err
}

// InboxSortInput gathers what a running sort shows to the model: the task as
// it is now, with its comments (without those of earlier sorts and
// refinements) and images, and every unarchived project other than the
// inbox with the titles of its latest open tasks.
func (s *Store) InboxSortInput(ctx context.Context, sortID string) (*model.SortInput, error) {
	var out *model.SortInput
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		x, err := inboxSortByID(tx, sortID)
		if err != nil {
			return err
		}
		t, err := taskByID(tx, x.TaskID)
		if err != nil {
			return err
		}
		var name, desc string
		var lang sql.NullString
		if err := tx.QueryRow(`SELECT name, description, refine_language FROM projects WHERE id = ?`, t.ProjectID).Scan(&name, &desc, &lang); err != nil {
			return err
		}
		comments, err := refineComments(tx, t.ID)
		if err != nil {
			return err
		}
		ownIDs := map[string]bool{}
		rows, err := tx.Query(`SELECT comment_id FROM inbox_sorts WHERE task_id = ? AND comment_id IS NOT NULL`, t.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid string
			if err := rows.Scan(&cid); err != nil {
				_ = rows.Close()
				return err
			}
			ownIDs[cid] = true
		}
		if err := rows.Close(); err != nil {
			return err
		}
		descImages, byComment, err := loadTaskImages(tx, t.ID)
		if err != nil {
			return err
		}
		kept := comments[:0]
		for _, c := range comments {
			if ownIDs[c.ID] {
				continue
			}
			c.Images = len(byComment[c.ID])
			c.ImageIDs = imageIDs(byComment[c.ID])
			kept = append(kept, c)
		}
		projects, err := sortProjects(tx)
		if err != nil {
			return err
		}
		out = &model.SortInput{
			SortID: sortID, Language: lang.String, Projects: projects,
			Task: model.RefineContext{
				DisplayID: t.DisplayID, Title: t.Title, Body: derefStr(t.Body),
				ProjectName: name, ProjectDescription: desc,
				Images: len(descImages), TaskID: t.ID, ImageIDs: imageIDs(descImages), Comments: kept,
			},
		}
		return nil
	})
	return out, err
}

// sortProjects lists the projects a sort may choose: unarchived, not the
// inbox, by prefix.
func sortProjects(tx *sql.Tx) ([]model.SortProject, error) {
	rows, err := tx.Query(`SELECT id, prefix, name, description, refine_instructions FROM projects
		WHERE archived_at IS NULL AND inbox = 0 ORDER BY prefix`)
	if err != nil {
		return nil, err
	}
	type row struct {
		id string
		p  model.SortProject
	}
	var found []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.p.Prefix, &r.p.Name, &r.p.Description, &r.p.Instructions); err != nil {
			_ = rows.Close()
			return nil, err
		}
		found = append(found, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	out := []model.SortProject{}
	for _, r := range found {
		titles, err := tx.Query(`SELECT t.title FROM tasks t JOIN statuses st ON st.id = t.status_id
			WHERE t.project_id = ? AND st.category NOT IN ('done', 'canceled')
			ORDER BY t.updated_at DESC, t.id LIMIT ?`, r.id, model.SortProjectTaskTitles)
		if err != nil {
			return nil, err
		}
		for titles.Next() {
			var title string
			if err := titles.Scan(&title); err != nil {
				_ = titles.Close()
				return nil, err
			}
			r.p.Titles = append(r.p.Titles, title)
		}
		if err := titles.Close(); err != nil {
			return nil, err
		}
		out = append(out, r.p)
	}
	return out, nil
}

// cleanSortResult keeps the parts of a result that name a project the sort
// may choose. A move to anything else becomes a stay (inbox design 5.1).
func cleanSortResult(res model.SortResult, valid map[string]bool) model.SortResult {
	res.Project = strings.ToUpper(strings.TrimSpace(res.Project))
	if res.Decision != model.SortMove || !valid[res.Project] {
		res.Decision, res.Project = model.SortStay, ""
	}
	seen := map[string]bool{}
	var cands []model.SortCandidate
	for _, c := range res.Candidates {
		p := strings.ToUpper(strings.TrimSpace(c.Project))
		if !valid[p] || seen[p] || p == res.Project || len(cands) >= model.MaxSortCandidates {
			continue
		}
		seen[p] = true
		cands = append(cands, model.SortCandidate{Project: p, Reason: truncateBytes(strings.TrimSpace(c.Reason), model.MaxSortReason)})
	}
	res.Candidates = cands
	res.Reason = truncateBytes(strings.TrimSpace(res.Reason), model.MaxSortReason*2)
	res.ReadText = truncateBytes(res.ReadText, model.MaxSortReadText)
	res.Title, res.Body = strings.TrimSpace(res.Title), strings.TrimSpace(res.Body)
	return res
}

// FinishInboxSort applies a sort's result in one transaction (inbox design
// 5.3): it replaces the title and body when the owner did not edit them
// while the run went, comments the decision, and moves the task when the
// decision is a move and the inbox moves automatically. A task that left the
// inbox or closed meanwhile is left alone and the result only stored.
func (s *Store) FinishInboxSort(ctx context.Context, sortID string, res model.SortResult) (*model.InboxSort, error) {
	var out *model.InboxSort
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		x, err := inboxSortByID(tx, sortID)
		if err != nil {
			return err
		}
		if x.State != model.ScanRunning {
			return fmt.Errorf("%w: inbox sort %s is %s", ErrConflict, sortID, x.State)
		}
		projects, err := sortProjects(tx)
		if err != nil {
			return err
		}
		valid := map[string]bool{}
		for _, p := range projects {
			valid[p.Prefix] = true
		}
		res = cleanSortResult(res, valid)
		t, err := taskByID(tx, x.TaskID)
		if err != nil {
			return err
		}
		inInbox, err := taskInInbox(tx, t)
		if err != nil {
			return err
		}
		actor := model.RefineActorFor(x.Backend)
		cands := res.Candidates
		outcome, movedTo, rewritten := model.SortStayed, "", false
		var commentID any
		if !inInbox || t.StatusCategory.IsFinished() {
			outcome = model.SortDiscarded
		} else {
			id, err := model.ParseDisplayID(t.DisplayID)
			if err != nil {
				return err
			}
			unedited := t.Title == x.BaseTitle && derefStr(t.Body) == derefStr(x.BaseBody)
			if unedited && res.Title != "" && res.Body != "" {
				body := appliedBody(res.Body, t.Body)
				if _, err := updateTaskTx(tx, actor, id, model.UpdateTaskInput{Title: &res.Title, Body: &body}, "", false, moveTarget{}); err != nil {
					return err
				}
				rewritten = true
			}
			var autoMove int
			if err := tx.QueryRow(`SELECT inbox_auto_move FROM projects WHERE id = ?`, t.ProjectID).Scan(&autoMove); err != nil {
				return err
			}
			var refusal string
			if res.Decision == model.SortMove && autoMove != 0 {
				moved, err := moveTaskTx(tx, actor, id, res.Project)
				switch {
				case err == nil:
					outcome, movedTo = model.SortMoved, moved.Task.DisplayID
				case errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict):
					outcome, refusal = model.SortRefused, strings.TrimPrefix(strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": "), ErrConflict.Error()+": ")
				default:
					return err
				}
			}
			if outcome != model.SortMoved && res.Decision == model.SortMove {
				// The pick that was not carried out is the first choice offered.
				cands = append([]model.SortCandidate{{Project: res.Project, Reason: res.Reason}}, cands...)
			}
			// Re-read: a move changed the display ID the comment event names.
			if t, err = taskByID(tx, x.TaskID); err != nil {
				return err
			}
			body := sortComment(res, cands, outcome, movedTo, refusal, autoMove != 0, rewritten)
			cid, err := insertComment(tx, t, actor, body, nil)
			if err != nil {
				return err
			}
			commentID = cid
		}
		candJSON, err := json.Marshal(cands)
		if err != nil {
			return err
		}
		if cands == nil {
			candJSON = []byte("[]")
		}
		if _, err := tx.Exec(`UPDATE inbox_sorts SET state = 'succeeded', read_state = ?, read_text = ?, decision = ?, project = ?,
			candidates = ?, reason = ?, proposed_title = ?, proposed_body = ?, outcome = ?, moved_to = ?, rewritten = ?,
			comment_id = ?, finished_at = ? WHERE id = ?`,
			res.ReadState, res.ReadText, res.Decision, res.Project, string(candJSON), res.Reason, res.Title, res.Body,
			outcome, movedTo, rewritten, commentID, nowString(), sortID); err != nil {
			return fmt.Errorf("finish inbox sort: %w", err)
		}
		if err := appendEvent(tx, actor, "inbox_sort.finished", t.ProjectID, &t.ID, map[string]any{"display_id": t.DisplayID, "outcome": outcome}); err != nil {
			return err
		}
		out, err = inboxSortByID(tx, sortID)
		return err
	})
	return out, err
}

// sortComment is the comment that records a sort's decision. The run's
// reason is in the output language; the rest is milepost's own wording.
func sortComment(res model.SortResult, cands []model.SortCandidate, outcome, movedTo, refusal string, autoMove, rewritten bool) string {
	var b strings.Builder
	switch outcome {
	case model.SortMoved:
		fmt.Fprintf(&b, "%smoved to %s as %s.\n\n%s", model.SortCommentPrefix, res.Project, movedTo, res.Reason)
	case model.SortRefused:
		fmt.Fprintf(&b, "%schose %s, but the move was refused: %s. The task stays in the inbox.\n\n%s", model.SortCommentPrefix, res.Project, refusal, res.Reason)
	default:
		if res.Decision == model.SortMove && !autoMove {
			fmt.Fprintf(&b, "%schose %s. Move automatically is off, so the task stays in the inbox.\n\n%s", model.SortCommentPrefix, res.Project, res.Reason)
		} else {
			fmt.Fprintf(&b, "%sstays in the inbox.\n\n%s", model.SortCommentPrefix, res.Reason)
		}
	}
	if outcome != model.SortMoved {
		if len(cands) == 0 {
			b.WriteString("\n\nNo project fitted this task. Move it by hand or create a project for it.")
		} else {
			b.WriteString("\n\nCandidates:")
			for _, c := range cands {
				fmt.Fprintf(&b, "\n- %s: %s", c.Project, c.Reason)
			}
		}
	}
	switch res.ReadState {
	case model.SortReadUnavailable:
		b.WriteString("\n\nThe link was not opened because no read tools are set (`[sort] read_tools` in config.toml), so the task was sorted from its text alone.")
	case model.SortReadUnread, model.SortReadFailed:
		b.WriteString("\n\nThe link could not be opened, so the task was sorted from its text alone.")
	}
	if !rewritten && res.Title != "" {
		fmt.Fprintf(&b, "\n\nThe title or description changed while the sort ran, so the rewrite was not applied:\n\n**Title:** %s\n\n%s", res.Title, res.Body)
	}
	return b.String()
}

// FailInboxSort marks a running sort failed. A finished one is ErrConflict.
func (s *Store) FailInboxSort(ctx context.Context, sortID string, kind model.RefineErrorKind, detail string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE inbox_sorts SET state = 'failed', error_kind = ?, error_detail = ?, finished_at = ? WHERE id = ? AND state = 'running'`,
			string(kind), truncateBytes(detail, 2000), nowString(), sortID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if _, err := inboxSortByID(tx, sortID); err != nil {
				return err
			}
			return fmt.Errorf("%w: inbox sort %s is not running", ErrConflict, sortID)
		}
		var taskID, projectID string
		if err := tx.QueryRow(`SELECT t.id, t.project_id FROM inbox_sorts x JOIN tasks t ON t.id = x.task_id WHERE x.id = ?`, sortID).Scan(&taskID, &projectID); err != nil {
			return err
		}
		return appendEvent(tx, "milepost", "inbox_sort.finished", projectID, &taskID, map[string]any{"state": model.ScanFailed})
	})
}

// InterruptInboxSorts fails every sort still running, as at server start
// where the runs died with the previous server. It returns how many.
func (s *Store) InterruptInboxSorts(ctx context.Context) (int, error) {
	n := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE inbox_sorts SET state = 'failed', error_kind = ?, error_detail = 'The server restarted while sorting.', finished_at = ? WHERE state = 'running' AND `+noRunnerWork(model.RunnerWorkSort, "inbox_sorts.id"),
			string(model.RefineErrorInterrupted), nowString())
		if err != nil {
			return err
		}
		c, _ := res.RowsAffected()
		n = int(c)
		return nil
	})
	return n, err
}

// LatestInboxSort returns the newest sort of the task, or nil when it was
// never sorted.
func (s *Store) LatestInboxSort(ctx context.Context, id model.DisplayID) (*model.InboxSort, error) {
	var out *model.InboxSort
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		x, err := scanInboxSort(tx.QueryRow(`SELECT `+inboxSortCols+` FROM inbox_sorts WHERE task_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, t.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		out = x
		return err
	})
	return out, err
}

// ListInboxSorts returns the newest sort of every task now in the project
// that has one, for the inbox list.
func (s *Store) ListInboxSorts(ctx context.Context, prefix string) ([]model.InboxSort, error) {
	out := []model.InboxSort{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT `+aliasCols("x", inboxSortCols)+` FROM inbox_sorts x JOIN tasks t ON t.id = x.task_id
			WHERE t.project_id = ? AND x.id = (SELECT y.id FROM inbox_sorts y WHERE y.task_id = x.task_id ORDER BY y.created_at DESC, y.id DESC LIMIT 1)
			ORDER BY x.created_at, x.id`, p.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			x, err := scanInboxSort(rows)
			if err != nil {
				return err
			}
			out = append(out, *x)
		}
		return rows.Err()
	})
	return out, err
}
