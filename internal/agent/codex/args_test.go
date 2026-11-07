package codex

import (
	"slices"
	"testing"
)

func TestArgsAllowNetworkInWorkspaceWrite(t *testing.T) {
	got := Args()
	want := []string{"-c", "sandbox_workspace_write.network_access=true", "app-server"}
	if !slices.Equal(got, want) {
		t.Errorf("Args() = %q, want %q", got, want)
	}
}
