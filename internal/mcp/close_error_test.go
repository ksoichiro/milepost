package mcp

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/client"
)

func TestExplainCloseConflict(t *testing.T) {
	turn := &client.APIError{Status: 409, Title: "Conflict", Detail: "conflict: MOD-1 has an agent turn in progress. Closing the task stops the session and removes its worktree, so confirm with stop_sessions"}
	got := explainCloseConflict(fmt.Errorf("update: %w", turn))
	msg := got.Error()
	if !strings.Contains(msg, "409") || !strings.Contains(msg, "Merge and finish") || !strings.Contains(msg, "must not retry") {
		t.Errorf("message = %q", msg)
	}
	if strings.Contains(msg, "confirm with stop_sessions") {
		t.Errorf("message still points at stop_sessions: %q", msg)
	}

	other := &client.APIError{Status: 409, Title: "Conflict", Detail: "stale update"}
	if got := explainCloseConflict(other); got != error(other) {
		t.Errorf("unrelated 409 was changed: %v", got)
	}
	plain := errors.New("boom")
	if got := explainCloseConflict(plain); got != plain {
		t.Errorf("plain error was changed: %v", got)
	}
	if explainCloseConflict(nil) != nil {
		t.Error("nil must stay nil")
	}
}
