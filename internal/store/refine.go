package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const refinementCols = `id, task_id, state, actor, backend, base_title, base_body, proposed_title, proposed_body,
	objection_kind, objection_reason, proposed_label, error_kind, error_detail, comment_id, started_at, process_started_at,
	finished_at, applied_at, dismissed_at, auto_applied, reviewed_at, sign_in_retry_at`

func scanRefinement(r rowScanner) (*model.Refinement, error) {
	var x model.Refinement
	var baseBody, propTitle, propBody, objKind, objReason, propLabel, kind, detail, commentID, processStarted, finished, applied,
		dismissed, reviewed, signInRetry sql.NullString
	var autoApplied int
	var started string
	if err := r.Scan(&x.ID, &x.TaskID, &x.State, &x.Actor, &x.Backend, &x.BaseTitle, &baseBody, &propTitle, &propBody,
		&objKind, &objReason, &propLabel, &kind, &detail, &commentID, &started, &processStarted, &finished, &applied, &dismissed, &autoApplied, &reviewed, &signInRetry); err != nil {
		return nil, err
	}
	x.AutoApplied = autoApplied != 0
	var err error
	if x.StartedAt, err = parseTime(started); err != nil {
		return nil, err
	}
	for _, f := range []struct {
		src sql.NullString
		dst **time.Time
	}{{processStarted, &x.ProcessStartedAt}, {finished, &x.FinishedAt}, {applied, &x.AppliedAt}, {dismissed, &x.DismissedAt}, {reviewed, &x.ReviewedAt}, {signInRetry, &x.SignInRetryAt}} {
		if !f.src.Valid {
			continue
		}
		t, err := parseTime(f.src.String)
		if err != nil {
			return nil, err
		}
		*f.dst = &t
	}
	for _, f := range []struct {
		src sql.NullString
		dst **string
	}{{baseBody, &x.BaseBody}, {propTitle, &x.ProposedTitle}, {propBody, &x.ProposedBody},
		{objReason, &x.ObjectionReason}, {propLabel, &x.ProposedLabel}, {detail, &x.ErrorDetail}, {commentID, &x.CommentID}} {
		if f.src.Valid {
			v := f.src.String
			*f.dst = &v
		}
	}
	if objKind.Valid {
		k := model.ObjectionKind(objKind.String)
		x.ObjectionKind = &k
		if l := k.Label(); l != "" {
			x.ObjectionLabel = &l
		}
	}
	if kind.Valid {
		k := model.RefineErrorKind(kind.String)
		x.ErrorKind = &k
	}
	return &x, nil
}

// loadRefinements returns the refinements of a task, newest first. Only the
// proposal still waiting for a decision keeps its base and proposed bodies:
// the rest of the history would grow every task response (and the MCP
// get_task result) with each run, and the UI folds those runs to a label.
func loadRefinements(tx *sql.Tx, taskID string) ([]model.Refinement, error) {
	rows, err := tx.Query(`SELECT `+refinementCols+` FROM refinements WHERE task_id = ? ORDER BY started_at DESC, id DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.Refinement{}
	for rows.Next() {
		x, err := scanRefinement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	omitDecidedBodies(out)
	return out, nil
}

// omitDecidedBodies clears the bodies of every refinement except the one
// refine_pending is about (see taskCols): the newest succeeded run, if it is
// neither dismissed nor applied, or applied and not yet reviewed. runs is
// newest first. The titles and the comment link stay, since the activity feed
// ties history to comments through them.
func omitDecidedBodies(runs []model.Refinement) {
	keep := -1
	for i := range runs {
		if runs[i].State == model.RefinementSucceeded {
			r := runs[i]
			if r.DismissedAt == nil && (r.AppliedAt == nil || r.ReviewedAt == nil) {
				keep = i
			}
			break
		}
	}
	for i := range runs {
		if i != keep {
			runs[i].BaseBody, runs[i].ProposedBody = nil, nil
		}
	}
}

func refinementEvent(tx *sql.Tx, actor, typ string, t *model.Task, rid string) error {
	return appendEvent(tx, actor, typ, t.ProjectID, &t.ID,
		map[string]any{"display_id": t.DisplayID, "refinement_id": rid})
}

// StartRefinement records a running refinement for a task and returns what the
// manager needs to build the prompt. A second start while one is running is
// ErrConflict.
func (s *Store) StartRefinement(ctx context.Context, actor string, id model.DisplayID) (*model.Refinement, *model.RefineContext, error) {
	return s.StartRefinementOn(ctx, actor, model.RefineBackendClaude, id)
}

// StartRefinementOn is StartRefinement for a run on the given backend, which the
// refinement keeps so its comments and history show which CLI ran it.
func (s *Store) StartRefinementOn(ctx context.Context, actor, backend string, id model.DisplayID) (*model.Refinement, *model.RefineContext, error) {
	return s.startRefinement(ctx, actor, backend, id, "")
}

// startRefinement is StartRefinementOn. origin is the failed refinement an
// automatic sign-in retry runs for (see StartSignInRetry), empty for any other
// start. Every other start cancels the pending sign-in retry of the task: the
// owner took over, or a newer run supersedes the failed one.
func (s *Store) startRefinement(ctx context.Context, actor, backend string, id model.DisplayID, origin string) (*model.Refinement, *model.RefineContext, error) {
	if !model.ValidRefineBackend(backend) {
		return nil, nil, fmt.Errorf("%w: refine backend %q must be %q or %q", ErrInvalid, backend, model.RefineBackendClaude, model.RefineBackendCodex)
	}
	var r *model.Refinement
	var rc *model.RefineContext
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		var desc, instructions string
		var repoPath, lang sql.NullString
		if err := tx.QueryRow(`SELECT description, repo_path, refine_language, refine_instructions FROM projects WHERE id = ?`, t.ProjectID).
			Scan(&desc, &repoPath, &lang, &instructions); err != nil {
			return err
		}
		rid, now := ulid.Make().String(), nowString()
		if _, err := tx.Exec(
			`INSERT INTO refinements (id, task_id, state, actor, backend, base_title, base_body, started_at, created_at, updated_at, sign_in_origin)
			 VALUES (?, ?, 'running', ?, ?, ?, ?, ?, ?, ?, ?)`,
			rid, t.ID, actor, backend, t.Title, t.Body, now, now, now, origin); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: %s already has a running refinement", ErrConflict, t.DisplayID)
			}
			return fmt.Errorf("insert refinement: %w", err)
		}
		if origin != "" {
			var state string
			var at sql.NullString
			err := tx.QueryRow(`SELECT state, sign_in_retry_at FROM refinements WHERE id = ? AND task_id = ?`, origin, t.ID).Scan(&state, &at)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: refinement %s", ErrNotFound, origin)
			}
			if err != nil {
				return err
			}
			if state != string(model.RefinementFailed) || !at.Valid {
				return fmt.Errorf("%w: refinement %s is not waiting for a sign-in retry", ErrConflict, origin)
			}
		}
		if _, err := tx.Exec(`UPDATE refinements SET sign_in_retry_at = NULL WHERE task_id = ? AND sign_in_retry_at IS NOT NULL`, t.ID); err != nil {
			return fmt.Errorf("cancel sign-in retry: %w", err)
		}
		started := "started"
		if err := appendActivity(tx, t.ID, actor, "refine", nil, &started); err != nil {
			return err
		}
		if err := refinementEvent(tx, actor, "refinement.started", t, rid); err != nil {
			return err
		}
		if r, err = scanRefinement(tx.QueryRow(`SELECT `+refinementCols+` FROM refinements WHERE id = ?`, rid)); err != nil {
			return err
		}
		var projectName string
		if err := tx.QueryRow(`SELECT name FROM projects WHERE id = ?`, t.ProjectID).Scan(&projectName); err != nil {
			return err
		}
		comments, err := refineComments(tx, t.ID)
		if err != nil {
			return err
		}
		descImages, byComment, err := loadTaskImages(tx, t.ID)
		if err != nil {
			return err
		}
		for i := range comments {
			comments[i].Images = len(byComment[comments[i].ID])
			comments[i].ImageIDs = imageIDs(byComment[comments[i].ID])
		}
		related, err := refineRelated(tx, t)
		if err != nil {
			return err
		}
		learned, err := approvedLearned(tx, t.ProjectID)
		if err != nil {
			return err
		}
		workKinds, err := refineWorkKindsTx(tx, t.ProjectID, t.ID)
		if err != nil {
			return err
		}
		rc = &model.RefineContext{
			Learned:      learned,
			WorkKinds:    workKinds,
			RefinementID: rid, DisplayID: t.DisplayID, Title: t.Title, Body: derefStr(t.Body),
			ProjectName: projectName, ProjectDescription: desc,
			RepoPath: repoPath.String, Language: lang.String, Instructions: instructions, Images: len(descImages), TaskID: t.ID, ImageIDs: imageIDs(descImages), Comments: comments, Related: related,
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return r, rc, nil
}

// refineComments returns the task's comments, oldest first, for the prompt.
// Proposal and failure comments of earlier runs are left out so an old
// proposal does not steer the new one. Filtering by actor would also drop the
// comments of other agents that write as claude-code. The note that automatic
// refine switched Backend is left out too: it says nothing about the task.
func refineComments(tx *sql.Tx, taskID string) ([]model.RefineComment, error) {
	rows, err := tx.Query(commentSelect+` WHERE task_id = ?
		AND id NOT IN (SELECT comment_id FROM refinements WHERE task_id = ? AND comment_id IS NOT NULL)
		AND NOT (actor = ? AND substr(body, 1, ?) = ?)
		ORDER BY created_at, id`, taskID, taskID,
		model.RefineAutoActor, len(model.RefineSwitchCommentPrefix), model.RefineSwitchCommentPrefix)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.RefineComment{}
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, model.RefineComment{ID: c.ID, Actor: c.Actor, CreatedAt: c.CreatedAt, Body: c.Body})
	}
	return out, rows.Err()
}

// MarkRefinementProcessStarted records that the claude process actually began,
// which ends the "queued" phase.
func (s *Store) MarkRefinementProcessStarted(ctx context.Context, rid string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		now := nowString()
		res, err := tx.Exec(`UPDATE refinements SET process_started_at = COALESCE(process_started_at, ?), updated_at = ? WHERE id = ?`, now, now, rid)
		if err != nil {
			return fmt.Errorf("mark refinement started: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return fmt.Errorf("%w: refinement %s", ErrNotFound, rid)
		}
		return nil
	})
}

// finishRefinement moves a running refinement to its final state and writes the
// proposal or failure comment. set holds the extra column assignments.
func finishRefinement(tx *sql.Tx, rid, state, eventType, comment string, set map[string]any) error {
	var taskID, cur, backend string
	if err := tx.QueryRow(`SELECT task_id, state, backend FROM refinements WHERE id = ?`, rid).Scan(&taskID, &cur, &backend); err != nil {
		return notFoundIfNoRows(err, "refinement "+rid)
	}
	if cur != string(model.RefinementRunning) {
		return fmt.Errorf("%w: refinement %s is %s", ErrConflict, rid, cur)
	}
	t, err := taskByID(tx, taskID)
	if err != nil {
		return err
	}
	cid, err := insertComment(tx, t, model.RefineActorFor(backend), comment, nil)
	if err != nil {
		return err
	}
	now := nowString()
	if _, err := tx.Exec(
		`UPDATE refinements SET state = ?, comment_id = ?, finished_at = ?, updated_at = ?,
		        proposed_title = ?, proposed_body = ?, objection_kind = ?, objection_reason = ?, proposed_label = ?,
		        error_kind = ?, error_detail = ?
		  WHERE id = ?`,
		state, cid, now, now, set["proposed_title"], set["proposed_body"], set["objection_kind"], set["objection_reason"], set["proposed_label"],
		set["error_kind"], set["error_detail"], rid); err != nil {
		return fmt.Errorf("finish refinement: %w", err)
	}
	return refinementEvent(tx, model.RefineActorFor(backend), eventType, t, rid)
}

// SucceedRefinement stores the proposal and writes it as a comment. When the
// project has auto-apply on, the proposal has no objection and the task is
// unchanged since the run started, it is applied in the same transaction as
// the refine actor and left awaiting the owner's review. Otherwise the task
// is not changed until the proposal is applied.
func (s *Store) SucceedRefinement(ctx context.Context, rid, title, body string, obj *model.Objection, comment string) error {
	return s.SucceedRefinementLabeled(ctx, rid, title, body, "", obj, comment)
}

// SucceedRefinementLabeled is SucceedRefinement with a proposed kind label.
// An empty or unknown label proposes none.
func (s *Store) SucceedRefinementLabeled(ctx context.Context, rid, title, body, label string, obj *model.Objection, comment string) error {
	set := map[string]any{"proposed_title": title, "proposed_body": body}
	if obj != nil {
		set["objection_kind"] = string(obj.Kind)
		set["objection_reason"] = obj.Reason
	}
	var fin *model.RefineFinished
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		// A work kind is a label only in the projects that use it.
		var projectID string
		if err := tx.QueryRow(`SELECT t.project_id FROM refinements r JOIN tasks t ON t.id = r.task_id WHERE r.id = ?`, rid).Scan(&projectID); err != nil {
			return notFoundIfNoRows(err, "refinement "+rid)
		}
		l, ok, err := refineLabelTx(tx, projectID, label)
		if err != nil {
			return err
		}
		if ok {
			set["proposed_label"] = l.Name
		}
		if err := finishRefinement(tx, rid, string(model.RefinementSucceeded), "refinement.succeeded", comment, set); err != nil {
			return err
		}
		if err := autoApplyTx(tx, rid, title, body, obj); err != nil {
			return err
		}
		fin, err = refineFinishedOf(tx, rid)
		return err
	})
	if err == nil {
		s.notifyRefine(fin)
	}
	return err
}

// GetRefinement returns refinement rid of task id. ErrNotFound when either is
// missing or the refinement belongs to another task.
func (s *Store) GetRefinement(ctx context.Context, id model.DisplayID, rid string) (*model.Refinement, error) {
	var out *model.Refinement
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		r, err := scanRefinement(tx.QueryRow(`SELECT `+refinementCols+` FROM refinements WHERE id = ?`, rid))
		if err != nil {
			return notFoundIfNoRows(err, "refinement "+rid)
		}
		if r.TaskID != t.ID {
			return fmt.Errorf("%w: refinement %s on %s", ErrNotFound, rid, id)
		}
		out = r
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// refineFinishedOf describes a refinement that finished in tx, for the
// notifier. It reads after any auto-apply so the title and outcome match.
func refineFinishedOf(tx *sql.Tx, rid string) (*model.RefineFinished, error) {
	var taskID, state string
	var auto int
	if err := tx.QueryRow(`SELECT task_id, state, auto_applied FROM refinements WHERE id = ?`, rid).
		Scan(&taskID, &state, &auto); err != nil {
		return nil, err
	}
	t, err := taskByID(tx, taskID)
	if err != nil {
		return nil, err
	}
	id, err := model.ParseDisplayID(t.DisplayID)
	if err != nil {
		return nil, err
	}
	outcome := model.RefineFailed
	switch {
	case state != string(model.RefinementSucceeded):
	case auto != 0:
		outcome = model.RefineApplied
	default:
		outcome = model.RefineRefined
	}
	return &model.RefineFinished{
		RefinementID: rid, DisplayID: t.DisplayID, ProjectPrefix: id.Prefix, Title: t.Title, Outcome: outcome,
	}, nil
}

// notifyRefine calls the refine notifier. It is called after withTx returned,
// so the transaction is committed and writeMu is released.
func (s *Store) notifyRefine(fins ...*model.RefineFinished) {
	if s.refineNotifier == nil {
		return
	}
	for _, f := range fins {
		if f != nil {
			s.refineNotifier(*f)
		}
	}
}

// autoApplyTx applies a just-recorded proposal when the project allows it, the
// proposal has no objection and the owner did not edit the title or body while
// the run was going. It runs in the transaction that recorded the proposal so
// an owner edit cannot land between the check and the write.
func autoApplyTx(tx *sql.Tx, rid, title, body string, obj *model.Objection) error {
	if obj != nil {
		return nil
	}
	var taskID, baseTitle, backend string
	var baseBody sql.NullString
	if err := tx.QueryRow(`SELECT task_id, base_title, base_body, backend FROM refinements WHERE id = ?`, rid).
		Scan(&taskID, &baseTitle, &baseBody, &backend); err != nil {
		return err
	}
	t, err := taskByID(tx, taskID)
	if err != nil {
		return err
	}
	var on int
	if err := tx.QueryRow(`SELECT refine_auto_apply FROM projects WHERE id = ?`, t.ProjectID).Scan(&on); err != nil {
		return err
	}
	// NULL and empty bodies are the same text, as in the web's edited check.
	if on == 0 || t.Title != baseTitle || derefStr(t.Body) != baseBody.String {
		return nil
	}
	id, err := model.ParseDisplayID(t.DisplayID)
	if err != nil {
		return err
	}
	_, err = applyProposalTx(tx, model.RefineActorFor(backend), t, id, rid, title, body, true)
	return err
}

// SwitchRefinementBackend moves a running refinement to another backend, as
// automatic refine does when the first one is at its usage limit, so the row
// shows the CLI that wrote the proposal.
func (s *Store) SwitchRefinementBackend(ctx context.Context, rid, backend string) error {
	if !model.ValidRefineBackend(backend) {
		return fmt.Errorf("%w: refine backend %q must be %q or %q", ErrInvalid, backend, model.RefineBackendClaude, model.RefineBackendCodex)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE refinements SET backend = ?, updated_at = ? WHERE id = ? AND state = 'running'`, backend, nowString(), rid)
		if err != nil {
			return fmt.Errorf("switch refinement backend: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: running refinement %s", ErrNotFound, rid)
		}
		return nil
	})
}

// FailRefinement records why a run failed and writes a failure comment.
func (s *Store) FailRefinement(ctx context.Context, rid string, kind model.RefineErrorKind, detail, comment string) error {
	var fin *model.RefineFinished
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := finishRefinement(tx, rid, string(model.RefinementFailed), "refinement.failed", comment,
			map[string]any{"error_kind": string(kind), "error_detail": strOrNil(detail)}); err != nil {
			return err
		}
		var err error
		fin, err = refineFinishedOf(tx, rid)
		return err
	})
	// The owner stopped the run, so there is nothing to tell them.
	if err == nil && kind != model.RefineErrorCancelled {
		s.notifyRefine(fin)
	}
	return err
}

// InterruptRefinements fails every refinement still running, as at server
// start where the processes died with the previous server. It returns how many
// rows were interrupted.
func (s *Store) InterruptRefinements(ctx context.Context, comment string) (int, error) {
	n := 0
	var fins []*model.RefineFinished
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		fins = nil
		rows, err := tx.Query(`SELECT id FROM refinements WHERE state = 'running' AND ` + noRunnerWork(model.RunnerWorkRefinement, "refinements.id") + ` ORDER BY started_at, id`)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var rid string
			if err := rows.Scan(&rid); err != nil {
				_ = rows.Close()
				return err
			}
			ids = append(ids, rid)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, rid := range ids {
			if err := finishRefinement(tx, rid, string(model.RefinementFailed), "refinement.failed", comment,
				map[string]any{"error_kind": string(model.RefineErrorInterrupted)}); err != nil {
				return err
			}
			fin, err := refineFinishedOf(tx, rid)
			if err != nil {
				return err
			}
			fins = append(fins, fin)
		}
		n = len(ids)
		return nil
	})
	if err != nil {
		return 0, err
	}
	s.notifyRefine(fins...)
	return n, nil
}

// ListRunningRefinements returns the running refinements, oldest first.
func (s *Store) ListRunningRefinements(ctx context.Context) ([]model.RunningRefinement, error) {
	out := []model.RunningRefinement{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(
			`SELECT r.id, p.prefix, t.number, t.title, r.process_started_at IS NULL, r.started_at
			   FROM refinements r
			   JOIN tasks t ON t.id = r.task_id
			   JOIN projects p ON p.id = t.project_id
			  WHERE r.state = 'running'
			  ORDER BY r.started_at, r.id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var x model.RunningRefinement
			var number int64
			var started string
			if err := rows.Scan(&x.RefinementID, &x.ProjectPrefix, &number, &x.Title, &x.Queued, &started); err != nil {
				return err
			}
			x.DisplayID = model.DisplayID{Prefix: x.ProjectPrefix, Number: number}.String()
			if x.StartedAt, err = parseTime(started); err != nil {
				return err
			}
			out = append(out, x)
		}
		if err := rows.Err(); err != nil || len(out) == 0 {
			return err
		}
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		for i := range out {
			if out[i].RunnerWait, err = s.refinementWaitTx(tx, runners, out[i].RefinementID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// appliedBody builds the task body for an applied proposal. The text being
// replaced stays in a collapsed block so nothing the owner wrote is lost.
func appliedBody(proposed string, original *string) string {
	if original == nil || *original == "" {
		return proposed
	}
	return proposed + "\n\n<details>\n<summary>Original text</summary>\n\n" + *original + "\n\n</details>"
}

// ApplyRefinement replaces the task's title and body with a succeeded
// proposal. The body at apply time, not at refine start, is what the details
// block keeps, so edits made while the run was going are not lost.
func (s *Store) ApplyRefinement(ctx context.Context, actor string, id model.DisplayID, rid string) (*model.Task, error) {
	var out *model.Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		var taskID, state string
		var propTitle, propBody, applied, dismissed sql.NullString
		if err := tx.QueryRow(`SELECT task_id, state, proposed_title, proposed_body, applied_at, dismissed_at FROM refinements WHERE id = ?`, rid).
			Scan(&taskID, &state, &propTitle, &propBody, &applied, &dismissed); err != nil {
			return notFoundIfNoRows(err, "refinement "+rid)
		}
		if taskID != t.ID {
			return fmt.Errorf("%w: refinement %s on %s", ErrNotFound, rid, id)
		}
		if state != string(model.RefinementSucceeded) || applied.Valid || dismissed.Valid {
			return fmt.Errorf("%w: refinement %s cannot be applied (%s)", ErrConflict, rid, state)
		}
		out, err = applyProposalTx(tx, actor, t, id, rid, propTitle.String, propBody.String, false)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// applyProposalTx writes a proposal into the task and marks the refinement
// applied. Both the owner's Apply and auto-apply go through it so they write
// the same rows.
func applyProposalTx(tx *sql.Tx, actor string, t *model.Task, id model.DisplayID, rid, title, body string, auto bool) (*model.Task, error) {
	newBody := appliedBody(body, t.Body)
	in := model.UpdateTaskInput{Title: &title, Body: &newBody}
	labels, err := proposedLabels(tx, actor, t, rid)
	if err != nil {
		return nil, err
	}
	in.Labels = labels
	out, err := updateTaskTx(tx, actor, id, in, "", false, moveTarget{})
	if err != nil {
		return nil, err
	}
	now := nowString()
	if _, err := tx.Exec(`UPDATE refinements SET applied_at = ?, auto_applied = ?, updated_at = ? WHERE id = ?`, now, auto, now, rid); err != nil {
		return nil, fmt.Errorf("mark refinement applied: %w", err)
	}
	appliedValue := "applied"
	if err := appendActivity(tx, t.ID, actor, "refine", nil, &appliedValue); err != nil {
		return nil, err
	}
	if err := refinementEvent(tx, actor, "refinement.applied", t, rid); err != nil {
		return nil, err
	}
	return out, nil
}

// DismissRefinement closes a succeeded proposal without applying it. The task
// itself is left alone, so its updated_at does not move.
func (s *Store) DismissRefinement(ctx context.Context, actor string, id model.DisplayID, rid string) (*model.Task, error) {
	var out *model.Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		var taskID, state string
		var applied, dismissed sql.NullString
		if err := tx.QueryRow(`SELECT task_id, state, applied_at, dismissed_at FROM refinements WHERE id = ?`, rid).
			Scan(&taskID, &state, &applied, &dismissed); err != nil {
			return notFoundIfNoRows(err, "refinement "+rid)
		}
		if taskID != t.ID {
			return fmt.Errorf("%w: refinement %s on %s", ErrNotFound, rid, id)
		}
		if state != string(model.RefinementSucceeded) || applied.Valid || dismissed.Valid {
			return fmt.Errorf("%w: refinement %s cannot be dismissed (%s)", ErrConflict, rid, state)
		}
		now := nowString()
		if _, err := tx.Exec(`UPDATE refinements SET dismissed_at = ?, updated_at = ? WHERE id = ?`, now, now, rid); err != nil {
			return fmt.Errorf("mark refinement dismissed: %w", err)
		}
		dismissedValue := "dismissed"
		if err := appendActivity(tx, t.ID, actor, "refine", nil, &dismissedValue); err != nil {
			return err
		}
		if err := refinementEvent(tx, actor, "refinement.dismissed", t, rid); err != nil {
			return err
		}
		out, err = taskByID(tx, t.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ReviewRefinement records that the owner read an applied proposal. The
// task is left alone, so its updated_at does not move, except when the project
// has refine_review_to_todo on and the task is in the backlog: then it moves to
// the project's first todo status in the same transaction. The web UI only
// enables the review when no blank is left, so this is where the server learns
// that the task is ready without parsing the body. A project without a todo
// status keeps the task where it is. A manual Apply can be reviewed too: it may
// leave blanks, so Apply alone never moves the task. The refinement need not be
// the newest: reviewing an older one is harmless and avoids a race with a run
// that just finished.
func (s *Store) ReviewRefinement(ctx context.Context, actor string, id model.DisplayID, rid string) (*model.Task, error) {
	var out *model.Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		var taskID string
		var applied, reviewed sql.NullString
		if err := tx.QueryRow(`SELECT task_id, applied_at, reviewed_at FROM refinements WHERE id = ?`, rid).
			Scan(&taskID, &applied, &reviewed); err != nil {
			return notFoundIfNoRows(err, "refinement "+rid)
		}
		if taskID != t.ID {
			return fmt.Errorf("%w: refinement %s on %s", ErrNotFound, rid, id)
		}
		if !applied.Valid || reviewed.Valid {
			return fmt.Errorf("%w: refinement %s cannot be reviewed", ErrConflict, rid)
		}
		now := nowString()
		if _, err := tx.Exec(`UPDATE refinements SET reviewed_at = ?, updated_at = ? WHERE id = ?`, now, now, rid); err != nil {
			return fmt.Errorf("mark refinement reviewed: %w", err)
		}
		reviewedValue := "reviewed"
		if err := appendActivity(tx, t.ID, actor, "refine", nil, &reviewedValue); err != nil {
			return err
		}
		if err := refinementEvent(tx, actor, "refinement.reviewed", t, rid); err != nil {
			return err
		}
		if err := moveReviewedToTodo(tx, actor, id, t); err != nil {
			return err
		}
		out, err = taskByID(tx, t.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// moveReviewedToTodo moves a backlog task to the project's first todo status
// when the project asks for it. It goes through updateTaskTx so the move
// follows the rules of any status change.
func moveReviewedToTodo(tx *sql.Tx, actor string, id model.DisplayID, t *model.Task) error {
	if t.StatusCategory != model.CategoryBacklog {
		return nil
	}
	var on int
	if err := tx.QueryRow(`SELECT refine_review_to_todo FROM projects WHERE id = ?`, t.ProjectID).Scan(&on); err != nil {
		return fmt.Errorf("read refine_review_to_todo: %w", err)
	}
	if on == 0 {
		return nil
	}
	var name string
	err := tx.QueryRow(`SELECT name FROM statuses WHERE project_id = ? AND category = ? ORDER BY rank LIMIT 1`,
		t.ProjectID, string(model.CategoryTodo)).Scan(&name)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("find todo status: %w", err)
	}
	_, err = updateTaskTx(tx, actor, id, model.UpdateTaskInput{Status: &name}, "", false, moveTarget{})
	return err
}

// RefineAutoStartCandidates returns the tasks that automatic refine should
// start on: backlog tasks of opted-in, unarchived projects with a repository
// here or on a runner that is online (see autoRefineProjectsTx),
// that no refinement has ever touched and whose title and body were last
// edited at or before the given time, at most limit of them. The wait is measured from title and
// body edits only, so comments, priority and status changes do not restart
// it. The oldest edit comes first.
func (s *Store) RefineAutoStartCandidates(ctx context.Context, before time.Time, limit int) ([]model.DisplayID, error) {
	out := []model.DisplayID{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		const lastEdit = `MAX(t.created_at, COALESCE((SELECT MAX(a.at) FROM activity a
			WHERE a.task_id = t.id AND a.field IN ('title', 'body')), t.created_at))`
		projects, err := s.autoRefineProjectsTx(tx)
		if err != nil {
			return err
		}
		eligible, err := json.Marshal(projects)
		if err != nil {
			return err
		}
		rows, err := tx.Query(
			`SELECT p.prefix, t.number
			   FROM tasks t
			   JOIN projects p ON p.id = t.project_id
			   JOIN statuses st ON st.id = t.status_id
			  WHERE p.id IN (SELECT value FROM json_each(?))
			    AND `+scheduleTemplateCond+`
			    AND p.archived_at IS NULL AND st.category = 'backlog'
			    AND NOT EXISTS (SELECT 1 FROM refinements r WHERE r.task_id = t.id)
			    AND `+lastEdit+` <= ?
			  ORDER BY `+lastEdit+`, t.id
			  LIMIT ?`, string(eligible), formatTime(before), limit)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id model.DisplayID
			if err := rows.Scan(&id.Prefix, &id.Number); err != nil {
				return err
			}
			out = append(out, id)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("list refine auto start candidates: %w", err)
	}
	return out, nil
}

// refineRelated returns the tasks linked to t for the refine prompt: related
// links, the parent, then the children, each with the state of its pull
// requests. A task linked in more than one way appears once.
func refineRelated(tx *sql.Tx, t *model.Task) ([]model.RefineRelated, error) {
	ids := []struct{ id, link string }{}
	rel, err := tx.Query(
		`SELECT CASE WHEN task_a_id = ?1 THEN task_b_id ELSE task_a_id END FROM relations
		 WHERE task_a_id = ?1 OR task_b_id = ?1 ORDER BY created_at, task_a_id, task_b_id`, t.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rel.Close() }()
	for rel.Next() {
		var id string
		if err := rel.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, struct{ id, link string }{id, "related"})
	}
	if err := rel.Err(); err != nil {
		return nil, err
	}
	if t.ParentID != nil {
		ids = append(ids, struct{ id, link string }{*t.ParentID, "parent"})
	}
	rows, err := tx.Query(`SELECT id FROM tasks WHERE parent_id = ? ORDER BY rank, id`, t.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, struct{ id, link string }{id, "child"})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []model.RefineRelated{}
	seen := map[string]bool{}
	for _, e := range ids {
		if seen[e.id] || len(out) == model.RefineMaxRelated {
			continue
		}
		seen[e.id] = true
		o, err := taskByID(tx, e.id)
		if err != nil {
			return nil, err
		}
		prs, err := loadPullRequests(tx, e.id)
		if err != nil {
			return nil, err
		}
		r := model.RefineRelated{
			DisplayID: o.DisplayID, Title: o.Title, Status: o.StatusName, Link: e.link,
			PullRequests: []model.RefineRelatedPR{},
		}
		for _, p := range prs[:min(len(prs), model.RefineMaxRelatedPRs)] {
			r.PullRequests = append(r.PullRequests, model.RefineRelatedPR{URL: p.URL, State: refinePRState(p)})
		}
		out = append(out, r)
	}
	return out, nil
}

func refinePRState(p model.PullRequest) string {
	switch {
	case p.State == nil:
		return "unknown"
	case *p.State == model.PRStateOpen && p.IsDraft:
		return "draft"
	default:
		return strings.ToLower(*p.State)
	}
}

// proposedLabels returns the task's label names plus the refinement's proposed
// kind label, creating the label in the project when it does not exist. Labels
// already on the task stay, so a label the owner set by hand is never removed.
// It returns nil (leave labels alone) when nothing was proposed.
func proposedLabels(tx *sql.Tx, actor string, t *model.Task, rid string) (*[]string, error) {
	var prop sql.NullString
	if err := tx.QueryRow(`SELECT proposed_label FROM refinements WHERE id = ?`, rid).Scan(&prop); err != nil {
		return nil, err
	}
	l, ok, err := refineLabelTx(tx, t.ProjectID, prop.String)
	if err != nil || !ok {
		return nil, err
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM labels WHERE project_id = ? AND lower(name) = lower(?)`, t.ProjectID, l.Name).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		if _, err := insertLabelTx(tx, actor, t.ProjectID, l.Name, l.Color, l.Description); err != nil {
			return nil, err
		}
	}
	cur, err := taskWithLabels(tx, t.ID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(cur.Labels)+1)
	have := false
	for _, x := range cur.Labels {
		names = append(names, x.Name)
		have = have || strings.EqualFold(x.Name, l.Name)
	}
	if !have {
		names = append(names, l.Name)
	}
	return &names, nil
}
