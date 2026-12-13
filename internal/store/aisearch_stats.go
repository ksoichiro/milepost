package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// AISearchStats sums up the project's recorded AI searches: those created in
// the last days days (0 for no limit), at most the newest limit of them
// (model.AISearchKeep for zero). The records are bounded by
// model.AISearchKeep, so they are read at once and counted here.
func (s *Store) AISearchStats(ctx context.Context, prefix string, days, limit int) (*model.AISearchStats, error) {
	if days < 0 || days > model.MaxAISearchStatsDays {
		return nil, fmt.Errorf("%w: days must be 0 to %d", ErrInvalid, model.MaxAISearchStatsDays)
	}
	if limit <= 0 || limit > model.AISearchKeep {
		limit = model.AISearchKeep
	}
	var out *model.AISearchStats
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		since := ""
		if days > 0 {
			since = formatTime(time.Now().AddDate(0, 0, -days))
		}
		list, err := queryAll(tx, aiSearchSelect+` WHERE a.project_id = ? AND a.created_at >= ?
			ORDER BY a.created_at DESC, a.id DESC LIMIT ?`, scanAISearch, p.ID, since, limit)
		if err != nil {
			return fmt.Errorf("ai search stats: %w", err)
		}
		out = sumAISearches(list)
		for i := range out.JudgedSearches {
			if err := addAISearchMatches(tx, &out.JudgedSearches[i]); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// sumAISearches counts searches given newest first.
func sumAISearches(list []model.AISearch) *model.AISearchStats {
	out := &model.AISearchStats{
		Backends: []model.AISearchCount{}, Conditions: []model.AISearchCondition{},
		JudgedSearches: []model.AISearch{}, Failures: []model.AISearchFailure{},
	}
	out.Searches = len(list)
	if len(list) > 0 {
		newest, oldest := list[0].CreatedAt, list[len(list)-1].CreatedAt
		out.Newest, out.Oldest = &newest, &oldest
	}
	backends := map[string]int{}
	conds := map[string]*model.AISearchCondition{}
	condQueries := map[string]map[string]int{}
	var condOrder []string
	fails := map[string]*model.AISearchFailure{}
	var failOrder []string
	var total float64
	finished := 0
	for _, x := range list {
		switch x.State {
		case model.ScanSucceeded:
			out.Succeeded++
			if x.Judged {
				out.Judged++
				out.JudgedSearches = append(out.JudgedSearches, x)
			} else {
				out.FilterOnly++
			}
		case model.ScanFailed:
			out.Failed++
			f := fails[x.Error]
			if f == nil {
				f = &model.AISearchFailure{Error: x.Error, LastAt: x.CreatedAt}
				fails[x.Error] = f
				failOrder = append(failOrder, x.Error)
			}
			f.Count++
		default:
			out.Running++
		}
		if x.Saved {
			out.Saved++
		}
		if x.SavedFilterID != "" {
			out.FromSavedFilter++
		}
		if x.FinishedAt != nil {
			d := x.FinishedAt.Sub(x.CreatedAt).Seconds()
			total += d
			finished++
			out.LongestSeconds = max(out.LongestSeconds, d)
		}
		backends[x.Backend]++
		c := conds[x.Text]
		if c == nil {
			c = &model.AISearchCondition{Text: x.Text, LastAt: x.CreatedAt}
			conds[x.Text] = c
			condQueries[x.Text] = map[string]int{}
			condOrder = append(condOrder, x.Text)
		}
		c.Count++
		if x.Judged {
			c.Judged++
		}
		c.Saved = c.Saved || x.Saved
		if x.SavedFilterID != "" {
			c.FromSavedFilter++
		}
		if x.Query != "" {
			condQueries[x.Text][x.Query]++
		}
	}
	if finished > 0 {
		out.AverageSeconds = total / float64(finished)
	}
	for name, n := range backends {
		out.Backends = append(out.Backends, model.AISearchCount{Key: name, Count: n})
	}
	sort.Slice(out.Backends, func(i, j int) bool {
		x, y := out.Backends[i], out.Backends[j]
		return x.Count > y.Count || x.Count == y.Count && x.Key < y.Key
	})
	// condOrder and failOrder are newest first, and the stable sorts keep
	// that order among equal counts.
	for _, text := range condOrder {
		c := conds[text]
		c.Queries = sortedByCount(condQueries[text])
		out.Conditions = append(out.Conditions, *c)
	}
	sort.SliceStable(out.Conditions, func(i, j int) bool { return out.Conditions[i].Count > out.Conditions[j].Count })
	for _, e := range failOrder {
		out.Failures = append(out.Failures, *fails[e])
	}
	sort.SliceStable(out.Failures, func(i, j int) bool { return out.Failures[i].Count > out.Failures[j].Count })
	return out
}

// sortedByCount returns the keys, most counted first, then by name.
func sortedByCount(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		return m[out[i]] > m[out[j]] || m[out[i]] == m[out[j]] && out[i] < out[j]
	})
	return out
}
