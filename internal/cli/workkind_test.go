package cli

import (
	"strings"
	"testing"
)

func TestWorkKindCommands(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "project", "create", "MOD", "--name", "Module")

	if out := mustRun(t, srv, "work-kind", "list", "--presets"); !strings.Contains(out, "review") {
		t.Errorf("presets = %q", out)
	}
	mustRun(t, srv, "work-kind", "add", "--preset", "review")
	mustRun(t, srv, "work-kind", "add", "spike", "--agent-instructions", "Do not commit.")
	if _, err := runCLI(t, srv, "work-kind", "add", "x", "--preset", "review"); err == nil {
		t.Error("a name and --preset together were accepted")
	}
	mustRun(t, srv, "work-kind", "update", "SPIKE", "--name", "research")
	if out := mustRun(t, srv, "work-kind", "list"); !strings.Contains(out, "research") || !strings.Contains(out, "review") {
		t.Errorf("list = %q", out)
	}

	mustRun(t, srv, "project", "update", "MOD", "--work-kinds", "research, review")
	if out := mustRun(t, srv, "project", "show", "MOD"); !strings.Contains(out, "work kinds: research, review") {
		t.Errorf("show = %q", out)
	}
	if _, err := runCLI(t, srv, "project", "update", "MOD", "--work-kinds", "nope"); err == nil {
		t.Error("an unknown work kind was accepted")
	}
	mustRun(t, srv, "work-kind", "delete", "research")
	if out := mustRun(t, srv, "project", "show", "MOD"); !strings.Contains(out, "work kinds: review") {
		t.Errorf("show after delete = %q", out)
	}
	mustRun(t, srv, "project", "update", "MOD", "--work-kinds", "")
	if out := mustRun(t, srv, "project", "show", "MOD"); !strings.Contains(out, "work kinds: none") {
		t.Errorf("show after clearing = %q", out)
	}
}

func TestWorkKindSkipAutoStartFlag(t *testing.T) {
	srv := newTestServer(t)
	mustRun(t, srv, "work-kind", "add", "--preset", "decision")
	mustRun(t, srv, "work-kind", "add", "spike")
	list := func() string { return mustRun(t, srv, "--json", "work-kind", "list") }
	if out := list(); strings.Count(out, `"skip_auto_start": true`) != 1 {
		t.Errorf("only the decision preset skips auto start, list = %s", out)
	}
	mustRun(t, srv, "work-kind", "update", "decision", "--skip-auto-start=false")
	if out := list(); strings.Contains(out, `"skip_auto_start": true`) {
		t.Errorf("flag not cleared, list = %s", out)
	}
	mustRun(t, srv, "work-kind", "update", "spike", "--skip-auto-start")
	if out := list(); strings.Count(out, `"skip_auto_start": true`) != 1 {
		t.Errorf("flag not set, list = %s", out)
	}
}
