package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

func newPRCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "pr", Short: "Record pull requests on tasks"}
	cmd.AddCommand(newPRAddCmd(a), newPRRemoveCmd(a))
	return cmd
}

func newPRAddCmd(a *app) *cobra.Command {
	var branch string
	cmd := &cobra.Command{
		Use:   "add <ID> <URL>",
		Short: "Record a pull request on a task",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The branch and agent session come from this process, which the server cannot see.
			in := client.DefaultLocalPRContext().Fill(model.LinkPullRequestInput{URL: args[1], Branch: branch})
			d, err := a.client.LinkPullRequest(ctx(cmd), args[0], in)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), d.PullRequests)
			}
			// Show the URL as the server stored it (normalized), not as typed.
			recorded := args[1]
			var newest time.Time
			for _, pr := range d.PullRequests {
				if pr.UpdatedAt.After(newest) {
					newest, recorded = pr.UpdatedAt, pr.URL
				}
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "recorded %s on %s\n", recorded, args[0])
			return err
		},
	}
	cmd.Flags().StringVar(&branch, "branch", "", "head branch (default: the current git branch)")
	return cmd
}

func newPRRemoveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <ID> <PR-ID>",
		Short: "Remove a pull request from a task",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.client.UnlinkPullRequest(ctx(cmd), args[0], args[1]); err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]string{"removed": args[1], "task": args[0]})
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "removed %s from %s\n", args[1], args[0])
			return err
		},
	}
}
