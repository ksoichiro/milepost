package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const scanCols = `id, task_id, state, actor, backend, compared, error, created_at, finished_at`

func scanRelationScan(r rowScanner) (*model.RelationScan, error) {
	var x model.RelationScan
	var created string
	var finished sql.NullString
	if err := r.Scan(&x.ID, &x.TaskID, &x.State, &x.Actor, &x.Backend, &x.Compared, &x.Error, &created, &finished); err != nil {
		return nil, err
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
	x.Candidates = []model.RelationCandidate{}
	return &x, nil
}

const candidateSelect = `SELECT c.id, c.scan_id, p.prefix, o.number, o.title, c.kind, c.reason, c.status, c.decided_at, c.created_at
	FROM relation_candidates c
	JOIN tasks o ON o.id = c.other_task_id
	JOIN projects p ON p.id = o.project_id`

func scanCandidate(r rowScanner) (*model.RelationCandidate, error) {
	var c model.RelationCandidate
	var prefix, created string
	var number int64
	var decided sql.NullString
	if err := r.Scan(&c.ID, &c.ScanID, &prefix, &number, &c.Title, &c.Kind, &c.Reason, &c.Status, &decided, &created); err != nil {
		return nil, err
	}
	c.DisplayID = model.DisplayID{Prefix: prefix, Number: number}.String()
	var err error
	if c.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if decided.Valid {
		t, err := parseTime(decided.String)
		if err != nil {
			return nil, err
		}
		c.DecidedAt = &t
	}
	return &c, nil
}

// CreateRelationScan records a running scan of the task. A second one while
// another runs is ErrConflict.
func (s *Store) CreateRelationScan(ctx context.Context, actor string, id model.DisplayID, backend string) (*model.RelationScan, error) {
	var out *model.RelationScan
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		sid := ulid.Make().String()
		if _, err := tx.Exec(
			`INSERT INTO relation_scans (id, task_id, state, actor, backend, created_at) VALUES (?, ?, 'running', ?, ?, ?)`,
			sid, t.ID, actor, backend, nowString()); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: %s already has a running scan", ErrConflict, id)
			}
			return fmt.Errorf("insert relation scan: %w", err)
		}
		out, err = scanRelationScan(tx.QueryRow(`SELECT `+scanCols+` FROM relation_scans WHERE id = ?`, sid))
		return err
	})
	return out, err
}

// RelationCandidateDraft is a candidate as the model returned it. Other is a
// display ID.
type RelationCandidateDraft struct {
	Other, Kind, Reason string
}

// FinishRelationScan marks a running scan succeeded and stores its candidates.
// Drafts naming an unknown task, the scanned task itself, a task of another
// project, or a task already linked, and repeated or invalid ones, are dropped.
// It returns how many candidates were stored.
func (s *Store) FinishRelationScan(ctx context.Context, id string, compared int, drafts []RelationCandidateDraft) (int, error) {
	stored := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var taskID, state string
		if err := tx.QueryRow(`SELECT task_id, state FROM relation_scans WHERE id = ?`, id).Scan(&taskID, &state); err != nil {
			if err == sql.ErrNoRows {
				return fmt.Errorf("%w: relation scan %s", ErrNotFound, id)
			}
			return err
		}
		if state != model.ScanRunning {
			return fmt.Errorf("%w: relation scan %s is %s", ErrConflict, id, state)
		}
		subject, err := taskByID(tx, taskID)
		if err != nil {
			return err
		}
		subjectID, err := model.ParseDisplayID(subject.DisplayID)
		if err != nil {
			return err
		}
		linked := map[string]bool{}
		rel, err := loadRelated(tx, taskID)
		if err != nil {
			return err
		}
		for _, r := range rel {
			linked[r.DisplayID] = true
		}
		now := nowString()
		seen := map[string]bool{}
		for _, d := range drafts {
			if stored >= model.MaxRelationCandidates {
				break
			}
			did, err := model.ParseDisplayID(strings.TrimSpace(d.Other))
			if err != nil || did.Prefix != subjectID.Prefix {
				continue
			}
			switch d.Kind {
			case relationRelated, relationDuplicates, relationDuplicatedBy:
			default:
				continue
			}
			other, err := taskByDisplayID(tx, did)
			if err != nil || other.ID == taskID || linked[other.DisplayID] || seen[other.ID] {
				continue
			}
			seen[other.ID] = true
			if _, err := tx.Exec(
				`INSERT INTO relation_candidates (id, scan_id, other_task_id, kind, reason, status, created_at)
				 VALUES (?, ?, ?, ?, ?, 'pending', ?)`,
				ulid.Make().String(), id, other.ID, d.Kind,
				truncateBytes(strings.TrimSpace(d.Reason), model.MaxCandidateReason), now); err != nil {
				return fmt.Errorf("insert relation candidate: %w", err)
			}
			stored++
		}
		_, err = tx.Exec(`UPDATE relation_scans SET state = 'succeeded', compared = ?, finished_at = ? WHERE id = ?`, compared, now, id)
		return err
	})
	if err != nil {
		return 0, err
	}
	return stored, nil
}

// FailRelationScan marks a running scan failed. A finished one is ErrConflict.
func (s *Store) FailRelationScan(ctx context.Context, id, msg string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE relation_scans SET state = 'failed', error = ?, finished_at = ? WHERE id = ? AND state = 'running'`,
			truncateBytes(msg, 2000), nowString(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var one int
			if err := tx.QueryRow(`SELECT 1 FROM relation_scans WHERE id = ?`, id).Scan(&one); err != nil {
				return fmt.Errorf("%w: relation scan %s", ErrNotFound, id)
			}
			return fmt.Errorf("%w: relation scan %s is not running", ErrConflict, id)
		}
		return nil
	})
}

// InterruptRelationScans fails every scan still running, as at server start
// where the runs died with the previous server. It returns how many.
func (s *Store) InterruptRelationScans(ctx context.Context) (int, error) {
	n := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE relation_scans SET state = 'failed', error = 'interrupted by a restart', finished_at = ? WHERE state = 'running' AND `+noRunnerWork(model.RunnerWorkScan, "relation_scans.id"), nowString())
		if err != nil {
			return err
		}
		c, _ := res.RowsAffected()
		n = int(c)
		return nil
	})
	return n, err
}

// LatestRelationScan returns the newest scan of the task with its candidates,
// or nil when the task was never scanned.
func (s *Store) LatestRelationScan(ctx context.Context, id model.DisplayID) (*model.RelationScan, error) {
	var out *model.RelationScan
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		x, err := scanRelationScan(tx.QueryRow(
			`SELECT `+scanCols+` FROM relation_scans WHERE task_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, t.ID))
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(candidateSelect+` WHERE c.scan_id = ? ORDER BY c.created_at, c.id`, x.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			c, err := scanCandidate(rows)
			if err != nil {
				return err
			}
			x.Candidates = append(x.Candidates, *c)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		out = x
		return nil
	})
	return out, err
}

// UpdateRelationCandidate sets a candidate pending, dismissed or linked.
// Linking creates the relation in the same transaction, with the same rules as
// LinkTasks, so a refused link (for example a duplicates cycle) leaves the
// candidate pending. A linked candidate is final.
func (s *Store) UpdateRelationCandidate(ctx context.Context, actor, id string, in model.UpdateRelationCandidateInput) (*model.RelationCandidate, error) {
	switch in.Status {
	case "pending", "dismissed", "linked":
	default:
		return nil, fmt.Errorf("%w: status must be pending, dismissed or linked", ErrInvalid)
	}
	var out *model.RelationCandidate
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var status, kind, subjectID, otherID string
		err := tx.QueryRow(`SELECT c.status, c.kind, sc.task_id, c.other_task_id
			FROM relation_candidates c JOIN relation_scans sc ON sc.id = c.scan_id WHERE c.id = ?`, id).
			Scan(&status, &kind, &subjectID, &otherID)
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: relation candidate %s", ErrNotFound, id)
		}
		if err != nil {
			return err
		}
		if status == "linked" && in.Status != "linked" {
			return fmt.Errorf("%w: relation candidate %s is already linked, unlink the tasks instead", ErrConflict, id)
		}
		if in.Status == "linked" && status != "linked" {
			a, err := taskByID(tx, subjectID)
			if err != nil {
				return err
			}
			b, err := taskByID(tx, otherID)
			if err != nil {
				return err
			}
			aid, _ := model.ParseDisplayID(a.DisplayID)
			bid, _ := model.ParseDisplayID(b.DisplayID)
			if err := linkTx(tx, actor, aid, bid, kind); err != nil {
				return err
			}
		}
		var decided any
		if in.Status != "pending" {
			decided = nowString()
		}
		if _, err := tx.Exec(`UPDATE relation_candidates SET status = ?, decided_at = ? WHERE id = ?`, in.Status, decided, id); err != nil {
			return err
		}
		out, err = scanCandidate(tx.QueryRow(candidateSelect+` WHERE c.id = ?`, id))
		return err
	})
	return out, err
}

const (
	// scanBudget caps the text one scan shows to the model.
	scanBudget = 200 << 10
	// scanComments is how many of the newest comments of a task are shown.
	scanComments = 3
)

// scanDetail is how much of each task a scan shows. The richest level that fits
// the budget is used, so a project too big to show in full still has every
// task compared by its title.
type scanDetail struct{ body, comment, comments int }

var scanDetails = []scanDetail{{800, 300, scanComments}, {300, 0, 0}, {0, 0, 0}}

// RelationScanInput gathers what a scan of the task shows to the model: the
// task itself, and every other task of its project (finished ones included)
// that is not linked to it yet. Comments written by milepost itself (refine
// proposals, auto start notes) are left out, because they repeat the task or
// say nothing about it. When even the titles exceed the budget, the least
// recently updated tasks are dropped.
func (s *Store) RelationScanInput(ctx context.Context, id model.DisplayID) (*model.ScanInput, error) {
	var out *model.ScanInput
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		subject, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		linked := map[string]bool{}
		rel, err := loadRelated(tx, subject.ID)
		if err != nil {
			return err
		}
		for _, r := range rel {
			linked[r.DisplayID] = true
		}
		type row struct {
			id string
			t  model.ScanTask
		}
		load := func(where string, args ...any) ([]row, error) {
			rows, err := tx.Query(`SELECT t.id, p.prefix, t.number, t.title, t.body, st.name
				FROM tasks t JOIN projects p ON p.id = t.project_id JOIN statuses st ON st.id = t.status_id
				WHERE `+where+` ORDER BY t.updated_at DESC, t.id`, args...)
			if err != nil {
				return nil, err
			}
			defer func() { _ = rows.Close() }()
			var rs []row
			for rows.Next() {
				var r row
				var prefix string
				var number int64
				if err := rows.Scan(&r.id, &prefix, &number, &r.t.Title, &r.t.Body, &r.t.Status); err != nil {
					return nil, err
				}
				r.t.DisplayID = model.DisplayID{Prefix: prefix, Number: number}.String()
				rs = append(rs, r)
			}
			return rs, rows.Err()
		}
		comments := func(taskID string) ([]string, error) {
			rows, err := tx.Query(`SELECT body FROM comments WHERE task_id = ?
				AND actor NOT IN ('milepost-auto-start', 'milepost-auto-refine')
				AND body NOT LIKE 'Refine proposal%'
				ORDER BY created_at DESC, id DESC LIMIT ?`, taskID, scanComments)
			if err != nil {
				return nil, err
			}
			defer func() { _ = rows.Close() }()
			var out []string
			for rows.Next() {
				var b string
				if err := rows.Scan(&b); err != nil {
					return nil, err
				}
				out = append(out, b)
			}
			return out, rows.Err()
		}
		subj, err := load(`t.id = ?`, subject.ID)
		if err != nil {
			return fmt.Errorf("load scanned task: %w", err)
		}
		if len(subj) != 1 {
			return fmt.Errorf("%w: task %s", ErrNotFound, id)
		}
		others, err := load(`t.project_id = ? AND t.id != ?`, subject.ProjectID, subject.ID)
		if err != nil {
			return err
		}
		kept := others[:0]
		for _, o := range others {
			if !linked[o.t.DisplayID] {
				kept = append(kept, o)
			}
		}
		others = kept
		fill := func(r row, d scanDetail) (model.ScanTask, error) {
			t := r.t
			t.Body = truncateBytes(strings.TrimSpace(t.Body), d.body)
			t.Comments = nil
			if d.comments > 0 {
				cs, err := comments(r.id)
				if err != nil {
					return t, err
				}
				for _, c := range cs {
					t.Comments = append(t.Comments, truncateBytes(strings.TrimSpace(c), d.comment))
				}
			}
			return t, nil
		}
		size := func(t model.ScanTask) int {
			n := len(t.DisplayID) + len(t.Title) + len(t.Body) + len(t.Status) + 16
			for _, c := range t.Comments {
				n += len(c) + 4
			}
			return n
		}
		subjectTask, err := fill(subj[0], scanDetails[0])
		if err != nil {
			return err
		}
		in := &model.ScanInput{Subject: subjectTask}
		for _, d := range scanDetails {
			list := make([]model.ScanTask, 0, len(others))
			total := size(in.Subject)
			for _, o := range others {
				t, err := fill(o, d)
				if err != nil {
					return err
				}
				if total += size(t); total > scanBudget {
					break
				}
				list = append(list, t)
			}
			in.Others = list
			if len(list) == len(others) {
				break
			}
		}
		out = in
		return nil
	})
	return out, err
}
