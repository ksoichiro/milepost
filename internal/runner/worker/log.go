package worker

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	logPiece = 1 << 20
	// maxPendingLog bounds the memory a job's log takes while the server cannot
	// be reached. What does not fit is left out.
	maxPendingLog = 8 << 20
)

// jobLog sends what a job writes to the server, in pieces and by offset.
type jobLog struct {
	api   API
	jobID string
	token string

	mu      sync.Mutex
	pending []byte
	offset  int64
	// closed ends the log: the server does not take it any more.
	closed bool
	// sending keeps two flushes from sending the same piece.
	sending sync.Mutex
}

// Write never fails, since a log must not end the job it is about.
func (l *jobLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.closed && len(l.pending)+len(p) <= maxPendingLog {
		l.pending = append(l.pending, p...)
	}
	return len(p), nil
}

// flush sends what is pending and stops at the first failure.
func (l *jobLog) flush(ctx context.Context) {
	l.sending.Lock()
	defer l.sending.Unlock()
	for {
		l.mu.Lock()
		piece := l.pending[:min(len(l.pending), logPiece)]
		offset, done := l.offset, l.closed || len(piece) == 0
		l.mu.Unlock()
		if done {
			return
		}
		_, err := l.api.AppendLog(ctx, l.jobID, model.RunnerJobLog{ClaimToken: l.token, Offset: offset, Data: piece})
		if err != nil && !errors.Is(err, ErrGone) && !errors.Is(err, ErrRefused) && !errors.Is(err, ErrRevoked) {
			return // sent again by the next flush
		}
		l.mu.Lock()
		if err != nil {
			slog.Warn("runner: the server takes no more of a job's log", "job", l.jobID, "err", err)
			l.closed, l.pending = true, nil
		} else {
			l.pending = l.pending[len(piece):]
			l.offset += int64(len(piece))
		}
		l.mu.Unlock()
	}
}

func (l *jobLog) run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.flush(ctx)
		}
	}
}
