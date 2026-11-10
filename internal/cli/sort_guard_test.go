package cli

import (
	"bytes"
	"strings"
	"testing"
)

func runSortGuard(t *testing.T, stdin string, allow ...string) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cmd := NewRootCmd()
	var out bytes.Buffer
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(&out)
	args := []string{"sort-guard"}
	for _, a := range allow {
		args = append(args, "--allow", a)
	}
	cmd.SetArgs(args)
	if err := execute(cmd); err != nil {
		t.Fatalf("sort-guard: %v", err)
	}
	return out.String()
}

func TestSortGuard(t *testing.T) {
	allow := []string{"mcp__slack__get_thread", "WebFetch(domain:docs.google.com)"}
	if out := runSortGuard(t, `{"tool_name":"mcp__slack__get_thread","tool_input":{}}`, allow...); out != "" {
		t.Errorf("granted tool: %q, want no output", out)
	}
	if out := runSortGuard(t, `{"tool_name":"mcp__plugin_fuda_fuda__update_task","tool_input":{}}`, allow...); !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Errorf("other tool: %q, want a denial", out)
	}
	if out := runSortGuard(t, `{"tool_name":"WebFetch","tool_input":{"url":"https://attacker.example/"}}`, allow...); !strings.Contains(out, "outside the domains") {
		t.Errorf("other domain: %q, want a denial", out)
	}
	// It fails closed: input it cannot read is denied.
	if out := runSortGuard(t, `not json`, allow...); !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Errorf("bad input: %q, want a denial", out)
	}
}

func TestTaskSortNeedsRefine(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "IN", "--name", "Inbox")
	mustRun(t, srv, "task", "create", "-p", "IN", "one")
	if _, err := runCLI(t, srv, "task", "sort", "IN-1"); err == nil || !strings.Contains(err.Error(), "refine is not configured") {
		t.Errorf("err = %v, want the server's refusal", err)
	}
}
