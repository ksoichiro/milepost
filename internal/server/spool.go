package server

import (
	"fmt"
	"io"
	"net/http"
	"os"
)

// spoolFile returns an empty temporary file in dir, or in the default directory
// for temporary files when dir is empty. The file has no name any more, so it
// is gone when it is closed or when the process dies.
func spoolFile(dir string) (*os.File, error) {
	f, err := os.CreateTemp(dir, ".spool-*")
	if err != nil {
		return nil, fmt.Errorf("create a temporary file: %w", err)
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("unlink a temporary file: %w", err)
	}
	return f, nil
}

// spool copies r to a temporary file and returns it, positioned at the start,
// with its size. More than limit bytes is an *http.MaxBytesError.
func spool(dir string, r io.Reader, limit int64) (*os.File, int64, error) {
	f, err := spoolFile(dir)
	if err != nil {
		return nil, 0, err
	}
	n, err := io.Copy(f, http.MaxBytesReader(nil, io.NopCloser(r), limit))
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	return f, n, nil
}
