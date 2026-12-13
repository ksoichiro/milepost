package cli

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/agent/stubclaude"
)

// errStubExit carries a non-zero exit code of the stub out through cobra.
var errStubExit = errors.New("stub-claude exited with a failure")

// newAgentStubClaudeCmd is a scripted stand-in for `claude -p`, used by tests
// and previews. Flag parsing is off so every claude flag is accepted.
func newAgentStubClaudeCmd() *cobra.Command {
	return &cobra.Command{
		Use:                "stub-claude [claude flags...]",
		Short:              "Scripted stand-in for claude (tests and previews)",
		Hidden:             true,
		DisableFlagParsing: true,
		Annotations:        map[string]string{noClientAnnotation: "true"},
		SilenceErrors:      true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if stubclaude.Run(ctx(cmd), args, cmd.InOrStdin(), cmd.OutOrStdout()) != 0 {
				return errStubExit
			}
			return nil
		},
	}
}
