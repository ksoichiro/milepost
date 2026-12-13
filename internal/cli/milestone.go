package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/model"
)

func newMilestoneCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "milestone", Short: "Manage milestones"}
	cmd.AddCommand(
		newMilestoneListCmd(a), newMilestoneCreateCmd(a), newMilestoneUpdateCmd(a),
		newMilestoneMoveCmd(a), newMilestoneCompleteCmd(a), newMilestoneDeleteCmd(a),
	)
	return cmd
}

func printMilestoneLine(w io.Writer, verb string, m *model.Milestone) error {
	_, err := fmt.Fprintf(w, "%s %s  %s\n", verb, m.ID, m.Name)
	return err
}

// emitMilestone prints m as JSON or as a one-line summary.
func emitMilestone(cmd *cobra.Command, a *app, verb string, m *model.Milestone) error {
	if a.json {
		return printJSON(cmd.OutOrStdout(), m)
	}
	return printMilestoneLine(cmd.OutOrStdout(), verb, m)
}

func newMilestoneListCmd(a *app) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list -p PREFIX",
		Short: "List a project's milestones",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ms, err := a.client.ListMilestones(ctx(cmd), project)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), ms)
			}
			rows := make([][]string, 0, len(ms))
			for _, m := range ms {
				done := "-"
				if m.CompletedAt != nil {
					done = ts(*m.CompletedAt)
				}
				rows = append(rows, []string{m.ID, m.Name, dash(derefOr(m.TargetDate, "")), done})
			}
			printTable(cmd.OutOrStdout(), []string{"ID", "NAME", "TARGET", "COMPLETED"}, rows)
			return nil
		},
	}
	cmd.Flags().StringVarP(&project, "project", "p", "", "project prefix (required)")
	_ = cmd.MarkFlagRequired("project")
	return cmd
}

func newMilestoneCreateCmd(a *app) *cobra.Command {
	var project, description, date string
	cmd := &cobra.Command{
		Use:   "create -p PREFIX <name>",
		Short: "Create a milestone",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in := model.CreateMilestoneInput{Name: args[0], Description: description}
			if cmd.Flags().Changed("date") {
				in.TargetDate = &date
			}
			m, err := a.client.CreateMilestone(ctx(cmd), project, in)
			if err != nil {
				return err
			}
			return emitMilestone(cmd, a, "created", m)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&project, "project", "p", "", "project prefix (required)")
	f.StringVar(&description, "description", "", "milestone description")
	f.StringVar(&date, "date", "", "target date (YYYY-MM-DD)")
	_ = cmd.MarkFlagRequired("project")
	return cmd
}

func newMilestoneUpdateCmd(a *app) *cobra.Command {
	var name, description, date string
	var noDate bool
	cmd := &cobra.Command{
		Use:   "update <MILESTONE_ID>",
		Short: "Update a milestone",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			if f.Changed("date") && f.Changed("no-date") {
				return fmt.Errorf("--date and --no-date are mutually exclusive")
			}
			in := model.UpdateMilestoneInput{ClearTargetDate: noDate}
			if f.Changed("name") {
				in.Name = &name
			}
			if f.Changed("description") {
				in.Description = &description
			}
			if f.Changed("date") {
				in.TargetDate = &date
			}
			m, err := a.client.UpdateMilestone(ctx(cmd), args[0], in)
			if err != nil {
				return err
			}
			return emitMilestone(cmd, a, "updated", m)
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "new name")
	f.StringVar(&description, "description", "", "new description")
	f.StringVar(&date, "date", "", "target date (YYYY-MM-DD)")
	f.BoolVar(&noDate, "no-date", false, "clear the target date")
	return cmd
}

func newMilestoneMoveCmd(a *app) *cobra.Command {
	var after, before string
	var top, bottom bool
	cmd := &cobra.Command{
		Use:   "move <MILESTONE_ID> (--after ID | --before ID | --top | --bottom)",
		Short: "Change a milestone's order",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			n := 0
			for _, name := range []string{"after", "before", "top", "bottom"} {
				if f.Changed(name) {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("specify exactly one of --after, --before, --top, --bottom")
			}
			var in model.MoveInput
			switch {
			case f.Changed("after"):
				in.After = &after
			case f.Changed("before"):
				in.Before = &before
			case top:
				pos := "top"
				in.Position = &pos
			case bottom:
				pos := "bottom"
				in.Position = &pos
			}
			m, err := a.client.MoveMilestone(ctx(cmd), args[0], in)
			if err != nil {
				return err
			}
			return emitMilestone(cmd, a, "moved", m)
		},
	}
	f := cmd.Flags()
	f.StringVar(&after, "after", "", "place after this milestone ID")
	f.StringVar(&before, "before", "", "place before this milestone ID")
	f.BoolVar(&top, "top", false, "move to the top")
	f.BoolVar(&bottom, "bottom", false, "move to the bottom")
	return cmd
}

func newMilestoneCompleteCmd(a *app) *cobra.Command {
	var reopen bool
	cmd := &cobra.Command{
		Use:   "complete <MILESTONE_ID>",
		Short: "Mark a milestone completed (or reopen it)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			completed := !reopen
			m, err := a.client.UpdateMilestone(ctx(cmd), args[0], model.UpdateMilestoneInput{Completed: &completed})
			if err != nil {
				return err
			}
			verb := "completed"
			if reopen {
				verb = "reopened"
			}
			return emitMilestone(cmd, a, verb, m)
		},
	}
	cmd.Flags().BoolVar(&reopen, "reopen", false, "reopen a completed milestone")
	return cmd
}

func newMilestoneDeleteCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use: "delete <MILESTONE_ID> --yes", Short: "Delete a milestone", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				return fmt.Errorf("refusing to delete without --yes")
			}
			m, err := a.client.GetMilestone(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			if err := a.client.DeleteMilestone(ctx(cmd), args[0]); err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]string{"deleted": args[0]})
			}
			return printMilestoneLine(cmd.OutOrStdout(), "deleted", m)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm deletion")
	return cmd
}
