package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

func newTaskCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "task", Short: "Manage tasks"}
	cmd.AddCommand(
		newTaskListCmd(a), newTaskShowCmd(a), newTaskCreateCmd(a),
		newTaskUpdateCmd(a), newTaskMoveCmd(a), newTaskMoveProjectCmd(a), newTaskSortCmd(a), newTaskDeleteCmd(a),
	)
	return cmd
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func priorityOf(t model.Task) string {
	if t.Priority == nil {
		return ""
	}
	return string(*t.Priority)
}

func derefOr(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return *s
}

func printTaskLine(w io.Writer, verb string, t *model.Task) error {
	_, err := fmt.Fprintf(w, "%s %s  %s\n", verb, t.DisplayID, t.Title)
	return err
}

// readBody resolves --body / --body-file; set is false when neither was given.
func readBody(cmd *cobra.Command, body, bodyFile string) (text string, set bool, err error) {
	f := cmd.Flags()
	switch {
	case f.Changed("body") && f.Changed("body-file"):
		return "", false, fmt.Errorf("--body and --body-file are mutually exclusive")
	case f.Changed("body"):
		return body, true, nil
	case f.Changed("body-file"):
		text, err = readFileOrStdin(cmd, bodyFile)
		if err != nil {
			return "", false, err
		}
		return text, true, nil
	}
	return "", false, nil
}

func newTaskListCmd(a *app) *cobra.Command {
	var project, query, sortKey, status, category string
	var all bool
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List tasks",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := projectQuery(project, query)
			if status != "" {
				// Quoted because status names may contain spaces ("In Progress").
				q = strings.TrimSpace(q + ` status:"` + status + `"`)
			}
			if category != "" {
				q = strings.TrimSpace(q + " category:" + category)
			}
			if all {
				q = strings.TrimSpace(q + " open:all")
			}
			page, err := a.client.ListTasks(ctx(cmd), model.ListOptions{Query: q, Sort: sortKey, Limit: limit})
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), page)
			}
			rows := make([][]string, 0, len(page.Items))
			for _, t := range page.Items {
				rows = append(rows, []string{t.DisplayID, t.StatusName, dash(priorityOf(t)), t.TypeName, dash(labelNames(t.Labels)), t.Title})
			}
			printTable(cmd.OutOrStdout(), []string{"ID", "STATUS", "PRI", "TYPE", "LABELS", "TITLE"}, rows)
			if page.NextCursor != "" {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "more results available, raise --limit to see them")
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&project, "project", "p", "", "project prefix")
	f.StringVarP(&query, "query", "q", "", "search query")
	f.StringVar(&sortKey, "sort", "", "sort: rank, priority, updated or created")
	f.StringVar(&status, "status", "", "only tasks in this status, finished ones included")
	f.StringVar(&category, "category", "", "only tasks in this category: backlog, todo, in_progress, waiting, done or canceled")
	f.BoolVar(&all, "all", false, "include finished tasks (adds open:all to the query)")
	f.IntVar(&limit, "limit", 0, "maximum number of tasks")
	return cmd
}

func newTaskShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "show <ID>",
		Short: "Show a task with comments and activity",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.client.GetTask(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), d)
			}
			printTaskDetail(cmd.OutOrStdout(), d)
			return nil
		},
	}
}

type timelineEntry struct {
	at   time.Time
	text string
}

func printTaskDetail(w io.Writer, d *model.TaskDetail) {
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
	p("%s  %s\n", d.DisplayID, d.Title)
	p("  Type:      %s\n", d.TypeName)
	p("  Status:    %s\n", d.StatusName)
	p("  Priority:  %s\n", dash(priorityOf(d.Task)))
	p("  Milestone: %s\n", dash(derefOr(d.MilestoneName, "")))
	p("  Labels:    %s\n", dash(labelNames(d.Labels)))
	p("  Parent:    %s\n", dash(derefOr(d.ParentDisplayID, "")))

	p("\n")
	if body := derefOr(d.Body, ""); strings.TrimSpace(body) != "" {
		p("%s\n", indent(body))
	} else {
		p("  (no body)\n")
	}

	if len(d.Children) > 0 {
		p("\nChildren:\n")
		for _, c := range d.Children {
			p("  %s  [%s] %s\n", c.DisplayID, c.StatusName, c.Title)
		}
	}
	if len(d.Related) > 0 {
		p("\nRelated:\n")
		for _, r := range d.Related {
			p("  %s  (%s) %s\n", r.DisplayID, r.Kind, r.Title)
		}
	}
	if len(d.PullRequests) > 0 {
		p("\nPull requests:\n")
		for _, pr := range d.PullRequests {
			p("  #%d  %s  %s\n", pr.Number, pr.URL, pr.ID)
			if pr.Branch != "" {
				p("      branch: %s\n", pr.Branch)
			}
			if pr.AgentID != "" {
				p("      agent: %s\n", pr.AgentID)
			}
			if t := model.PRStatusText(pr, time.Local); t != "" {
				p("      status: %s\n", t)
			}
		}
	}
	if len(d.Branches) > 0 {
		p("\nBranches:\n")
		for _, b := range d.Branches {
			p("  %s  %s\n", b.Branch, b.ID)
			p("      status: %s\n", model.BranchStatusText(b))
			if b.Base != nil {
				p("      base: %s\n", model.BranchBaseText(*b.Base))
			}
			if b.AgentID != "" {
				p("      agent: %s\n", b.AgentID)
			}
		}
	}

	var tl []timelineEntry
	for _, c := range d.Comments {
		tl = append(tl, timelineEntry{c.CreatedAt, fmt.Sprintf("%s  %s  commented\n%s\n", ts(c.CreatedAt), c.Actor, indent(c.Body))})
	}
	for _, ac := range d.Activity {
		// Body rows carry no values; "- -> -" would read as an empty body.
		if ac.Field == "body" {
			tl = append(tl, timelineEntry{ac.At, fmt.Sprintf("%s  %s  description changed\n", ts(ac.At), ac.Actor)})
			continue
		}
		tl = append(tl, timelineEntry{ac.At, fmt.Sprintf("%s  %s  %s: %s -> %s\n",
			ts(ac.At), ac.Actor, ac.Field, dash(derefOr(ac.OldValue, "")), dash(derefOr(ac.NewValue, "")))})
	}
	if len(tl) == 0 {
		return
	}
	sort.SliceStable(tl, func(i, j int) bool { return tl[i].at.Before(tl[j].at) })
	p("\nHistory:\n")
	for _, e := range tl {
		p("%s", e.text)
	}
}

func ts(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

func newTaskCreateCmd(a *app) *cobra.Command {
	var project, typ, status, priority, parent, milestone, summary, body, bodyFile string
	var top bool
	var relatedTo, labels []string
	cmd := &cobra.Command{
		Use:   "create -p PREFIX <title>",
		Short: "Create a task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in := model.CreateTaskInput{Title: args[0]}
			f := cmd.Flags()
			for _, s := range []struct {
				name string
				val  *string
				dst  **string
			}{
				{"type", &typ, &in.Type}, {"status", &status, &in.Status}, {"priority", &priority, &in.Priority},
				{"parent", &parent, &in.Parent}, {"milestone", &milestone, &in.Milestone},
				{"summary", &summary, &in.Summary},
			} {
				if f.Changed(s.name) {
					*s.dst = s.val
				}
			}
			text, set, err := readBody(cmd, body, bodyFile)
			if err != nil {
				return err
			}
			if set {
				in.Body = &text
			}
			if top {
				in.Position = "top"
			}
			in.RelatedTo = relatedTo
			in.Labels = labels
			t, err := a.client.CreateTask(ctx(cmd), project, client.DefaultLocalPRContext().FillTask(in))
			if err != nil {
				return explainUnknownLabel(err, strings.ToUpper(project))
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), t)
			}
			return printTaskLine(cmd.OutOrStdout(), "created", t)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&project, "project", "p", "", "project prefix (required)")
	f.StringVar(&typ, "type", "", "task type name")
	f.StringVar(&status, "status", "", "status name")
	f.StringVar(&priority, "priority", "", "priority P0-P3")
	f.StringVar(&parent, "parent", "", "parent task ID")
	f.StringVar(&milestone, "milestone", "", "milestone name")
	f.StringVar(&summary, "summary", "", "one line for the task map: who was asked what, or what was decided and why")
	f.StringSliceVar(&relatedTo, "related-to", nil, "link as related to this task ID (repeatable)")
	f.StringArrayVar(&labels, "label", nil, "put this existing label on the task (repeatable)")
	f.StringVar(&body, "body", "", "task body (Markdown)")
	f.StringVar(&bodyFile, "body-file", "", "read the body from a file ('-' for stdin)")
	f.BoolVar(&top, "top", false, "put the task at the top of the rank order")
	_ = cmd.MarkFlagRequired("project")
	return cmd
}

func newTaskUpdateCmd(a *app) *cobra.Command {
	var title, status, typ, priority, parent, milestone, summary, body, bodyFile string
	var imagePaths, labels, addLabels, removeLabels []string
	var noPriority, noParent, noMilestone, noSummary, noLabels, stopSessions bool
	cmd := &cobra.Command{
		Use:   "update <ID>",
		Short: "Update a task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			for _, pair := range [][2]string{{"priority", "no-priority"}, {"parent", "no-parent"}, {"milestone", "no-milestone"}, {"summary", "no-summary"},
				{"label", "no-labels"}, {"label", "add-label"}, {"label", "remove-label"}, {"no-labels", "add-label"}, {"no-labels", "remove-label"}} {
				if f.Changed(pair[0]) && f.Changed(pair[1]) {
					return fmt.Errorf("--%s and --%s are mutually exclusive", pair[0], pair[1])
				}
			}
			in := model.UpdateTaskInput{ClearPriority: noPriority, ClearParent: noParent, ClearMilestone: noMilestone, StopSessions: stopSessions}
			for _, s := range []struct {
				name string
				val  *string
				dst  **string
			}{
				{"title", &title, &in.Title}, {"status", &status, &in.Status}, {"type", &typ, &in.Type},
				{"priority", &priority, &in.Priority}, {"parent", &parent, &in.Parent}, {"milestone", &milestone, &in.Milestone},
				{"summary", &summary, &in.Summary},
			} {
				if f.Changed(s.name) {
					*s.dst = s.val
				}
			}
			if noSummary {
				// An empty summary clears it on the server.
				empty := ""
				in.Summary = &empty
			}
			text, set, err := readBody(cmd, body, bodyFile)
			if err != nil {
				return err
			}
			if set {
				in.Body = &text
			}
			switch {
			case noLabels:
				in.Labels = &[]string{}
			case f.Changed("label"):
				in.Labels = &labels
			}
			in.AddLabels, in.RemoveLabels = addLabels, removeLabels
			t, err := a.client.UpdateTaskAppendingImages(ctx(cmd), args[0], in, imagePaths)
			if err != nil {
				prefix := "<PREFIX>"
				if id, perr := model.ParseDisplayID(args[0]); perr == nil {
					prefix = id.Prefix
				}
				return explainUnknownLabel(err, prefix)
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), t)
			}
			return printTaskLine(cmd.OutOrStdout(), "updated", t)
		},
	}
	f := cmd.Flags()
	f.StringVar(&title, "title", "", "new title")
	f.StringVar(&status, "status", "", "status name")
	f.StringVar(&typ, "type", "", "task type name")
	f.StringVar(&priority, "priority", "", "priority P0-P3")
	f.BoolVar(&noPriority, "no-priority", false, "clear the priority")
	f.StringVar(&parent, "parent", "", "parent task ID")
	f.BoolVar(&noParent, "no-parent", false, "clear the parent")
	f.StringVar(&milestone, "milestone", "", "milestone name")
	f.BoolVar(&noMilestone, "no-milestone", false, "clear the milestone")
	f.StringVar(&summary, "summary", "", "one line for the task map: who was asked what, or what was decided and why")
	f.BoolVar(&noSummary, "no-summary", false, "clear the summary")
	f.StringArrayVar(&addLabels, "add-label", nil, "add this existing label, keeping the others (repeatable)")
	f.StringArrayVar(&removeLabels, "remove-label", nil, "remove this label, keeping the others (repeatable)")
	f.StringArrayVar(&labels, "label", nil, "replace all labels with these existing labels (repeatable)")
	f.BoolVar(&noLabels, "no-labels", false, "remove all labels")
	f.BoolVar(&stopSessions, "stop-sessions", false, "confirm that closing the task may stop a running agent turn")
	f.StringVar(&body, "body", "", "task body (Markdown)")
	f.StringVar(&bodyFile, "body-file", "", "read the body from a file ('-' for stdin)")
	f.StringArrayVar(&imagePaths, "image", nil, "add an image file (PNG, JPEG, GIF or WebP) to the description's images; repeat for more")
	return cmd
}

func newTaskMoveCmd(a *app) *cobra.Command {
	var after, before string
	var top, bottom bool
	cmd := &cobra.Command{
		Use:   "move <ID> (--after ID | --before ID | --top | --bottom)",
		Short: "Change a task's rank order",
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
			t, err := a.client.MoveTask(ctx(cmd), args[0], in)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), t)
			}
			return printTaskLine(cmd.OutOrStdout(), "moved", t)
		},
	}
	f := cmd.Flags()
	f.StringVar(&after, "after", "", "place after this task ID")
	f.StringVar(&before, "before", "", "place before this task ID")
	f.BoolVar(&top, "top", false, "move to the top")
	f.BoolVar(&bottom, "bottom", false, "move to the bottom")
	return cmd
}

func newTaskMoveProjectCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "move-project <ID> <PREFIX>",
		Short: "Move a task to another project, where it gets a new ID",
		Long: "Move a task to another project, where it gets the next number. The old ID keeps\n" +
			"resolving. Type, status and labels are matched by name; the milestone is cleared.\n" +
			"Its parent, children and links are kept. A task with agent sessions, branches or\n" +
			"pull requests cannot be moved.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := a.client.MoveTaskToProject(ctx(cmd), args[0], args[1])
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), res)
			}
			w := cmd.OutOrStdout()
			if _, err := fmt.Fprintf(w, "moved %s to %s  %s\n", res.OldDisplayID, res.Task.DisplayID, res.Task.Title); err != nil {
				return err
			}
			for _, c := range res.Changes {
				if _, err := fmt.Fprintf(w, "  %s: %s -> %s\n", c.Field, orNone(c.Old), orNone(c.New)); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func newTaskSortCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "sort <ID>",
		Short: "Ask an AI to rewrite an inbox task and move it to its project",
		Long: "Start a sort of an inbox task. The run rewrites the task, reads its links with the\n" +
			"tools in [sort] read_tools, and moves it to the project it belongs to, or leaves it\n" +
			"in the inbox with candidate projects. It runs in the background: the result is a\n" +
			"comment on the task.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			x, err := a.client.StartInboxSort(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), x)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "sorting %s (%s)\n", strings.ToUpper(args[0]), x.Backend)
			return err
		},
	}
}

// orNone prints an unset value as "none".
func orNone(s *string) string {
	if s == nil || *s == "" {
		return "none"
	}
	return *s
}

func newTaskDeleteCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <ID> --yes",
		Short: "Delete a task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				return fmt.Errorf("refusing to delete without --yes")
			}
			res, err := a.client.DeleteTask(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]any{"deleted": args[0], "kept_worktrees": res.KeptWorktrees})
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "deleted %s\n", args[0]); err != nil {
				return err
			}
			for _, p := range res.KeptWorktrees {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "worktree kept: %s\n", p); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm deletion")
	return cmd
}
