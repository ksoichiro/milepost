package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

func newSearchCmd(a *app) *cobra.Command {
	var project string
	var limit int
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search tasks and comments",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			q := args[0]
			if project != "" {
				q = "project:" + project + " " + q
			}
			hits, err := a.client.Search(ctx(cmd), q, limit)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), hits)
			}
			rows := make([][]string, 0, len(hits))
			for _, h := range hits {
				// Snippets can span lines; keep each hit on one table row.
				snippet := strings.Join(strings.Fields(h.Snippet), " ")
				rows = append(rows, []string{h.Task.DisplayID, h.Task.Title, snippet})
			}
			printTable(cmd.OutOrStdout(), []string{"ID", "TITLE", "SNIPPET"}, rows)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&project, "project", "p", "", "restrict to a project prefix")
	f.IntVar(&limit, "limit", 0, "maximum number of hits")
	return cmd
}
