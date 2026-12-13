package cli

import (
	"strings"
	"testing"
)

func TestDocsCmd(t *testing.T) {
	run := func(args ...string) (string, error) {
		cmd := NewRootCmd()
		var out strings.Builder
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"docs"}, args...))
		err := cmd.Execute()
		return out.String(), err
	}
	// The unreachable URL proves the command never calls the server.
	t.Setenv("MILEPOST_URL", "http://127.0.0.1:1")
	if out, err := run(); err != nil || !strings.Contains(out, "- deploy: ") {
		t.Errorf("list: %q, %v", out, err)
	}
	if out, err := run("deploy"); err != nil || !strings.Contains(out, "[updater]") {
		t.Errorf("deploy: %.80q, %v", out, err)
	}
	if _, err := run("nope"); err == nil || !strings.Contains(err.Error(), "unknown document") {
		t.Errorf("unknown: err = %v", err)
	}
}
