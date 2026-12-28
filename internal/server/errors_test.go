package server

import (
	"errors"
	"fmt"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/query"
	"github.com/ksoichiro/milepost/internal/store"
)

func TestMapErrDropsSentinelPrefix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		err    error
		status int
		detail string
	}{
		{"invalid", fmt.Errorf("%w: project name is required", store.ErrInvalid), 422, "project name is required"},
		{"not found", fmt.Errorf("%w: task FUDA-1", store.ErrNotFound), 404, "task FUDA-1"},
		{"forbidden", fmt.Errorf("%w: written by someone else", store.ErrForbidden), 403, "written by someone else"},
		{"conflict", fmt.Errorf("%w: stale update", store.ErrConflict), 409, "stale update"},
		{"unavailable", fmt.Errorf("%w: Runner studio is offline", store.ErrUnavailable), 503, "Runner studio is offline"},
		{"parse error", fmt.Errorf("%w: %w", store.ErrInvalid, &query.ParseError{Token: "bogus:x"}), 400, "invalid filter token: bogus:x"},
		{"bare sentinel", store.ErrInvalid, 422, "invalid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var se huma.StatusError
			if !errors.As(mapErr(c.err), &se) {
				t.Fatalf("mapErr(%v) is not a StatusError", c.err)
			}
			if se.GetStatus() != c.status || se.Error() != c.detail {
				t.Errorf("got %d %q, want %d %q", se.GetStatus(), se.Error(), c.status, c.detail)
			}
		})
	}
}
