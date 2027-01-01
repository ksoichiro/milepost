package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	defaultSearchLimit = 50
	maxSearchLimit     = 200
)

// upsertFTS recomputes the tasks_fts row of a task from its title, summary,
// body and comment bodies. The summary is indexed ahead of the body, so the
// index needs no migration and a title hit's snippet stays the title alone. It is done in application code, not triggers, because the
// comments column aggregates several rows.
func upsertFTS(tx *sql.Tx, taskID string) error {
	if err := deleteFTS(tx, taskID); err != nil {
		return err
	}
	return insertFTS(tx, taskID)
}

// insertFTS adds the tasks_fts row of a task that has none yet. An import calls
// it directly, since it writes into an empty database.
func insertFTS(tx *sql.Tx, taskID string) error {
	// The mapping row comes first, since it assigns the rowid.
	if _, err := tx.Exec(`INSERT INTO task_fts_rows (task_id) SELECT id FROM tasks WHERE id = ?`, taskID); err != nil {
		return fmt.Errorf("map search index row: %w", err)
	}
	_, err := tx.Exec(
		`INSERT INTO tasks_fts (rowid, task_id, title, body, comments)
		 SELECT r.fts_rowid, t.id, t.title, CASE WHEN t.summary = '' THEN t.body ELSE t.summary || char(10) || COALESCE(t.body, '') END,
		        COALESCE((SELECT group_concat(body, char(10))
		                    FROM (SELECT body FROM comments WHERE task_id = t.id ORDER BY created_at, id)), '')
		   FROM tasks t JOIN task_fts_rows r ON r.task_id = t.id WHERE t.id = ?`, taskID)
	if err != nil {
		return fmt.Errorf("update search index: %w", err)
	}
	return nil
}

// deleteFTSQuery goes through task_fts_rows because a condition on
// tasks_fts.task_id reads the whole index.
const deleteFTSQuery = `DELETE FROM tasks_fts WHERE rowid = (SELECT fts_rowid FROM task_fts_rows WHERE task_id = ?)`

// deleteFTS removes the tasks_fts row of a task and its mapping.
func deleteFTS(tx *sql.Tx, taskID string) error {
	if _, err := tx.Exec(deleteFTSQuery, taskID); err != nil {
		return fmt.Errorf("delete search index row: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM task_fts_rows WHERE task_id = ?`, taskID); err != nil {
		return fmt.Errorf("delete search index mapping: %w", err)
	}
	return nil
}

// snippetScanner appends the snippet column to the columns scanTask reads.
type snippetScanner struct {
	rows    *sql.Rows
	snippet string
}

func (s *snippetScanner) Scan(dest ...any) error {
	return s.rows.Scan(append(dest, &s.snippet)...)
}

// SearchTasks parses q with the filter language and returns exact display-ID
// matches first, then full-text matches ordered by bm25. Finished tasks are
// included unless the query filters them out.
func (s *Store) SearchTasks(ctx context.Context, q string, limit int) ([]model.SearchHit, error) {
	switch {
	case limit < 0:
		return nil, fmt.Errorf("%w: limit must not be negative", ErrInvalid)
	case limit == 0:
		limit = defaultSearchLimit
	case limit > maxSearchLimit:
		limit = maxSearchLimit
	}
	f, err := parseFilter(q)
	if err != nil {
		return nil, err
	}
	where, args := buildWhere(f, false, false)
	hits := []model.SearchHit{}
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		seen := map[string]bool{}
		if len(f.IDs) > 0 {
			// The PR refs are staged separately below, so keep them out of the ID lookup.
			idFilter := f
			idFilter.PRRefs = nil
			idWhere, idArgs := buildWhere(idFilter, true, false)
			rows, err := tx.Query(taskSelect+` WHERE `+idWhere+` ORDER BY p.prefix, t.number LIMIT ?`, append(idArgs, limit)...)
			if err != nil {
				return fmt.Errorf("search by id: %w", err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				t, err := scanTask(rows)
				if err != nil {
					return err
				}
				seen[t.ID] = true
				hits = append(hits, model.SearchHit{Task: *t})
			}
			if err := rows.Err(); err != nil {
				return err
			}
		}
		// Pull request and branch stages come between the display ID and
		// full-text stages: an exact reference beats a fuzzy match.
		stage := func(cond string, condArgs []any) error {
			rows, err := tx.Query(taskSelect+` WHERE (`+where+`) AND (`+cond+`) ORDER BY p.prefix, t.number LIMIT ?`,
				append(append(append([]any{}, args...), condArgs...), limit+len(seen))...)
			if err != nil {
				return fmt.Errorf("search stage: %w", err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() && len(hits) < limit {
				t, err := scanTask(rows)
				if err != nil {
					return err
				}
				if seen[t.ID] {
					continue
				}
				seen[t.ID] = true
				hits = append(hits, model.SearchHit{Task: *t})
			}
			return rows.Err()
		}
		var prConds []string
		var prArgs []any
		for _, ref := range f.PRRefs {
			// A token that does not normalize simply matches nothing.
			if n, ok := strings.CutPrefix(ref, "#"); ok {
				num, err := strconv.ParseInt(n, 10, 64)
				if err == nil {
					prConds = append(prConds, "t.id IN (SELECT task_id FROM pull_requests WHERE number = ?)")
					prArgs = append(prArgs, num)
				}
			} else if u, _, err := NormalizePRURL(ref); err == nil {
				prConds = append(prConds, "t.id IN (SELECT task_id FROM pull_requests WHERE url = ?)")
				prArgs = append(prArgs, u)
			}
		}
		if len(prConds) > 0 {
			if err := stage(strings.Join(prConds, " OR "), prArgs); err != nil {
				return err
			}
		}
		for _, w := range f.Words {
			if err := stage("t.id IN (SELECT task_id FROM pull_requests WHERE branch = ?)", []any{w}); err != nil {
				return err
			}
		}
		textC, textArgs := textCond(f.Text)
		// A digits-only term that is the start of a task number comes right
		// after the exact references: the owner types "198" to find FUDA-198.
		var numConds []string
		var numArgs []any
		for _, w := range strings.Fields(f.Text) {
			if isDigits(w) {
				numConds = append(numConds, `CAST(t.number AS TEXT) LIKE ? ESCAPE '\'`)
				numArgs = append(numArgs, w+"%")
			}
		}
		if len(numConds) > 0 {
			if err := stage("("+strings.Join(numConds, " OR ")+") AND "+textC, append(numArgs, textArgs...)); err != nil {
				return err
			}
		}
		if f.Text == "" {
			if len(f.IDs) == 0 && len(f.PRRefs) == 0 {
				return searchByFilterOnly(tx, where, args, limit, &hits)
			}
			return nil
		}
		rows, err := tx.Query(
			`SELECT `+taskCols+`, snippet(tasks_fts, -1, char(2), char(3), '…', 12)`+taskFrom+
				` JOIN tasks_fts ON tasks_fts.task_id = t.id
				 WHERE tasks_fts MATCH ? AND `+where+`
				 ORDER BY bm25(tasks_fts), t.id LIMIT ?`,
			append(append([]any{ftsMatch(f.Text)}, args...), limit+len(seen))...)
		if err != nil {
			return fmt.Errorf("search: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() && len(hits) < limit {
			sc := &snippetScanner{rows: rows}
			t, err := scanTask(sc)
			if err != nil {
				return err
			}
			if seen[t.ID] {
				continue
			}
			seen[t.ID] = true
			hits = append(hits, model.SearchHit{Task: *t, Snippet: sc.snippet})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		// Substring matches that FTS5 tokens cannot express come last, without
		// a snippet.
		if len(hits) < limit {
			return stage(textC, textArgs)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return hits, nil
}

// searchByFilterOnly handles a query that has filters but neither text nor IDs.
func searchByFilterOnly(tx *sql.Tx, where string, args []any, limit int, hits *[]model.SearchHit) error {
	rows, err := tx.Query(taskSelect+` WHERE `+where+` ORDER BY t.rank, p.prefix, t.number LIMIT ?`, append(args, limit)...)
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return err
		}
		*hits = append(*hits, model.SearchHit{Task: *t})
	}
	return rows.Err()
}
