package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/fuda/internal/client"
	"github.com/ksoichiro/fuda/internal/model"
)

func newBranchCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "branch", Short: "Record branches on tasks"}
	cmd.AddCommand(newBranchAddCmd(a), newBranchRemoveCmd(a))
	return cmd
}

func newBranchAddCmd(a *app) *cobra.Command {
	var branch, sha string
	cmd := &cobra.Command{
		Use:   "add <ID>",
		Short: "Record a branch on a task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The branch, its tip and the agent session come from this process, which the server cannot see.
			in := client.DefaultLocalPRContext().FillBranch(model.RecordBranchInput{Branch: branch, HeadSHA: sha})
			if in.Branch == "" {
				return fmt.Errorf("no branch to record: pass --branch (the current git branch is main, master or detached)")
			}
			d, err := a.client.RecordBranch(ctx(cmd), args[0], in)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), d.Branches)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "recorded branch %s on %s\n", in.Branch, args[0])
			return err
		},
	}
	cmd.Flags().StringVar(&branch, "branch", "", "branch name (default: the current git branch)")
	cmd.Flags().StringVar(&sha, "sha", "", "head commit (default: HEAD when the branch is the current one)")
	return cmd
}

func newBranchRemoveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <ID> <BRANCH-ID>",
		Short: "Remove a recorded branch from a task",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.client.RemoveBranch(ctx(cmd), args[0], args[1]); err != nil {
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
