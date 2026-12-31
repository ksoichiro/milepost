package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/model"
)

func newPushCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "push", Short: "Send notifications to the browsers that have them on"}
	cmd.AddCommand(newPushSendCmd(a))
	return cmd
}

func newPushSendCmd(a *app) *cobra.Command {
	var body string
	cmd := &cobra.Command{
		Use:   "send TITLE",
		Short: "Send a notification to every browser that has them on",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := a.client.SendPush(ctx(cmd), model.PushMessage{Title: args[0], Body: body})
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), map[string]int{"subscriptions": n})
			}
			if n == 0 {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "no browser has notifications on (Preferences in the web UI)")
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "sent to %d browser(s)\n", n)
			return err
		},
	}
	cmd.Flags().StringVar(&body, "body", "", "text below the title")
	return cmd
}
