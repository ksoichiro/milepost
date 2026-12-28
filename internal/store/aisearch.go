package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const aiSearchSelect = `SELECT a.id, p.prefix, a.actor, a.backend, a.text, a.query, a.judged, a.remainder,
	a.compared, a.state, a.error, COALESCE(a.saved_filter_id, ''), a.saved, a.created_at, a.finished_at
	FROM ai_searches a JOIN projects p ON p.id = a.project_id`

func scanAISearch(r rowScanner) (*model.AISearch, error) {
	var x model.AISearch
	var created string
	var finished sql.NullString
	if err := r.Scan(&x.ID, &x.Project, &x.Actor, &x.Backend, &x.Text, &x.Query, &x.Judged, &x.Remainder,
		&x.Compared, &x.State, &x.Error, &x.SavedFilterID, &x.Saved, &created, &finished); err != nil {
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
	x.Matches = []model.AISearchMatch{}
	return &x, nil
}

func aiSearchByID(tx *sql.Tx, id string) (*model.AISearch, error) {
	x, err := scanAISearch(tx.QueryRow(aiSearchSelect+` WHERE a.id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "ai search "+id)
	}
	if err := addAISearchMatches(tx, x); err != nil {
		return nil, err
	}
	return x, nil
}

func addAISearchMatches(tx *sql.Tx, x *model.AISearch) error {
	rows, err := tx.Query(`SELECT t.id, p.prefix, t.number, t.title, m.reason
		FROM ai_search_matches m JOIN tasks t ON t.id = m.task_id JOIN projects p ON p.id = t.project_id
		WHERE m.search_id = ? ORDER BY m.position`, x.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var m model.AISearchMatch
		var prefix string
		var number int64
		if err := rows.Scan(&m.TaskID, &prefix, &number, &m.Title, &m.Reason); err != nil {
			return err
		}
		m.DisplayID = model.DisplayID{Prefix: prefix, Number: number}.String()
		x.Matches = append(x.Matches, m)
	}
	return rows.Err()
}

// CreateAISearch records a running AI search of the project and deletes the
// searches beyond the newest model.AISearchKeep. savedFilterID may be empty;
// an unknown one is ErrNotFound.
func (s *Store) CreateAISearch(ctx context.Context, actor, prefix, text, backend, savedFilterID string) (*model.AISearch, error) {
	text, err := model.NormalizeAISearchText(text)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	var out *model.AISearch
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		var filter any
		if savedFilterID != "" {
			if _, err := savedFilterByID(tx, savedFilterID); err != nil {
				return err
			}
			filter = savedFilterID
		}
		id := ulid.Make().String()
		if _, err := tx.Exec(`INSERT INTO ai_searches (id, project_id, actor, backend, text, state, saved_filter_id, created_at)
			VALUES (?, ?, ?, ?, ?, 'running', ?, ?)`, id, p.ID, actor, backend, text, filter, nowString()); err != nil {
			return fmt.Errorf("insert ai search: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM ai_searches WHERE id NOT IN
			(SELECT id FROM ai_searches ORDER BY created_at DESC, id DESC LIMIT ?)`, model.AISearchKeep); err != nil {
			return fmt.Errorf("prune ai searches: %w", err)
		}
		out, err = aiSearchByID(tx, id)
		return err
	})
	return out, err
}

// AISearch returns one search with its matches.
func (s *Store) AISearch(ctx context.Context, id string) (*model.AISearch, error) {
	var out *model.AISearch
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = aiSearchByID(tx, id)
		return err
	})
	return out, err
}

// ListAISearches returns the newest searches of the project, without their
// matches. limit is clamped to 1..200, with 50 for zero.
func (s *Store) ListAISearches(ctx context.Context, prefix string, limit int) ([]model.AISearch, error) {
	switch {
	case limit <= 0:
		limit = 50
	case limit > 200:
		limit = 200
	}
	out := []model.AISearch{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		list, err := queryAll(tx, aiSearchSelect+` WHERE a.project_id = ? ORDER BY a.created_at DESC, a.id DESC LIMIT ?`,
			scanAISearch, p.ID, limit)
		if err != nil {
			return fmt.Errorf("list ai searches: %w", err)
		}
		if list != nil {
			out = list
		}
		return nil
	})
	return out, err
}

// AISearchMatchDraft is a match as the AI returned it. ID is a display ID.
type AISearchMatchDraft struct {
	ID, Reason string
}

// AISearchResult is the outcome of a finished search.
type AISearchResult struct {
	Query     string
	Judged    bool
	Remainder string
	Compared  int
	// Candidates are the display IDs the judge step was shown. Matches naming
	// any other task are dropped.
	Candidates []string
	Matches    []AISearchMatchDraft
}

// FinishAISearch marks a running search succeeded and stores its matches:
// repeated ones and those outside the candidates are dropped, and at most
// model.AISearchMatches are kept. A finished search is ErrConflict.
func (s *Store) FinishAISearch(ctx context.Context, id string, res AISearchResult) (*model.AISearch, error) {
	var out *model.AISearch
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var state string
		if err := tx.QueryRow(`SELECT state FROM ai_searches WHERE id = ?`, id).Scan(&state); err != nil {
			return notFoundIfNoRows(err, "ai search "+id)
		}
		if state != model.ScanRunning {
			return fmt.Errorf("%w: ai search %s is %s", ErrConflict, id, state)
		}
		allowed := map[string]bool{}
		for _, c := range res.Candidates {
			allowed[strings.ToUpper(c)] = true
		}
		seen := map[string]bool{}
		pos := 0
		for _, m := range res.Matches {
			if pos >= model.MaxAISearchMatches {
				break
			}
			key := strings.ToUpper(strings.TrimSpace(m.ID))
			if !allowed[key] || seen[key] {
				continue
			}
			did, err := model.ParseDisplayID(key)
			if err != nil {
				continue
			}
			t, err := taskByDisplayID(tx, did)
			if err != nil {
				continue
			}
			seen[key] = true
			if _, err := tx.Exec(`INSERT INTO ai_search_matches (search_id, position, task_id, reason) VALUES (?, ?, ?, ?)`,
				id, pos, t.ID, truncateBytes(strings.TrimSpace(m.Reason), model.MaxCandidateReason)); err != nil {
				return fmt.Errorf("insert ai search match: %w", err)
			}
			pos++
		}
		if _, err := tx.Exec(`UPDATE ai_searches SET state = 'succeeded', query = ?, judged = ?, remainder = ?,
			compared = ?, finished_at = ? WHERE id = ?`,
			strings.TrimSpace(res.Query), res.Judged, truncateBytes(strings.TrimSpace(res.Remainder), model.MaxAISearchRemainder),
			res.Compared, nowString(), id); err != nil {
			return err
		}
		var err error
		out, err = aiSearchByID(tx, id)
		return err
	})
	return out, err
}

// FailAISearch marks a running search failed. A finished one is ErrConflict.
func (s *Store) FailAISearch(ctx context.Context, id, msg string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE ai_searches SET state = 'failed', error = ?, finished_at = ? WHERE id = ? AND state = 'running'`,
			truncateBytes(msg, 2000), nowString(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var one int
			if err := tx.QueryRow(`SELECT 1 FROM ai_searches WHERE id = ?`, id).Scan(&one); err != nil {
				return fmt.Errorf("%w: ai search %s", ErrNotFound, id)
			}
			return fmt.Errorf("%w: ai search %s is not running", ErrConflict, id)
		}
		return nil
	})
}

// InterruptAISearches fails every search still running, as at server start
// where the runs died with the previous server. It returns how many.
func (s *Store) InterruptAISearches(ctx context.Context) (int, error) {
	n := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE ai_searches SET state = 'failed', error = 'interrupted by a restart', finished_at = ? WHERE state = 'running' AND `+noRunnerWork(model.RunnerWorkSearch, "ai_searches.id"), nowString())
		if err != nil {
			return err
		}
		c, _ := res.RowsAffected()
		n = int(c)
		return nil
	})
	return n, err
}

// AISearchVocabulary returns the names the filter keys accept in the project.
func (s *Store) AISearchVocabulary(ctx context.Context, prefix string) (*model.AISearchVocabulary, error) {
	out := &model.AISearchVocabulary{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		names := func(q string) ([]string, error) {
			rows, err := tx.Query(q, p.ID)
			if err != nil {
				return nil, err
			}
			defer func() { _ = rows.Close() }()
			var list []string
			for rows.Next() {
				var n string
				if err := rows.Scan(&n); err != nil {
					return nil, err
				}
				list = append(list, n)
			}
			return list, rows.Err()
		}
		if out.Statuses, err = names(`SELECT name || ' (' || category || ')' FROM statuses WHERE project_id = ? ORDER BY rank, name`); err != nil {
			return fmt.Errorf("vocabulary statuses: %w", err)
		}
		if out.Types, err = names(`SELECT name FROM task_types WHERE project_id = ? ORDER BY lower(name)`); err != nil {
			return fmt.Errorf("vocabulary types: %w", err)
		}
		if out.Labels, err = names(`SELECT name FROM labels WHERE project_id = ? ORDER BY lower(name)`); err != nil {
			return fmt.Errorf("vocabulary labels: %w", err)
		}
		if out.Milestones, err = names(`SELECT name FROM milestones WHERE project_id = ? ORDER BY rank`); err != nil {
			return fmt.Errorf("vocabulary milestones: %w", err)
		}
		return nil
	})
	return out, err
}

// CheckAISearchQuery reports whether the task list accepts the query in the
// project: the error the list would answer, or nil.
func (s *Store) CheckAISearchQuery(ctx context.Context, prefix, query string) error {
	_, err := s.ListTasks(ctx, model.ListOptions{Query: "project:" + prefix + " " + query, Limit: 1})
	return err
}

// AISearchCandidates returns the tasks the judge step reads: those the task
// list shows for the query in the project (open ones unless the query says
// otherwise), at most model.AISearchCandidates, most recently updated first,
// each cut down so that all of them fit the relation scan's budget.
func (s *Store) AISearchCandidates(ctx context.Context, prefix, query string) ([]model.ScanTask, error) {
	page, err := s.ListTasks(ctx, model.ListOptions{
		Query: "project:" + prefix + " " + query, Sort: "updated", Limit: model.MaxAISearchCandidates,
	})
	if err != nil {
		return nil, err
	}
	out := []model.ScanTask{}
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		comments := map[string][]string{}
		for _, t := range page.Items {
			cs, err := scanTaskComments(tx, t.ID)
			if err != nil {
				return err
			}
			comments[t.ID] = cs
		}
		fill := func(t model.Task, d scanDetail) model.ScanTask {
			st := model.ScanTask{DisplayID: t.DisplayID, Title: t.Title, Status: t.StatusName, Category: string(t.StatusCategory)}
			if t.Body != nil {
				st.Body = truncateBytes(strings.TrimSpace(*t.Body), d.body)
			}
			if t.Priority != nil {
				st.Priority = string(*t.Priority)
			}
			for _, l := range t.Labels {
				st.Labels = append(st.Labels, l.Name)
			}
			if d.comments > 0 {
				for _, c := range comments[t.ID] {
					st.Comments = append(st.Comments, truncateBytes(strings.TrimSpace(c), d.comment))
				}
			}
			return st
		}
		for _, d := range scanDetails {
			list := make([]model.ScanTask, 0, len(page.Items))
			total := 0
			for _, t := range page.Items {
				st := fill(t, d)
				if total += scanTaskSize(st); total > scanBudget {
					break
				}
				list = append(list, st)
			}
			out = list
			if len(list) == len(page.Items) {
				break
			}
		}
		return nil
	})
	return out, err
}

// scanTaskComments returns the newest comments of a task that a person or an
// agent wrote, leaving out milepost's own (refine proposals, auto start notes).
func scanTaskComments(tx *sql.Tx, taskID string) ([]string, error) {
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

func scanTaskSize(t model.ScanTask) int {
	n := len(t.DisplayID) + len(t.Title) + len(t.Body) + len(t.Status) + len(t.Category) + len(t.Priority) + 24
	for _, l := range t.Labels {
		n += len(l) + 2
	}
	for _, c := range t.Comments {
		n += len(c) + 4
	}
	return n
}
