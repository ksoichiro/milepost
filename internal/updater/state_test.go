package updater

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStatusRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	want := Status{State: StateChecking, SHA: "abc1234", StartedAt: &now}
	if err := WriteStatus(dir, want); err != nil {
		t.Fatal(err)
	}
	got := ReadStatus(dir)
	if got.State != StateChecking || got.SHA != "abc1234" || !got.StartedAt.Equal(now) {
		t.Errorf("ReadStatus = %+v", got)
	}
}

func TestReadStatusMissingOrBrokenIsIdle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if s := ReadStatus(dir); s.State != StateIdle {
		t.Errorf("missing = %+v", s)
	}
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := ReadStatus(dir); s.State != StateIdle {
		t.Errorf("broken = %+v", s)
	}
}

func TestWriteRequestBusy(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := WriteStatus(dir, Status{State: StateChecking}); err != nil {
		t.Fatal(err)
	}
	if err := WriteRequest(dir, Request{SHA: "abc1234"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("while building: %v, want ErrBusy", err)
	}
	if _, ok := ReadRequest(dir); ok {
		t.Error("a request was written while busy")
	}
	if err := WriteStatus(dir, Status{State: StateSucceeded}); err != nil {
		t.Fatal(err)
	}
	if err := WriteRequest(dir, Request{SHA: "abc1234", RequestedBy: "me"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteRequest(dir, Request{SHA: "def5678"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second request: %v, want ErrBusy", err)
	}
	if req, ok := ReadRequest(dir); !ok || req.SHA != "abc1234" {
		t.Errorf("the first request was overwritten: %+v", req)
	}
}

func TestReadLogOnlyListedNames(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.MkdirAll(LogDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(LogDir(dir), "20261109.log"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if text, err := ReadLog(dir, "20261109"); err != nil || text != "hello" {
		t.Errorf("ReadLog = %q, %v", text, err)
	}
	for _, name := range []string{"../status", "/etc/passwd", "missing", ""} {
		if _, err := ReadLog(dir, name); !errors.Is(err, ErrNotFound) {
			t.Errorf("ReadLog(%q) = %v, want ErrNotFound", name, err)
		}
	}
}
