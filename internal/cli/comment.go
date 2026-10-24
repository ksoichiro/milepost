package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/fuda/internal/model"
)

func newCommentCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "comment", Short: "Manage task comments"}
	cmd.AddCommand(newCommentAddCmd(a), newCommentListCmd(a))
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
				b, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				body = string(b)
			default:
				b, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return err
				}
				body = string(b)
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
