package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ksoichiro/fuda/internal/model"
)

// StartableTask returns the task and its project when an agent may be started
// on it. It is a pre-check: the handler runs it before launching Paseo so that
// no agent is started for a task that could not be recorded afterwards.
func (s *Store) StartableTask(ctx context.Context, id model.DisplayID) (*model.TaskDetail, *model.Project, error) {
	return s.startableTask(ctx, id, false)
}

// AgentStartableTask is StartableTask for agent sessions, which may also be
// started on a finished task (a follow-up after the task was closed).
func (s *Store) AgentStartableTask(ctx context.Context, id model.DisplayID) (*model.TaskDetail, *model.Project, error) {
	return s.startableTask(ctx, id, true)
}

func (s *Store) startableTask(ctx context.Context, id model.DisplayID, allowFinished bool) (*model.TaskDetail, *model.Project, error) {
	d, err := s.GetTask(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if !allowFinished && d.StatusCategory.IsFinished() {
		return nil, nil, fmt.Errorf("%w: finished tasks cannot be started", ErrInvalid)
	}
	p, err := s.GetProject(ctx, d.Prefix)
	if err != nil {
		return nil, nil, err
	}
	if p.RepoPath == nil || *p.RepoPath == "" {
		return nil, nil, fmt.Errorf("%w: project %s has no repository path", ErrInvalid, p.Prefix)
	}
	return d, p, nil
}

// RecordAgentStart adds the comment and, for a backlog, todo or waiting task,
// moves it to the project's first in_progress status, in one transaction. A
// waiting task is moved too because the web UI asks before starting one, so a
// start means the wait is over. The move goes through updateTaskTx so it
// follows the same rules as any status change. A project without an
// in_progress status keeps the task where it is.
func (s *Store) RecordAgentStart(ctx context.Context, actor string, id model.DisplayID, comment string) (*model.TaskDetail, error) {
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		switch t.StatusCategory {
		case model.CategoryBacklog, model.CategoryTodo, model.CategoryWaiting:
			var name string
			err := tx.QueryRow(
				`SELECT name FROM statuses WHERE project_id = ? AND category = ? ORDER BY rank LIMIT 1`,
				t.ProjectID, string(model.CategoryInProgress)).Scan(&name)
			switch {
			case err == nil:
				if _, err := updateTaskTx(tx, actor, id, model.UpdateTaskInput{Status: &name}, "", false, moveTarget{}); err != nil {
					return err
				}
			case !errors.Is(err, sql.ErrNoRows):
				return fmt.Errorf("find in_progress status: %w", err)
			}
		}
		_, err = insertComment(tx, t, actor, comment, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetTask(ctx, id)
}
