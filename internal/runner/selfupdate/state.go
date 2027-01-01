package selfupdate

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

// state is what has to outlive the process. It is written before each step it
// describes, so that a start after a crash or a power loss can tell how far the
// last one came by comparing it with the commit that runs.
type state struct {
	Trial  *trial   `json:"trial,omitempty"`
	Failed *failure `json:"failed,omitempty"`
}

// trial is a new binary that the server has not answered yet.
type trial struct {
	Commit string `json:"commit"`
	Starts int    `json:"starts"`
	// Retry becomes the one of the failure. A start that gives up has no answer
	// of the server to take it from.
	Retry int `json:"retry"`
}

// failure is the commit that is not tried again until the owner asks for it.
type failure struct {
	Commit  string `json:"commit"`
	Message string `json:"message"`
	// Retry is the counter of the server at that time. Another value means that
	// the owner has pressed "Retry" since.
	Retry int `json:"retry"`
	// Restoring means that the previous binary may not be back yet.
	Restoring bool `json:"restoring,omitempty"`
}

func statePath(dir string) string { return filepath.Join(dir, "update.json") }

// loadState returns an empty state for a missing or broken file: the runner must
// start in any case.
func loadState(dir string) state {
	b, err := os.ReadFile(statePath(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return state{}
	}
	var s state
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		slog.Warn("runner update: ignoring the state file", "err", err)
		return state{}
	}
	return s
}

func (s state) save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := statePath(dir) + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // the directory is the runner's own
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if err == nil {
		// A trial that is not on the disk before its binary would not be counted.
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, statePath(dir))
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
