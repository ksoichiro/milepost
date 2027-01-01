package store

import (
	"strings"
	"testing"
)

// queryPlan returns EXPLAIN QUERY PLAN of query, one step a line. The
// parameters stay unbound, which does not change the plan.
func queryPlan(t *testing.T, s *Store, query string) string {
	t.Helper()
	args := make([]any, strings.Count(query, "?"))
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var steps []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(steps, "\n")
}

// These queries run over the events of many sessions. Without their index they
// read the payloads, which are most of the database.
func TestAgentEventQueriesUseIndexes(t *testing.T) {
	s := newTestStore(t)
	for name, tc := range map[string]struct{ query, index string }{
		"rejected rate limit": {rateLimitRejectedQuery, "idx_agent_events_rate_limit"},
		"chat activity":       {"SELECT " + chatActiveAt + " FROM agent_sessions a", "COVERING INDEX idx_agent_events_session_created"},
	} {
		if plan := queryPlan(t, s, tc.query); !strings.Contains(plan, tc.index) {
			t.Errorf("%s: plan does not use %s:\n%s", name, tc.index, plan)
		}
	}
}
