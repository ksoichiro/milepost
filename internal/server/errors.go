package server

import (
	"errors"
	"log/slog"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/fuda/internal/query"
	"github.com/ksoichiro/fuda/internal/store"
)

// mapErr converts a store or query error into an RFC 9457 problem response.
func mapErr(err error) error {
	var pe *query.ParseError
	switch {
	case err == nil:
		return nil
	// ParseError is checked before ErrInvalid because filter errors may wrap both.
	case errors.As(err, &pe):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, store.ErrNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, store.ErrConflict):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, store.ErrInvalid):
		return huma.Error422UnprocessableEntity(err.Error())
	default:
		slog.Error("internal error", "err", err)
		return huma.Error500InternalServerError("internal server error")
	}
}
