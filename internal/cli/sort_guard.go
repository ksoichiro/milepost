package cli

import (
	"encoding/json"
	"io"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/refine"
)

// newSortGuardCmd is the PreToolUse hook of the read step of an inbox sort.
// The step loads the owner's settings (for their MCP servers), so their allow
// rules apply too; this hook denies every call that [sort] read_tools does
// not grant. Unlike the agent guard it fails closed: a call it cannot read is
// denied, because the step reads untrusted pages.
func newSortGuardCmd() *cobra.Command {
	var allowed []string
	cmd := &cobra.Command{
		Use:         refine.SortGuardCommand,
		Short:       "PreToolUse hook: allow only the read tools of an inbox sort",
		Hidden:      true,
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			var in struct {
				ToolName  string          `json:"tool_name"`
				ToolInput json.RawMessage `json:"tool_input"`
			}
			reason := "the tool call could not be read"
			if raw, err := io.ReadAll(cmd.InOrStdin()); err == nil && json.Unmarshal(raw, &in) == nil && in.ToolName != "" {
				reason = refine.GuardDecision(allowed, in.ToolName, in.ToolInput)
			}
			if reason == "" {
				return nil
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{
				"hookSpecificOutput": map[string]any{
					"hookEventName":            "PreToolUse",
					"permissionDecision":       "deny",
					"permissionDecisionReason": reason,
				},
			})
		},
	}
	cmd.Flags().StringArrayVar(&allowed, "allow", nil, "a read_tools entry the step may call (repeatable)")
	return cmd
}
