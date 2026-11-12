package binaries

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fakeResolve(found map[string]string) ResolveFunc {
	return func(name string) (string, error) {
		if p, ok := found[name]; ok {
			return p, nil
		}
		return "", errors.New(name + " not found")
	}
}

func fakeVersion(_ context.Context, path string) (string, error) {
	if path == "/bad/claude" {
		return "", errors.New("exit status 1")
	}
	return "v-" + filepath.Base(path), nil
}

func TestDetectReportsPathVersionAndReason(t *testing.T) {
	d := New(fakeResolve(map[string]string{"claude": "/bin/claude"}), fakeVersion)
	infos := d.Detect(context.Background())
	if len(infos) != 2 || infos[0].Name != "claude" || infos[1].Name != "codex" {
		t.Fatalf("infos = %+v", infos)
	}
	c, x := infos[0], infos[1]
	if !c.Available || c.Path != "/bin/claude" || c.Version != "v-claude" || c.Reason != "" {
		t.Errorf("claude = %+v", c)
	}
	if x.Available || x.Path != "" || x.Reason != "codex not found" {
		t.Errorf("codex = %+v", x)
	}
}

func TestDetectKeepsPathWhenVersionFails(t *testing.T) {
	d := New(fakeResolve(map[string]string{"claude": "/bad/claude"}), fakeVersion)
	c := d.Detect(context.Background())[0]
	if !c.Available || c.Path != "/bad/claude" || c.Version != "" || c.VersionError != "exit status 1" {
		t.Errorf("claude = %+v", c)
	}
}

func TestDetectReplacesSnapshotAndNotifies(t *testing.T) {
	found := map[string]string{}
	d := New(fakeResolve(found), fakeVersion)
	var got [][]Info
	d.OnChange(func(infos []Info) { got = append(got, infos) })
	d.Detect(context.Background())
	if d.Path("claude") != "" {
		t.Fatalf("path before install = %q", d.Path("claude"))
	}
	found["claude"] = "/new/claude"
	d.Detect(context.Background())
	if d.Path("claude") != "/new/claude" {
		t.Errorf("path after redetect = %q", d.Path("claude"))
	}
	if len(got) != 2 {
		t.Errorf("notified %d times, want 2", len(got))
	}
	if d.Reason("claude") != "" || d.Reason("codex") != "codex not found" {
		t.Errorf("reasons = %q, %q", d.Reason("claude"), d.Reason("codex"))
	}
}

func TestSnapshotBeforeDetectIsEmpty(t *testing.T) {
	d := New(fakeResolve(nil), fakeVersion)
	if got := d.Snapshot(); len(got) != 0 {
		t.Errorf("snapshot = %+v", got)
	}
}

func TestExecVersionTakesFirstLine(t *testing.T) {
	// Do not depend on the production 5 second wall clock: a loaded machine can
	// take longer than that to start the script.
	old := versionTimeout
	versionTimeout = time.Minute
	t.Cleanup(func() { versionTimeout = old })
	dir := t.TempDir()
	script := filepath.Join(dir, "tool")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho '1.2.3 (Test)'\necho second\n"), 0o755); err != nil { //nolint:gosec // test script
		t.Fatal(err)
	}
	v, err := ExecVersion(context.Background(), script)
	if err != nil || v != "1.2.3 (Test)" {
		t.Errorf("version = %q, err = %v", v, err)
	}
}

func TestExecVersionFailure(t *testing.T) {
	if _, err := ExecVersion(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("want an error for a missing binary")
	}
}
