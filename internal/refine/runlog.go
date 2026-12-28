package refine

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// tailBytes bounds the stderr/stdout tail a timeout failure carries. It is
// below maxDetailBytes so the header Manager puts in front still fits.
const tailBytes = 1536

// runLogSuffix names a run log: <refinement id>.jsonl in the log directory.
const runLogSuffix = ".jsonl"

type runLogKey struct{}

// withRunLog makes execBinary copy the process's standard output to path as it
// arrives. A kill on timeout then leaves what the process did up to that point,
// which the final output of a killed process never shows.
func withRunLog(ctx context.Context, path string) context.Context {
	if path == "" {
		return ctx
	}
	return context.WithValue(ctx, runLogKey{}, path)
}

// withRunLogWriter is withRunLog for a log that is not a file here.
func withRunLogWriter(ctx context.Context, w io.Writer) context.Context {
	if w == nil {
		return ctx
	}
	return context.WithValue(ctx, runLogKey{}, w)
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

// openRunLog opens the run log named in ctx. It returns nil when there is none
// or it cannot be opened: a missing log must never fail the run.
func openRunLog(ctx context.Context) io.WriteCloser {
	if w, ok := ctx.Value(runLogKey{}).(io.Writer); ok {
		return nopCloser{w}
	}
	path, _ := ctx.Value(runLogKey{}).(string)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		slog.Warn("refine run log: cannot create the directory", "path", path, "err", err)
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // path is built from our own log directory
	if err != nil {
		slog.Warn("refine run log: cannot open", "path", path, "err", err)
		return nil
	}
	return f
}

// teeCapture copies everything written to the log as well.
type teeCapture struct {
	outCapture
	log io.Writer
}

func (t teeCapture) Write(p []byte) (int, error) {
	_, _ = t.log.Write(p) // best effort: the run does not depend on its log
	return t.outCapture.Write(p)
}

// RunLogPath is where the run log of a refinement is kept.
func RunLogPath(dir, refinementID string) string {
	if dir == "" || refinementID == "" {
		return ""
	}
	return filepath.Join(dir, refinementID+runLogSuffix)
}

// timeoutDetail is the Detail of a timeout failure: the end of stderr, then of
// stdout, whichever the process had written by the time it was killed.
func timeoutDetail(stdout, stderr []byte) string {
	var parts []string
	if s := tailString(stderr, tailBytes); s != "" {
		parts = append(parts, "stderr (end):\n"+s)
	}
	if s := tailString(stdout, tailBytes); s != "" {
		parts = append(parts, "stdout (end):\n"+s)
	}
	return truncateUTF8(strings.Join(parts, "\n\n"), tailBytes)
}

// tailString returns the last max bytes of b, cut at a rune start.
func tailString(b []byte, max int) string {
	s := strings.TrimSpace(string(b))
	if len(s) <= max {
		return s
	}
	cut := len(s) - max
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return "..." + s[cut:]
}

// RemoveOldRunLogs removes the run logs in dir last written more than retention
// ago. A missing directory is not an error.
func RemoveOldRunLogs(dir string, retention time.Duration, now time.Time) error {
	if dir == "" || retention <= 0 {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	cutoff := now.Add(-retention)
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), runLogSuffix) {
			continue
		}
		fi, err := e.Info()
		if err != nil || !fi.ModTime().Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !os.IsNotExist(err) {
			slog.Warn("remove refine run log", "file", e.Name(), "err", err)
		}
	}
	return nil
}

func logDifficulty(ctx context.Context, backend, difficulty, model string) {
	f := openRunLog(ctx)
	if f == nil {
		return
	}
	defer func() { _ = f.Close() }()
	_ = json.NewEncoder(f).Encode(map[string]string{"type": "milepost.refine_model_selection", "backend": backend, "difficulty": difficulty, "model": model})
}
