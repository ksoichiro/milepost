// Package refine turns a rough task into a proposal by running claude -p
// with a read-only, confined tool set.
package refine

import (
	"context"

	"github.com/ksoichiro/milepost/internal/model"
)

// Input is everything the prompt needs.
type Input = model.RefineContext

// Output is a proposed title and body, with an optional objection that the
// task no longer fits the repository.
type Output struct {
	Title, Body string
	Objection   *model.Objection
	// Label is the kind label picked from model.RefineLabels, or empty.
	Label string
	// Note is a warning for the owner that the manager sets after the run (the
	// repository could not be fetched). The runner leaves it empty.
	Note      string
	ModelInfo string
}

// Error is a classified refine failure. Reason is plain words for the failure
// comment, Detail an optional excerpt (stderr) shown in a code block.
type Error struct {
	Kind   model.RefineErrorKind
	Reason string
	Detail string
}

func (e *Error) Error() string { return string(e.Kind) + ": " + e.Reason }

// Runner produces a proposal. The returned error is always an *Error.
type Runner interface {
	Run(ctx context.Context, in Input, workDir string) (Output, error)
	// CheckModel asks claude for a one-word reply with the given model, to
	// tell the owner early that the model cannot be used.
	CheckModel(ctx context.Context, model string) error
	// CheckBlanks asks claude to rewrite the blank labels that cannot stand
	// alone. The result maps a 1-based label number to its rewrite; labels that
	// pass are left out.
	CheckBlanks(ctx context.Context, in CheckInput) (map[int]string, error)
}
