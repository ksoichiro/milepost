package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost"
)

// newDocsCmd prints the user documentation embedded in the binary. It is the
// fallback for agents without the get_usage_docs MCP tool, and it must work
// with no server running, since "how do I configure milepost" comes first.
func newDocsCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "docs [name]",
		Short:       "Print milepost's user documentation (readme, deploy, skill); without a name, list it",
		Args:        cobra.MaximumNArgs(1),
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				_, _ = fmt.Fprint(cmd.OutOrStdout(), milepost.Index())
				return nil
			}
			d, ok := milepost.Get(args[0])
			if !ok {
				return fmt.Errorf("unknown document %q, want one of %s", args[0], strings.Join(milepost.Names(), ", "))
			}
			_, _ = fmt.Fprint(cmd.OutOrStdout(), d.Content)
			return nil
		},
	}
}
