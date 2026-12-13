package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/model"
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
	var imagePaths []string
	cmd := &cobra.Command{
		Use:   "add <ID> (-m TEXT | --file PATH) [--image PATH]...",
		Short: "Add a comment (reads stdin when none of -m, --file and --image is given)",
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
			case len(imagePaths) > 0:
				// Images alone make a comment, so do not wait for stdin.
			default:
				var err error
				if body, err = readFileOrStdin(cmd, "-"); err != nil {
					return err
				}
			}
			if strings.TrimSpace(body) == "" && len(imagePaths) == 0 {
				return fmt.Errorf("comment body is empty")
			}
			c, err := a.client.AddCommentWithImages(ctx(cmd), args[0], body, imagePaths)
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
	f.StringArrayVar(&imagePaths, "image", nil, "attach an image file (PNG, JPEG, GIF or WebP); repeat for more. The text may then be empty")
	return cmd
}

func newCommentEditCmd(a *app) *cobra.Command {
	var message, file, taskID string
	var imagePaths []string
	cmd := &cobra.Command{
		Use:   "edit <COMMENT-ID> (-m TEXT | --file PATH) [--task ID --image PATH]...",
		Short: "Rewrite a comment you wrote (reads stdin when none of -m, --file and --image is given)",
		Long: "Rewrite a comment in place. Only the actor that wrote the comment may do it, " +
			"and refine proposal comments cannot be changed. Comment IDs are shown by `milepost comment list`.\n\n" +
			"--image adds files after the images the comment has. It needs --task, the ID of the comment's task, " +
			"and without -m or --file the text stays as it is.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			if len(imagePaths) > 0 && taskID == "" {
				return fmt.Errorf("--image needs --task, the ID of the comment's task")
			}
			var body string
			bodySet := true
			switch {
			case f.Changed("message") && f.Changed("file"):
				return fmt.Errorf("--message and --file are mutually exclusive")
			case f.Changed("message"):
				body = message
			case len(imagePaths) > 0 && !f.Changed("file"):
				bodySet = false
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
			if bodySet && strings.TrimSpace(body) == "" && len(imagePaths) == 0 {
				return fmt.Errorf("comment body is empty")
			}
			var c *model.Comment
			var err error
			if len(imagePaths) == 0 {
				c, err = a.client.UpdateComment(ctx(cmd), args[0], body)
			} else {
				var text *string
				if bodySet {
					text = &body
				}
				c, err = a.client.EditCommentAppendingImages(ctx(cmd), taskID, args[0], text, imagePaths)
			}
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
	f.StringVar(&taskID, "task", "", "ID of the comment's task (needed with --image)")
	f.StringArrayVar(&imagePaths, "image", nil, "add an image file (PNG, JPEG, GIF or WebP) to the comment; repeat for more")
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
