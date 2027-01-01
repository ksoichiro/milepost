package server

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/query"
	"github.com/ksoichiro/milepost/internal/store"
)

// detail returns err's message without the "invalid: " style prefix that
// wrapping a store sentinel adds. The web UI shows the detail as is, and
// the status code already says what kind of error it is.
func detail(err, sentinel error) string {
	return strings.TrimPrefix(err.Error(), sentinel.Error()+": ")
}

// mapErr converts a store or query error into an RFC 9457 problem response.
func mapErr(err error) error {
	var pe *query.ParseError
	switch {
	case err == nil:
		return nil
	// ParseError is checked before ErrInvalid because filter errors may wrap both.
	case errors.As(err, &pe):
		return huma.Error400BadRequest(detail(err, store.ErrInvalid))
	case errors.Is(err, store.ErrForbidden):
		return huma.Error403Forbidden(detail(err, store.ErrForbidden))
	case errors.Is(err, store.ErrNotFound):
		return huma.Error404NotFound(detail(err, store.ErrNotFound))
	case errors.Is(err, store.ErrConflict):
		return huma.Error409Conflict(detail(err, store.ErrConflict))
	case errors.Is(err, store.ErrInvalid):
		return huma.Error422UnprocessableEntity(detail(err, store.ErrInvalid))
	case errors.Is(err, store.ErrUnavailable):
		return huma.Error503ServiceUnavailable(detail(err, store.ErrUnavailable))
	default:
		slog.Error("internal error", "err", err)
		return huma.Error500InternalServerError("internal server error")
	}
}

// problemOf returns the status and the reason of an error that mapErr or huma
// made.
func problemOf(err error) (int, string) {
	var em *huma.ErrorModel
	if errors.As(err, &em) {
		return em.Status, em.Detail
	}
	return http.StatusInternalServerError, err.Error()
}
