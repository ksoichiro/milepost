package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/fuda/internal/model"
)

func newCommentCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "comment", Short: "Manage task comments"}
	cmd.AddCommand(newCommentAddCmd(a), newCommentListCmd(a), newCommentEditCmd(a), newCommentDeleteCmd(a))
	return cmd
}

// firstLine returns the first line of s, trimmed.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(line)
}

func newCommentAddCmd(a *app) *cobra.Command {
	var message, file string
	cmd := &cobra.Command{
		Use:   "add <ID> (-m TEXT | --file PATH)",
		Short: "Add a comment (reads stdin when neither -m nor --file is given)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var body string
			switch {
			case f.Changed("message") && f.Changed("file"):
				return fmt.Errorf("--message and --file are mutually exclusive")
			case f.Changed("message"):
				body = message
			case f.Changed("file"):
				var err error
				if body, err = readFileOrStdin(cmd, file); err != nil {
					return err
				}
			default:
				var err error
				if body, err = readFileOrStdin(cmd, "-"); err != nil {
					return err
				}
			}
			if strings.TrimSpace(body) == "" {
				return fmt.Errorf("comment body is empty")
			}
			c, err := a.client.AddComment(ctx(cmd), args[0], model.CreateCommentInput{Body: body})
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), c)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "added comment %s by %s\n", c.ID, c.Actor)
			return err
		},
	}
	f := cmd.Flags()
	f.StringVarP(&message, "message", "m", "", "comment text (Markdown)")
	f.StringVar(&file, "file", "", "read the comment from a file")
	return cmd
}

func newCommentEditCmd(a *app) *cobra.Command {
	var message, file string
	cmd := &cobra.Command{
		Use:   "edit <COMMENT-ID> (-m TEXT | --file PATH)",
		Short: "Rewrite a comment you wrote (reads stdin when neither -m nor --file is given)",
		Long: "Rewrite a comment in place. Only the actor that wrote the comment may do it, " +
			"and refine proposal comments cannot be changed. Comment IDs are shown by `fuda comment list`.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var body string
			switch {
			case f.Changed("message") && f.Changed("file"):
				return fmt.Errorf("--message and --file are mutually exclusive")
			case f.Changed("message"):
				body = message
			default:
				path := "-"
				if f.Changed("file") {
					path = file
				}
				var err error
				if body, err = readFileOrStdin(cmd, path); err != nil {
					return err
				}
			}
			if strings.TrimSpace(body) == "" {
				return fmt.Errorf("comment body is empty")
			}
			c, err := a.client.UpdateComment(ctx(cmd), args[0], body)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), c)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "updated comment %s\n", c.ID)
			return err
		},
	}
	f := cmd.Flags()
	f.StringVarP(&message, "message", "m", "", "new comment text (Markdown)")
	f.StringVar(&file, "file", "", "read the new comment from a file")
	return cmd
}

func newCommentDeleteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <COMMENT-ID>",
		Short: "Delete a comment you wrote",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.client.DeleteComment(ctx(cmd), args[0]); err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]any{"deleted": args[0]})
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "deleted comment %s\n", args[0])
			return err
		},
	}
}

func newCommentListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list <ID>",
		Short: "List comments on a task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cs, err := a.client.ListComments(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), cs)
			}
			rows := make([][]string, 0, len(cs))
			for _, c := range cs {
				rows = append(rows, []string{c.ID, c.Actor, ts(c.CreatedAt), firstLine(c.Body)})
			}
			printTable(cmd.OutOrStdout(), []string{"ID", "ACTOR", "CREATED", "BODY"}, rows)
			return nil
		},
	}
}
