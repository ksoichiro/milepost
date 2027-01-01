package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestSpoolLimit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f, n, err := spool(dir, strings.NewReader("12345"), 5)
	if err != nil || n != 5 {
		t.Fatalf("at the limit: %d, %v", n, err)
	}
	if b, err := io.ReadAll(f); err != nil || string(b) != "12345" {
		t.Errorf("read back %q, %v", b, err)
	}
	_ = f.Close()

	_, _, err = spool(dir, strings.NewReader("123456"), 5)
	var tooLarge *http.MaxBytesError
	if !errors.As(err, &tooLarge) {
		t.Errorf("over the limit: %v", err)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("left in the directory: %v, %v", left, err)
	}
}
