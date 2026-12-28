package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const analysisCols = `id, project_id, state, trigger, actor, backend, period_days, max_runs, refinements, blanks, error, created_at, finished_at`

const suggestionCols = `id, analysis_id, project_id, text, rationale, reject_reason, status, decided_at, created_at`

func scanAnalysis(r rowScanner) (*model.RefineAnalysis, error) {
	var a model.RefineAnalysis
	var created string
	var finished sql.NullString
	if err := r.Scan(&a.ID, &a.ProjectID, &a.State, &a.Trigger, &a.Actor, &a.Backend, &a.PeriodDays, &a.MaxRuns,
		&a.Refinements, &a.Blanks, &a.Error, &created, &finished); err != nil {
		return nil, err
	}
	var err error
	if a.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if finished.Valid {
		t, err := parseTime(finished.String)
		if err != nil {
			return nil, err
		}
		a.FinishedAt = &t
	}
	a.Suggestions = []model.RefineSuggestion{}
	return &a, nil
}

func scanSuggestion(r rowScanner) (*model.RefineSuggestion, error) {
	var x model.RefineSuggestion
	var created string
	var decided sql.NullString
	if err := r.Scan(&x.ID, &x.AnalysisID, &x.ProjectID, &x.Text, &x.Rationale, &x.RejectReason, &x.Status, &decided, &created); err != nil {
		return nil, err
	}
	var err error
	if x.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if decided.Valid {
		t, err := parseTime(decided.String)
		if err != nil {
			return nil, err
		}
		x.DecidedAt = &t
	}
	return &x, nil
}

// truncateBytes cuts s to at most n bytes without splitting a character.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// CreateRefineAnalysis records a running analysis for the project. Zero
// periodDays or maxRuns mean the defaults. A second one while another runs is
// ErrConflict, a window outside the limits ErrInvalid.
func (s *Store) CreateRefineAnalysis(ctx context.Context, actor, prefix, trigger, backend string, periodDays, maxRuns int) (*model.RefineAnalysis, error) {
	if periodDays == 0 {
		periodDays = model.DefaultAnalysisPeriodDays
	}
	if maxRuns == 0 {
		maxRuns = model.DefaultAnalysisMaxRuns
	}
	if periodDays < 1 || periodDays > model.MaxAnalysisPeriodDays {
		return nil, fmt.Errorf("%w: period_days must be 1 to %d", ErrInvalid, model.MaxAnalysisPeriodDays)
	}
	if maxRuns < 1 || maxRuns > model.MaxAnalysisMaxRuns {
		return nil, fmt.Errorf("%w: max_runs must be 1 to %d", ErrInvalid, model.MaxAnalysisMaxRuns)
	}
	if trigger != model.AnalysisManual && trigger != model.AnalysisAuto {
		return nil, fmt.Errorf("%w: trigger %q must be manual or auto", ErrInvalid, trigger)
	}
	var out *model.RefineAnalysis
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		id := ulid.Make().String()
		if _, err := tx.Exec(
			`INSERT INTO refine_analyses (id, project_id, state, trigger, actor, backend, period_days, max_runs, created_at)
			 VALUES (?, ?, 'running', ?, ?, ?, ?, ?, ?)`,
			id, p.ID, trigger, actor, backend, periodDays, maxRuns, nowString()); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: %s already has a running analysis", ErrConflict, p.Prefix)
			}
			return fmt.Errorf("insert refine analysis: %w", err)
		}
		out, err = scanAnalysis(tx.QueryRow(`SELECT `+analysisCols+` FROM refine_analyses WHERE id = ?`, id))
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RefineSuggestionDraft is a suggestion as the model returned it.
type RefineSuggestionDraft struct {
	Text, Rationale string
}

// FinishRefineAnalysis marks a running analysis succeeded and stores its
// suggestions. Drafts that are empty, repeat an earlier one, or equal (trimmed,
// case folded) an approved suggestion of the project, or a rejected one without
// a reason, are dropped (a rejection with a reason may be proposed again in a
// form that meets it), and the texts
// are cut to their limits. It returns how many suggestions were stored.
func (s *Store) FinishRefineAnalysis(ctx context.Context, id string, refinements, blanks int, drafts []RefineSuggestionDraft) (int, error) {
	stored := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var projectID, state string
		if err := tx.QueryRow(`SELECT project_id, state FROM refine_analyses WHERE id = ?`, id).Scan(&projectID, &state); err != nil {
			if err == sql.ErrNoRows {
				return fmt.Errorf("%w: refine analysis %s", ErrNotFound, id)
			}
			return err
		}
		if state != model.AnalysisRunning {
			return fmt.Errorf("%w: refine analysis %s is %s", ErrConflict, id, state)
		}
		seen := map[string]bool{}
		rows, err := tx.Query(`SELECT text FROM refine_suggestions WHERE project_id = ? AND (status = 'approved' OR (status = 'rejected' AND reject_reason = ''))`, projectID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var t string
			if err := rows.Scan(&t); err != nil {
				_ = rows.Close()
				return err
			}
			seen[strings.ToLower(strings.TrimSpace(t))] = true
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		now := nowString()
		for _, d := range drafts {
			text := truncateBytes(strings.TrimSpace(d.Text), model.MaxSuggestionText)
			key := strings.ToLower(strings.TrimSpace(text))
			if key == "" || seen[key] || stored >= model.MaxAnalysisSuggestions {
				continue
			}
			seen[key] = true
			if _, err := tx.Exec(
				`INSERT INTO refine_suggestions (id, analysis_id, project_id, text, rationale, status, created_at)
				 VALUES (?, ?, ?, ?, ?, 'pending', ?)`,
				ulid.Make().String(), id, projectID, text,
				truncateBytes(strings.TrimSpace(d.Rationale), model.MaxSuggestionRationale), now); err != nil {
				return fmt.Errorf("insert refine suggestion: %w", err)
			}
			stored++
		}
		_, err = tx.Exec(`UPDATE refine_analyses SET state = 'succeeded', refinements = ?, blanks = ?, finished_at = ? WHERE id = ?`,
			refinements, blanks, now, id)
		return err
	})
	if err != nil {
		return 0, err
	}
	return stored, nil
}

// FailRefineAnalysis marks a running analysis failed. A finished one is left
// alone and reported as ErrConflict.
func (s *Store) FailRefineAnalysis(ctx context.Context, id, msg string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE refine_analyses SET state = 'failed', error = ?, finished_at = ? WHERE id = ? AND state = 'running'`,
			truncateBytes(msg, 2000), nowString(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var one int
			if err := tx.QueryRow(`SELECT 1 FROM refine_analyses WHERE id = ?`, id).Scan(&one); err != nil {
				return fmt.Errorf("%w: refine analysis %s", ErrNotFound, id)
			}
			return fmt.Errorf("%w: refine analysis %s is not running", ErrConflict, id)
		}
		return nil
	})
}

// InterruptRefineAnalyses fails every analysis still running, as at server
// start where the runs died with the previous server. It returns how many.
func (s *Store) InterruptRefineAnalyses(ctx context.Context) (int, error) {
	n := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE refine_analyses SET state = 'failed', error = 'interrupted by a restart', finished_at = ? WHERE state = 'running' AND `+noRunnerWork(model.RunnerWorkAnalysis, "refine_analyses.id"), nowString())
		if err != nil {
			return err
		}
		c, _ := res.RowsAffected()
		n = int(c)
		return nil
	})
	return n, err
}

// GetRefineAnalysis returns one analysis with its suggestions.
func (s *Store) GetRefineAnalysis(ctx context.Context, id string) (*model.RefineAnalysis, error) {
	var out *model.RefineAnalysis
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		a, err := scanAnalysis(tx.QueryRow(`SELECT `+analysisCols+` FROM refine_analyses WHERE id = ?`, id))
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: refine analysis %s", ErrNotFound, id)
		}
		if err != nil {
			return err
		}
		xs, err := suggestionsOf(tx, a.ID)
		if err != nil {
			return err
		}
		a.Suggestions = xs
		out = a
		return nil
	})
	return out, err
}

func suggestionsOf(tx *sql.Tx, analysisID string) ([]model.RefineSuggestion, error) {
	rows, err := tx.Query(`SELECT `+suggestionCols+` FROM refine_suggestions WHERE analysis_id = ? ORDER BY created_at, id`, analysisID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.RefineSuggestion{}
	for rows.Next() {
		x, err := scanSuggestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

// ListRefineAnalyses returns the project's newest analyses, each with its
// suggestions.
func (s *Store) ListRefineAnalyses(ctx context.Context, prefix string) ([]model.RefineAnalysis, error) {
	out := []model.RefineAnalysis{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT `+analysisCols+` FROM refine_analyses WHERE project_id = ?
			ORDER BY created_at DESC, id DESC LIMIT ?`, p.ID, model.AnalysisListLimit)
		if err != nil {
			return err
		}
		for rows.Next() {
			a, err := scanAnalysis(rows)
			if err != nil {
				_ = rows.Close()
				return err
			}
			out = append(out, *a)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for i := range out {
			if out[i].Suggestions, err = suggestionsOf(tx, out[i].ID); err != nil {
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

// UpdateRefineSuggestion changes a suggestion's status, text, or both. Any
// status can follow any other: approve, reject, put back to pending, or revoke
// an approval. decided_at is set while the status is approved or rejected.
func (s *Store) UpdateRefineSuggestion(ctx context.Context, id string, in model.UpdateRefineSuggestionInput) (*model.RefineSuggestion, error) {
	var out *model.RefineSuggestion
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		x, err := scanSuggestion(tx.QueryRow(`SELECT `+suggestionCols+` FROM refine_suggestions WHERE id = ?`, id))
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: refine suggestion %s", ErrNotFound, id)
		}
		if err != nil {
			return err
		}
		text, status, reason := x.Text, x.Status, x.RejectReason
		if in.Text != nil {
			text = strings.TrimSpace(*in.Text)
			if text == "" {
				return fmt.Errorf("%w: text must not be empty", ErrInvalid)
			}
			if len(text) > model.MaxSuggestionText {
				return fmt.Errorf("%w: text is %d bytes, the limit is %d", ErrInvalid, len(text), model.MaxSuggestionText)
			}
		}
		if in.Status != nil {
			switch *in.Status {
			case model.SuggestionPending, model.SuggestionApproved, model.SuggestionRejected:
				status = *in.Status
			default:
				return fmt.Errorf("%w: status %q must be pending, approved or rejected", ErrInvalid, *in.Status)
			}
		}
		if in.RejectReason != nil {
			reason = strings.TrimSpace(*in.RejectReason)
			if len(reason) > model.MaxRejectReason {
				return fmt.Errorf("%w: reject_reason is %d bytes, the limit is %d", ErrInvalid, len(reason), model.MaxRejectReason)
			}
		}
		if status != model.SuggestionRejected {
			reason = ""
		}
		var decided any
		switch {
		case status == model.SuggestionPending:
		case x.DecidedAt != nil && status == x.Status:
			decided = formatTime(*x.DecidedAt)
		default:
			decided = nowString()
		}
		if _, err := tx.Exec(`UPDATE refine_suggestions SET text = ?, status = ?, reject_reason = ?, decided_at = ? WHERE id = ?`, text, status, reason, decided, id); err != nil {
			return err
		}
		out, err = scanSuggestion(tx.QueryRow(`SELECT `+suggestionCols+` FROM refine_suggestions WHERE id = ?`, id))
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// approvedLearned returns the text of the project's approved suggestions,
// oldest first, while they fit model.MaxLearnedBytes. A newer one that does not
// fit is left out, and so are the ones after it that would (the list is cut,
// not packed, so the rules stay in the order they were approved).
func approvedLearned(tx *sql.Tx, projectID string) ([]string, error) {
	rows, err := tx.Query(`SELECT text FROM refine_suggestions WHERE project_id = ? AND status = 'approved' ORDER BY created_at, id`, projectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	used := 0
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		if used+len(t) > model.MaxLearnedBytes {
			break
		}
		used += len(t)
		out = append(out, t)
	}
	return out, rows.Err()
}

// RefineAnalysisDue returns the prefixes of projects with the weekly analysis
// on that have no analysis created at or after since, in any state.
func (s *Store) RefineAnalysisDue(ctx context.Context, since time.Time) ([]string, error) {
	out := []string{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(
			`SELECT p.prefix FROM projects p
			  WHERE p.refine_analysis_enabled = 1 AND p.archived_at IS NULL
			    AND NOT EXISTS (SELECT 1 FROM refine_analyses a WHERE a.project_id = p.id AND a.created_at >= ?)
			  ORDER BY p.prefix`, formatTime(since))
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("list projects due for refine analysis: %w", err)
	}
	return out, nil
}

// RefineAnalysisInput rebuilds what the analysis reads: the newest applied
// refinements of the project inside the analysis window that left blanks, and
// what became of each blank in the task's current body. labels extracts the
// blank labels of a body (the refine package owns the blank syntax, which the
// store cannot import). The input stops at model.MaxAnalysisInputBytes.
func (s *Store) RefineAnalysisInput(ctx context.Context, id string, labels func(body string) []string) (*model.AnalysisInput, error) {
	out := &model.AnalysisInput{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		a, err := scanAnalysis(tx.QueryRow(`SELECT `+analysisCols+` FROM refine_analyses WHERE id = ?`, id))
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: refine analysis %s", ErrNotFound, id)
		}
		if err != nil {
			return err
		}
		since := a.CreatedAt.Add(-time.Duration(a.PeriodDays) * 24 * time.Hour)
		rows, err := tx.Query(
			`SELECT t.title, t.body, r.proposed_body
			   FROM refinements r
			   JOIN tasks t ON t.id = r.task_id
			  WHERE t.project_id = ? AND r.state = 'succeeded' AND r.applied_at IS NOT NULL
			    AND r.proposed_body IS NOT NULL AND r.started_at >= ?
			  ORDER BY r.started_at DESC, r.id DESC`, a.ProjectID, formatTime(since))
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		used := 0
		for rows.Next() && len(out.Refinements) < a.MaxRuns {
			var title string
			var current, proposed sql.NullString
			if err := rows.Scan(&title, &current, &proposed); err != nil {
				return err
			}
			ls := labels(proposed.String)
			if len(ls) == 0 {
				continue
			}
			ref := blankFates(title, current.String, ls, labels)
			size := len(title)
			for _, b := range ref.Blanks {
				size += len(b.Label) + len(b.Answer) + 16
			}
			if used+size > model.MaxAnalysisInputBytes && len(out.Refinements) > 0 {
				break
			}
			used += size
			out.Refinements = append(out.Refinements, ref)
			out.Blanks += len(ref.Blanks)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// blankFates decides what became of each proposed blank by looking for it in
// the task's current body. No record of answers is kept, so a deleted task or a
// rewritten body gives "removed" or "open": accepted noise.
func blankFates(title, current string, proposed []string, labels func(string) []string) model.AnalysisRefinement {
	open := map[string]bool{}
	for _, l := range labels(current) {
		open[l] = true
	}
	ref := model.AnalysisRefinement{Title: title}
	for _, l := range proposed {
		b := model.AnalysisBlank{Label: l, Fate: model.BlankRemoved}
		if open[l] {
			b.Fate = model.BlankOpen
		} else if i := strings.Index(current, "**"+l+":**"); i >= 0 {
			rest := current[i+len(l)+5:]
			if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
				rest = rest[:nl]
			}
			b.Fate = model.BlankAnswered
			b.Answer = truncateBytes(strings.TrimSpace(rest), model.MaxAnalysisAnswerBytes)
		}
		ref.Blanks = append(ref.Blanks, b)
	}
	return ref
}

// RefineRejected returns the project's rejected suggestions, newest first,
// while they fit model.MaxRejectedBytes, for the analysis prompt.
func (s *Store) RefineRejected(ctx context.Context, prefix string) ([]model.RejectedSuggestion, error) {
	var out []model.RejectedSuggestion
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT text, reject_reason FROM refine_suggestions WHERE project_id = ? AND status = 'rejected' ORDER BY created_at DESC, id DESC`, p.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		used := 0
		for rows.Next() {
			var r model.RejectedSuggestion
			if err := rows.Scan(&r.Text, &r.Reason); err != nil {
				return err
			}
			if used+len(r.Text)+len(r.Reason) > model.MaxRejectedBytes {
				break
			}
			used += len(r.Text) + len(r.Reason)
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// RefineLearned returns the text of the project's approved suggestions as the
// refine prompt gets them: oldest first, within model.MaxLearnedBytes.
func (s *Store) RefineLearned(ctx context.Context, prefix string) ([]string, error) {
	var out []string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		out, err = approvedLearned(tx, p.ID)
		return err
	})
	return out, err
}
