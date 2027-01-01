package store

import (
	"strings"
	"testing"
)

// Releasing runs under the write lock after every read job, on a table that
// keeps a week of rows, so it must not read all of them.
func TestReleasingRunnerJobsUsesTheKeyIndex(t *testing.T) {
	query, _ := releasableRunnerJobsQuery("read/01ABC/")
	plan := queryPlan(t, newTestStore(t), query)
	if !strings.Contains(plan, "USING INDEX") || !strings.Contains(plan, "key>? AND key<?") {
		t.Errorf("plan = %q, want a range search on the key index", plan)
	}
}
