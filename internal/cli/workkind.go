package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/model"
)

func newWorkKindCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "work-kind", Short: "Manage the server-wide work kinds (instructions per kind of work)"}
	cmd.AddCommand(newWorkKindListCmd(a), newWorkKindAddCmd(a), newWorkKindUpdateCmd(a), newWorkKindDeleteCmd(a))
	return cmd
}

func emitWorkKind(cmd *cobra.Command, a *app, verb string, k *model.WorkKind) error {
	if a.json {
		return printJSON(cmd.OutOrStdout(), k)
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s work kind %s  %s\n", verb, k.ID, k.Name)
	return err
}

// findWorkKind resolves a work kind by ID or by name (ignoring case).
func findWorkKind(cmd *cobra.Command, a *app, ref string) (*model.WorkKind, error) {
	res, err := a.client.ListWorkKinds(ctx(cmd))
	if err != nil {
		return nil, err
	}
	for _, k := range res.WorkKinds {
		if k.ID == ref || strings.EqualFold(k.Name, ref) {
			return &k, nil
		}
	}
	return nil, fmt.Errorf("work kind %q not found", ref)
}

func newWorkKindListCmd(a *app) *cobra.Command {
	var presets bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the work kinds (--presets lists the built-in presets)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := a.client.ListWorkKinds(ctx(cmd))
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if presets {
				if a.json {
					return printJSON(w, res.Presets)
				}
				rows := make([][]string, 0, len(res.Presets))
				for _, p := range res.Presets {
					rows = append(rows, []string{p.Name, p.Description})
				}
				printTable(w, []string{"NAME", "DESCRIPTION"}, rows)
				return nil
			}
			if a.json {
				return printJSON(w, res.WorkKinds)
			}
			rows := make([][]string, 0, len(res.WorkKinds))
			for _, k := range res.WorkKinds {
				rows = append(rows, []string{k.ID, k.Name, dash(k.Description)})
			}
			printTable(w, []string{"ID", "NAME", "DESCRIPTION"}, rows)
			return nil
		},
	}
	cmd.Flags().BoolVar(&presets, "presets", false, "list the built-in presets instead")
	return cmd
}

func newWorkKindAddCmd(a *app) *cobra.Command {
	var preset, color, description, refineInstructions, agentInstructions string
	var skipAutoStart bool
	cmd := &cobra.Command{
		Use:   "add (<name> | --preset NAME)",
		Short: "Add a work kind, or a built-in preset",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var in model.CreateWorkKindInput
			switch {
			case preset != "" && len(args) == 0:
				p, ok := model.WorkKindPresetNamed(preset)
				if !ok {
					return fmt.Errorf("no preset named %q", preset)
				}
				in = model.CreateWorkKindInput(p)
			case preset == "" && len(args) == 1:
				in = model.CreateWorkKindInput{Name: args[0], Color: color, Description: description,
					RefineInstructions: refineInstructions, AgentInstructions: agentInstructions, SkipAutoStart: skipAutoStart}
			default:
				return fmt.Errorf("give either a name or --preset")
			}
			k, err := a.client.CreateWorkKind(ctx(cmd), in)
			if err != nil {
				return err
			}
			return emitWorkKind(cmd, a, "created", k)
		},
	}
	f := cmd.Flags()
	f.StringVar(&preset, "preset", "", "add the built-in preset with this name (see list --presets)")
	f.StringVar(&color, "color", "", "label color (#rrggbb)")
	f.StringVar(&description, "description", "", "what the kind is; refine reads it to pick the label")
	f.StringVar(&refineInstructions, "refine-instructions", "", "instructions refine follows for this kind")
	f.StringVar(&agentInstructions, "agent-instructions", "", "instructions added to the first prompt of an agent session")
	f.BoolVar(&skipAutoStart, "skip-auto-start", false, "keep tasks with this label out of auto start")
	return cmd
}

func newWorkKindUpdateCmd(a *app) *cobra.Command {
	var name, color, description, refineInstructions, agentInstructions string
	var skipAutoStart bool
	cmd := &cobra.Command{
		Use:   "update <ID or name>",
		Short: "Update a work kind",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			k, err := findWorkKind(cmd, a, args[0])
			if err != nil {
				return err
			}
			var in model.UpdateWorkKindInput
			f := cmd.Flags()
			for flag, dst := range map[string]**string{"name": &in.Name, "color": &in.Color, "description": &in.Description,
				"refine-instructions": &in.RefineInstructions, "agent-instructions": &in.AgentInstructions} {
				if f.Changed(flag) {
					v, _ := f.GetString(flag)
					*dst = &v
				}
			}
			if f.Changed("skip-auto-start") {
				in.SkipAutoStart = &skipAutoStart
			}
			out, err := a.client.UpdateWorkKind(ctx(cmd), k.ID, in)
			if err != nil {
				return err
			}
			return emitWorkKind(cmd, a, "updated", out)
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "new name (projects that use the kind follow it)")
	f.StringVar(&color, "color", "", "label color (#rrggbb, empty clears it)")
	f.StringVar(&description, "description", "", "new description")
	f.StringVar(&refineInstructions, "refine-instructions", "", "instructions refine follows (empty clears them)")
	f.StringVar(&agentInstructions, "agent-instructions", "", "instructions for agent sessions (empty clears them)")
	f.BoolVar(&skipAutoStart, "skip-auto-start", false, "keep tasks with this label out of auto start (=false includes them again)")
	return cmd
}

func newWorkKindDeleteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <ID or name>",
		Short: "Delete a work kind and remove it from the projects that use it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			k, err := findWorkKind(cmd, a, args[0])
			if err != nil {
				return err
			}
			if err := a.client.DeleteWorkKind(ctx(cmd), k.ID); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "deleted work kind %s  %s\n", k.ID, k.Name)
			return err
		},
	}
}
