package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/model"
)

func newProjectCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "Manage projects"}
	cmd.AddCommand(newProjectListCmd(a), newProjectCreateCmd(a), newProjectShowCmd(a), newProjectUpdateCmd(a))
	return cmd
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func newProjectListCmd(a *app) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ps, err := a.client.ListProjects(ctx(cmd), all)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), ps)
			}
			rows := make([][]string, 0, len(ps))
			for _, p := range ps {
				rows = append(rows, []string{p.Prefix, p.Name, yesNo(p.ArchivedAt != nil)})
			}
			printTable(cmd.OutOrStdout(), []string{"PREFIX", "NAME", "ARCHIVED"}, rows)
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "include archived projects")
	return cmd
}

func newProjectCreateCmd(a *app) *cobra.Command {
	var name, description string
	var localFiles []string
	cmd := &cobra.Command{
		Use:   "create <PREFIX>",
		Short: "Create a project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in := model.CreateProjectInput{Prefix: args[0], Name: name, Description: description}
			if cmd.Flags().Changed("agent-local-file") {
				in.AgentLocalFiles = &localFiles
			}
			p, err := a.client.CreateProject(ctx(cmd), in)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), p)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "created project %s  %s\n", p.Prefix, p.Name)
			return err
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "project name (required)")
	cmd.Flags().StringVar(&description, "description", "", "project description")
	cmd.Flags().StringArrayVar(&localFiles, "agent-local-file", nil, "git-ignored file pattern to copy into agent worktrees (repeatable)")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func newProjectShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "show <PREFIX>",
		Short: "Show a project with its task types and statuses",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, w := a.client, cmd.OutOrStdout()
			p, err := c.GetProject(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			types, err := c.ListTaskTypes(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			statuses, err := c.ListStatuses(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			runners, err := c.ProjectRunners(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(w, struct {
					model.Project
					TaskTypes []model.TaskType      `json:"task_types"`
					Statuses  []model.Status        `json:"statuses"`
					Runners   []model.ProjectRunner `json:"runners"`
				}{*p, types, statuses, runners})
			}
			_, _ = fmt.Fprintf(w, "%s  %s\n", p.Prefix, p.Name)
			if p.Description != "" {
				_, _ = fmt.Fprintf(w, "Description: %s\n", p.Description)
			}
			if p.RepoPath != nil && *p.RepoPath != "" {
				_, _ = fmt.Fprintf(w, "repo: %s\n", *p.RepoPath)
			}
			localFiles := "none"
			if len(p.AgentLocalFiles) > 0 {
				localFiles = strings.Join(p.AgentLocalFiles, ", ")
			}
			_, _ = fmt.Fprintf(w, "agent local files: %s\n", localFiles)
			_, _ = fmt.Fprintf(w, "inbox: %s\n", yesNo(p.Inbox))
			if p.RefineInstructions != "" {
				_, _ = fmt.Fprintf(w, "refine instructions:\n%s\n", p.RefineInstructions)
			}
			if p.LaunchTemplate != "" {
				_, _ = fmt.Fprintf(w, "launch template:\n%s\n", p.LaunchTemplate)
			}
			workKinds := "none"
			if len(p.WorkKinds) > 0 {
				workKinds = strings.Join(p.WorkKinds, ", ")
			}
			_, _ = fmt.Fprintf(w, "work kinds: %s\n", workKinds)
			_, _ = fmt.Fprintf(w, "refine analysis: %s\n", yesNo(p.RefineAnalysisEnabled))
			_, _ = fmt.Fprintf(w, "refine review to todo: %s\n", yesNo(p.RefineReviewToTodo))
			_, _ = fmt.Fprintf(w, "merged review: %s\n", yesNo(p.MergedReviewEnabled))
			_, _ = fmt.Fprintf(w, "auto close: %s\n", yesNo(p.AutoCloseMerged))
			_, _ = fmt.Fprintf(w, "Archived: %s\n", yesNo(p.ArchivedAt != nil))
			if len(runners) > 0 {
				_, _ = fmt.Fprintln(w, "\nRunners, in the order they are tried:")
				rows := make([][]string, 0, len(runners))
				for _, r := range runners {
					rows = append(rows, []string{r.Name, r.Status, r.RepoPath, pathCheckText(r.Check)})
				}
				printTable(w, []string{"NAME", "STATUS", "PATH", "CHECK"}, rows)
			}
			_, _ = fmt.Fprintln(w, "\nTask types:")
			typeRows := make([][]string, 0, len(types))
			for _, t := range types {
				typeRows = append(typeRows, []string{t.Name, defaultMark(t.IsDefault)})
			}
			printTable(w, []string{"NAME", "DEFAULT"}, typeRows)
			_, _ = fmt.Fprintln(w, "\nStatuses:")
			statusRows := make([][]string, 0, len(statuses))
			for _, s := range statuses {
				statusRows = append(statusRows, []string{s.Name, string(s.Category), defaultMark(s.IsDefault)})
			}
			printTable(w, []string{"NAME", "CATEGORY", "DEFAULT"}, statusRows)
			return nil
		},
	}
}

func defaultMark(b bool) string {
	if b {
		return "yes"
	}
	return ""
}

func newProjectUpdateCmd(a *app) *cobra.Command {
	var name, description, prefix, repoPath, refineInstructions, launchTemplate, workKinds string
	var archive, unarchive, clearLocalFiles, refineAnalysis, refineReviewToTodo, mergedReview, autoClose, inbox bool
	var localFiles, runnerArgs []string
	cmd := &cobra.Command{
		Use:   "update <PREFIX>",
		Short: "Update a project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if archive && unarchive {
				return fmt.Errorf("--archive and --unarchive are mutually exclusive")
			}
			if clearLocalFiles && cmd.Flags().Changed("agent-local-file") {
				return fmt.Errorf("--agent-local-file and --clear-agent-local-files are mutually exclusive")
			}
			// Read before anything is written, so that a typo changes nothing.
			runners, err := parseProjectRunners(runnerArgs)
			if err != nil {
				return err
			}
			var in model.UpdateProjectInput
			f := cmd.Flags()
			if f.Changed("agent-local-file") {
				in.AgentLocalFiles = &localFiles
			}
			if clearLocalFiles {
				in.AgentLocalFiles = &[]string{}
			}
			if f.Changed("name") {
				in.Name = &name
			}
			if f.Changed("description") {
				in.Description = &description
			}
			if f.Changed("repo-path") {
				in.RepoPath = &repoPath
			}
			if f.Changed("prefix") {
				in.Prefix = &prefix
			}
			if f.Changed("refine-instructions") {
				in.RefineInstructions = &refineInstructions
			}
			if f.Changed("launch-template") {
				in.LaunchTemplate = &launchTemplate
			}
			if f.Changed("work-kinds") {
				names := []string{}
				for _, n := range strings.Split(workKinds, ",") {
					if n = strings.TrimSpace(n); n != "" {
						names = append(names, n)
					}
				}
				in.WorkKinds = &names
			}
			if f.Changed("refine-analysis") {
				in.RefineAnalysisEnabled = &refineAnalysis
			}
			if f.Changed("refine-review-to-todo") {
				in.RefineReviewToTodo = &refineReviewToTodo
			}
			if f.Changed("merged-review") {
				in.MergedReviewEnabled = &mergedReview
			}
			if f.Changed("auto-close-merged") {
				in.AutoCloseMerged = &autoClose
			}
			if f.Changed("inbox") {
				in.Inbox = &inbox
			}
			if archive || unarchive {
				in.Archived = &archive
			}
			p, err := a.client.UpdateProject(ctx(cmd), args[0], in)
			if err != nil {
				return err
			}
			if f.Changed("runner") {
				if _, err := a.client.SetProjectRunners(ctx(cmd), p.Prefix, runners); err != nil {
					return fmt.Errorf("set the runners of %s: %w", p.Prefix, err)
				}
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), p)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "updated project %s  %s\n", p.Prefix, p.Name)
			return err
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "new name")
	f.StringVar(&description, "description", "", "new description")
	f.StringVar(&prefix, "prefix", "", "new prefix")
	f.StringVar(&repoPath, "repo-path", "", "absolute path of the project's repository (empty clears it)")
	f.StringVar(&refineInstructions, "refine-instructions", "", "text appended to the refine prompt (empty clears it)")
	f.StringVar(&launchTemplate, "launch-template", "", "first prompt of Start agent, with {id}, {title} and {url} (empty restores the default)")
	f.StringVar(&workKinds, "work-kinds", "", "comma-separated names of the work kinds the project uses, replacing the list (empty clears it)")
	f.BoolVar(&refineAnalysis, "refine-analysis", true, "run the weekly refine analysis (--refine-analysis=false turns it off)")
	f.BoolVar(&refineReviewToTodo, "refine-review-to-todo", true, "move a backlog task to Todo when its refinement is marked reviewed (--refine-review-to-todo=false turns it off)")
	f.BoolVar(&mergedReview, "merged-review", true, "show the Merged view and count unreviewed merges (--merged-review=false turns both off)")
	f.BoolVar(&autoClose, "auto-close-merged", true, "move finished tasks to Done when nothing is left for the owner (--auto-close-merged=false turns it off)")
	f.StringArrayVar(&localFiles, "agent-local-file", nil, "git-ignored file pattern to copy into agent worktrees (repeatable, replaces the list)")
	f.BoolVar(&clearLocalFiles, "clear-agent-local-files", false, "clear the agent local files list")
	f.StringArrayVar(&runnerArgs, "runner", nil, "runner that may do the project's work, as name=path or local (repeatable in the order to try them, replaces the list, empty clears it)")
	f.BoolVar(&inbox, "inbox", true, "make the project the inbox, clearing the flag on the previous one (--inbox=false clears it)")
	f.BoolVar(&archive, "archive", false, "archive the project")
	f.BoolVar(&unarchive, "unarchive", false, "unarchive the project")
	return cmd
}
