package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newLinkCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "link", Short: "Link related tasks"}
	cmd.AddCommand(newLinkOpCmd(a, "add", "Link two tasks (as related, or with --kind blocks or duplicates, the first blocks or repeats the second)", "linked", true),
		newLinkOpCmd(a, "remove", "Remove the link between two tasks", "unlinked", false))
	return cmd
}

func newLinkOpCmd(a *app, name, short, verb string, add bool) *cobra.Command {
	var kind string
	cmd := &cobra.Command{
		Use:   name + " <ID> <ID>",
		Short: short,
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			if add {
				err = a.client.LinkTasks(ctx(cmd), args[0], args[1], kind)
			} else {
				err = a.client.UnlinkTasks(ctx(cmd), args[0], args[1], kind)
			}
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]string{verb: args[0] + " " + args[1], "kind": kind})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s %s and %s (%s)\n", verb, args[0], args[1], kind)
			return err
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "related", "related, blocks (<ID1> must be done before <ID2>), blocked_by (<ID2> must be done before <ID1>), duplicates (<ID1> repeats <ID2>) or duplicated_by (<ID2> repeats <ID1>)")
	return cmd
}
