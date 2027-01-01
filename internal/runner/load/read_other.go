//go:build !linux && !darwin

package load

import (
	"context"

	"github.com/ksoichiro/milepost/internal/model"
)

func readMachine(context.Context) *model.RunnerLoad { return nil }
