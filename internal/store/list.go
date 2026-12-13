package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/query"
)

const (
	defaultListLimit = 100
	maxListLimit     = 500
)

// parseFilter parses a filter string and checks the values the parser leaves
// alone. Every failure is ErrInvalid; a syntax error also wraps *query.ParseError.
func parseFilter(q string) (query.Filter, error) {
	f, err := query.Parse(q)
	if err != nil {
		return query.Filter{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	for _, t := range f.Parent {
		if _, err := model.ParseDisplayID(t.Value); err != nil {
			return query.Filter{}, fmt.Errorf("%w: parent: %v", ErrInvalid, err)
		}
	}
	for i, t := range f.PR {
		v, err := normalizePRFilterValue(t.Value)
		if err != nil {
			return query.Filter{}, err
		}
		f.PR[i].Value = v
	}
	return f, nil
}

// normalizePRFilterValue turns a pr: value ("33", "#33" or a pull request URL)
// into digits or a normalized URL. A URL always contains non-digits, so the
// two forms cannot collide.
func normalizePRFilterValue(v string) (string, error) {
	if n, ok := strings.CutPrefix(v, "#"); ok {
		v = n
	}
	if v != "" && strings.Trim(v, "0123456789") == "" {
		if n, err := strconv.ParseInt(v, 10, 64); err != nil || n <= 0 {
			return "", fmt.Errorf("%w: pr: %q is not a pull request number", ErrInvalid, v)
		}
		return strings.TrimLeft(v, "0"), nil
	}
	u, _, err := NormalizePRURL(v)
	if err != nil {
		return "", fmt.Errorf("pr: %w", err)
	}
	return u, nil
}

// buildWhere turns a filter into a SQL condition over the taskFrom aliases and
// its positional args. withIDs and withText say whether the display-ID and
// free-text parts take part; search handles those two itself.
// Positive terms of a key form one OR group, each negated term excludes on its own.
// Outer-joined columns can be NULL, so predicates are wrapped in COALESCE and a
// negation keeps rows where the column is unset.
func buildWhere(f query.Filter, withIDs, withText bool) (string, []any) {
	var conds []string
	var args []any
	addBy := func(terms []query.Term, exprFor func(string) string, arg func(string) any) {
		var posConds []string
		var posArgs []any
		for _, t := range terms {
			expr := exprFor(t.Value)
			if t.Negated {
				conds = append(conds, "NOT COALESCE(("+expr+"), 0)")
				args = append(args, arg(t.Value))
			} else {
				posConds = append(posConds, "COALESCE(("+expr+"), 0)")
				posArgs = append(posArgs, arg(t.Value))
			}
		}
		if len(posConds) > 0 {
			conds = append(conds, "("+strings.Join(posConds, " OR ")+")")
			args = append(args, posArgs...)
		}
	}
	add := func(terms []query.Term, expr string, arg func(string) any) {
		addBy(terms, func(string) string { return expr }, arg)
	}
	same := func(v string) any { return v }
	upper := func(v string) any { return strings.ToUpper(v) }
	lower := func(v string) any { return strings.ToLower(v) }
	add(f.Project, "p.prefix = ?", upper)
	add(f.Status, "lower(st.name) = lower(?)", same)
	add(f.Category, "st.category = ?", lower)
	add(f.Type, "lower(ty.name) = lower(?)", same)
	add(f.Priority, "t.priority = ?", upper)
	add(f.Milestone, "lower(m.name) = lower(?)", same)
	add(f.Label, "t.id IN (SELECT tl.task_id FROM task_labels tl JOIN labels l ON l.id = tl.label_id WHERE lower(l.name) = lower(?))", same)
	// The parent is named by its current ID or by an old one it kept as an
	// alias when it moved between projects. One placeholder per term, so the
	// two are unioned instead of OR-ed.
	add(f.Parent, `t.parent_id IN (SELECT id FROM (
		SELECT x.id, xp.prefix || '-' || x.number AS did FROM tasks x JOIN projects xp ON xp.id = x.project_id
		UNION ALL SELECT a.task_id, ap.prefix || '-' || a.number FROM task_aliases a JOIN projects ap ON ap.id = a.project_id)
		WHERE did = ?)`, upper)
	// normalizePRFilterValue yields digits or a URL, so each term can use its
	// own index (number or url) instead of a combined predicate that cannot.
	addBy(f.PR, func(v string) string {
		if strings.HasPrefix(v, "http") {
			return "t.id IN (SELECT task_id FROM pull_requests WHERE url = ?)"
		}
		return "t.id IN (SELECT task_id FROM pull_requests WHERE number = ?)"
	}, func(v string) any {
		if strings.HasPrefix(v, "http") {
			return v
		}
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	})
	add(f.Branch, "t.id IN (SELECT task_id FROM pull_requests WHERE branch = ?)", same)
	if f.Blocked != nil {
		// A prerequisite that is done or canceled no longer blocks.
		c := `EXISTS (SELECT 1 FROM relations br JOIN tasks bt ON bt.id = br.task_a_id
			JOIN statuses bs ON bs.id = bt.status_id
			WHERE br.kind = 'blocks' AND br.task_b_id = t.id AND bs.category NOT IN ('done', 'canceled'))`
		if !*f.Blocked {
			c = "NOT " + c
		}
		conds = append(conds, c)
	}
	if f.Open != nil {
		if *f.Open {
			conds = append(conds, "st.category NOT IN ('done', 'canceled')")
		} else {
			conds = append(conds, "st.category IN ('done', 'canceled')")
		}
	}
	if withIDs && len(f.IDs) > 0 {
		var ors []string
		for _, id := range f.IDs {
			// A task that moved to another project is found by its old ID too.
			ors = append(ors, `(p.prefix = ? AND t.number = ?) OR t.id IN (SELECT a.task_id FROM task_aliases a
				JOIN projects ap ON ap.id = a.project_id WHERE ap.prefix = ? AND a.number = ?)`)
			args = append(args, id.Prefix, id.Number, id.Prefix, id.Number)
		}
		conds = append(conds, "("+strings.Join(ors, " OR ")+")")
	}
	if withIDs && len(f.PRRefs) > 0 {
		// Bare "#<n>" and URL tokens select by pull request like pr: does. A
		// ref that does not normalize matches nothing instead of being dropped,
		// which would widen the result to every task.
		var ors []string
		for _, ref := range f.PRRefs {
			if n, ok := strings.CutPrefix(ref, "#"); ok {
				if num, err := strconv.ParseInt(n, 10, 64); err == nil {
					ors = append(ors, "t.id IN (SELECT task_id FROM pull_requests WHERE number = ?)")
					args = append(args, num)
					continue
				}
			} else if u, _, err := NormalizePRURL(ref); err == nil {
				ors = append(ors, "t.id IN (SELECT task_id FROM pull_requests WHERE url = ?)")
				args = append(args, u)
				continue
			}
			ors = append(ors, "0")
		}
		conds = append(conds, "("+strings.Join(ors, " OR ")+")")
	}
	if withText && f.Text != "" {
		c, a := textCond(f.Text)
		conds = append(conds, c)
		args = append(args, a...)
	}
	// Schedule templates are not work items, so no listing or search shows them.
	conds = append(conds, scheduleTemplateCond)
	return strings.Join(conds, " AND "), args
}

// textCond builds the condition of the free-text part. Every whitespace
// separated term must match, either as an FTS5 token or as a substring of the
// title, body or comments (so a fragment of a Japanese sentence or a word
// middle matches too). A term made only of digits also matches the tasks whose
// number starts with it, so "19" finds MOD-19 and MOD-190 without the prefix.
func textCond(text string) (string, []any) {
	var conds []string
	var args []any
	for _, w := range strings.Fields(text) {
		parts := []string{
			"t.id IN (SELECT task_id FROM tasks_fts WHERE tasks_fts MATCH ?)",
			`t.id IN (SELECT task_id FROM tasks_fts WHERE title LIKE ? ESCAPE '\' OR body LIKE ? ESCAPE '\' OR comments LIKE ? ESCAPE '\')`,
		}
		like := "%" + likeEscape(w) + "%"
		args = append(args, ftsMatch(w), like, like, like)
		if isDigits(w) {
			parts = append(parts, `CAST(t.number AS TEXT) LIKE ? ESCAPE '\'`)
			args = append(args, w+"%")
		}
		conds = append(conds, "("+strings.Join(parts, " OR ")+")")
	}
	return strings.Join(conds, " AND "), args
}

// likeEscape escapes the LIKE wildcards of s for use with ESCAPE '\'.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

func isDigits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// ftsMatch quotes every whitespace-separated term so that characters such as
// '-', ':' or '"' reach FTS5 as plain text instead of query syntax. The terms
// are implicitly AND-ed.
func ftsMatch(text string) string {
	words := strings.Fields(text)
	for i, w := range words {
		words[i] = `"` + strings.ReplaceAll(w, `"`, `""`) + `"`
	}
	return strings.Join(words, " ")
}

type listCursor struct {
	Offset int `json:"o"`
}

func decodeCursor(c string) (int, error) {
	if c == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return 0, fmt.Errorf("%w: malformed cursor", ErrInvalid)
	}
	var lc listCursor
	if err := json.Unmarshal(b, &lc); err != nil || lc.Offset < 0 {
		return 0, fmt.Errorf("%w: malformed cursor", ErrInvalid)
	}
	return lc.Offset, nil
}

func encodeCursor(offset int) string {
	b, _ := json.Marshal(listCursor{Offset: offset})
	return base64.RawURLEncoding.EncodeToString(b)
}

// orderBy maps a sort key to an ORDER BY body. The trailing t.id keeps paging stable.
func orderBy(sortKey string) (string, error) {
	switch sortKey {
	case "", "rank":
		return "t.rank, p.prefix, t.number", nil
	case "priority":
		return "CASE WHEN t.priority = '' THEN 1 ELSE 0 END, t.priority, t.rank, p.prefix, t.number", nil
	case "updated":
		return "t.updated_at DESC, t.id DESC", nil
	case "created":
		return "t.created_at DESC, t.id DESC", nil
	}
	return "", fmt.Errorf("%w: unknown sort %q", ErrInvalid, sortKey)
}

// ListTasks returns one page of tasks matching opts.Query. Without any
// category or open term, finished tasks are hidden.
func (s *Store) ListTasks(ctx context.Context, opts model.ListOptions) (*model.Page[model.Task], error) {
	order, err := orderBy(opts.Sort)
	if err != nil {
		return nil, err
	}
	limit := opts.Limit
	switch {
	case limit < 0:
		return nil, fmt.Errorf("%w: limit must not be negative", ErrInvalid)
	case limit == 0:
		limit = defaultListLimit
	case limit > maxListLimit:
		limit = maxListLimit
	}
	offset, err := decodeCursor(opts.Cursor)
	if err != nil {
		return nil, err
	}
	f, err := parseFilter(opts.Query)
	if err != nil {
		return nil, err
	}
	if !f.SuppressesDefaultOpen() {
		open := true
		f.Open = &open
	}
	where, args := buildWhere(f, true, true)
	args = append(args, limit+1, offset)

	page := &model.Page[model.Task]{Items: []model.Task{}}
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(taskSelect+` WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, args...)
		if err != nil {
			return fmt.Errorf("list tasks: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			t, err := scanTask(rows)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, *t)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(page.Items) > limit {
			page.Items = page.Items[:limit]
			page.NextCursor = encodeCursor(offset + limit)
		}
		ids := make([]string, len(page.Items))
		for i, t := range page.Items {
			ids[i] = t.ID
		}
		badges, err := loadPRBadges(tx, ids)
		if err != nil {
			return fmt.Errorf("load pull request badges: %w", err)
		}
		labels, err := loadTaskLabels(tx, ids)
		if err != nil {
			return fmt.Errorf("load labels: %w", err)
		}
		for i := range page.Items {
			page.Items[i].Labels = labels[page.Items[i].ID]
			if page.Items[i].Labels == nil {
				page.Items[i].Labels = []model.TaskLabel{}
			}
			page.Items[i].PRBadges = badges[page.Items[i].ID]
			if page.Items[i].PRBadges == nil {
				page.Items[i].PRBadges = []model.PRBadge{}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return page, nil
}
