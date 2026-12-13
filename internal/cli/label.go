package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

func newLabelCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "label", Short: "Manage labels"}
	cmd.AddCommand(newLabelListCmd(a), newLabelCreateCmd(a), newLabelUpdateCmd(a), newLabelDeleteCmd(a))
	return cmd
}

// emitLabel prints l as JSON or as a one-line summary.
func emitLabel(cmd *cobra.Command, a *app, verb string, l *model.Label) error {
	if a.json {
		return printJSON(cmd.OutOrStdout(), l)
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s  %s\n", verb, l.ID, l.Name)
	return err
}

func newLabelListCmd(a *app) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list -p PREFIX",
		Short: "List a project's labels with their task counts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ls, err := a.client.ListLabels(ctx(cmd), project)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), ls)
			}
			rows := make([][]string, 0, len(ls))
			for _, l := range ls {
				rows = append(rows, []string{l.ID, l.Name, dash(l.Color),
					strconv.FormatInt(l.OpenTaskCount, 10), strconv.FormatInt(l.DoneTaskCount, 10), dash(l.Description)})
			}
			printTable(cmd.OutOrStdout(), []string{"ID", "NAME", "COLOR", "OPEN", "DONE", "DESCRIPTION"}, rows)
			return nil
		},
	}
	cmd.Flags().StringVarP(&project, "project", "p", "", "project prefix (required)")
	_ = cmd.MarkFlagRequired("project")
	return cmd
}

func newLabelCreateCmd(a *app) *cobra.Command {
	var project, color, description string
	cmd := &cobra.Command{
		Use:   "create -p PREFIX <name>",
		Short: "Create a label",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			l, err := a.client.CreateLabel(ctx(cmd), project, model.CreateLabelInput{Name: args[0], Color: color, Description: description})
			if err != nil {
				return err
			}
			return emitLabel(cmd, a, "created", l)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&project, "project", "p", "", "project prefix (required)")
	f.StringVar(&color, "color", "", "color as #rrggbb (default color when omitted)")
	f.StringVar(&description, "description", "", "label description")
	_ = cmd.MarkFlagRequired("project")
	return cmd
}

func newLabelUpdateCmd(a *app) *cobra.Command {
	var name, color, description string
	cmd := &cobra.Command{
		Use:   "update <LABEL_ID>",
		Short: "Rename, recolor or describe a label",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var in model.UpdateLabelInput
			if f.Changed("name") {
				in.Name = &name
			}
			if f.Changed("color") {
				in.Color = &color
			}
			if f.Changed("description") {
				in.Description = &description
			}
			l, err := a.client.UpdateLabel(ctx(cmd), args[0], in)
			if err != nil {
				return err
			}
			return emitLabel(cmd, a, "updated", l)
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "new name")
	f.StringVar(&color, "color", "", "new color as #rrggbb; empty for the default color")
	f.StringVar(&description, "description", "", "new description")
	return cmd
}

func newLabelDeleteCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <LABEL_ID> --yes",
		Short: "Delete a label and remove it from its tasks",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				return fmt.Errorf("refusing to delete without --yes")
			}
			if err := a.client.DeleteLabel(ctx(cmd), args[0]); err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]string{"deleted": args[0]})
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "deleted %s\n", args[0])
			return err
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm deletion")
	return cmd
}

// labelNames joins a task's label names for a table cell or a field line.
func labelNames(ls []model.TaskLabel) string {
	names := make([]string, len(ls))
	for i, l := range ls {
		names[i] = l.Name
	}
	return strings.Join(names, ", ")
}

// explainUnknownLabel points at the command that lists label names when the
// server refused one, since a typo is the usual cause.
func explainUnknownLabel(err error, prefix string) error {
	var ae *client.APIError
	if errors.As(err, &ae) && ae.Status == 422 && strings.Contains(ae.Detail, "unknown label") {
		return fmt.Errorf("%s (HTTP 422); run `milepost label list -p %s` for the label names", ae.Detail, prefix)
	}
	return err
}
