package updater

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// ErrLocked means that another update runs, started by scripts/vps-remote.sh or
// by a second updater.
var ErrLocked = errors.New("another update of this server is running (make deploy-vps or make rollback-vps)")

// lock takes the lock that this updater shares with scripts/vps-remote.sh. The
// system releases it when the process ends, whatever the reason, so a crash
// never leaves it taken. An empty path locks nothing.
func lock(path string) (unlock func(), err error) {
	if path == "" {
		return func() {}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Go opens files with close-on-exec, so no child keeps the lock.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return func() {
		// A child that was forked but has not reached its exec still has a copy of
		// the descriptor, and closing ours alone would leave the lock with it.
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
