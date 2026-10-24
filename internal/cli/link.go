package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// linkKind is the only relation kind the CLI creates.
const linkKind = "related"

func newLinkCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "link", Short: "Link related tasks"}
	cmd.AddCommand(newLinkOpCmd(a, "add", "Link two tasks as related", "linked", true),
		newLinkOpCmd(a, "remove", "Remove the link between two tasks", "unlinked", false))
	return cmd
}

func newLinkOpCmd(a *app, name, short, verb string, add bool) *cobra.Command {
	return &cobra.Command{
		Use:   name + " <ID> <ID>",
		Short: short,
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			if add {
				err = a.client.LinkTasks(ctx(cmd), args[0], args[1], linkKind)
			} else {
				err = a.client.UnlinkTasks(ctx(cmd), args[0], args[1], linkKind)
			}
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]string{verb: args[0] + " " + args[1], "kind": linkKind})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s %s and %s\n", verb, args[0], args[1])
			return err
		},
	}
}
