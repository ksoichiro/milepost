package cli

import (
	"context"
	"fmt"
	"os"
	"os/user"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/config"
)

const defaultURL = "http://127.0.0.1:3832"

// noClientAnnotation marks commands that must work without a reachable server
// or a loadable client config (the client is not built for them).
const noClientAnnotation = "milepost/no-client"

// app carries state resolved from the root flags to every subcommand.
type app struct {
	client *client.Client
	url    string
	json   bool
	dbPath string
}

// Execute runs the root command with os.Args and prints any error to stderr.
func Execute() error {
	return execute(NewRootCmd())
}

// execute runs cmd and prints any error to its error stream (stderr by default).
func execute(cmd *cobra.Command) error {
	err := cmd.Execute()
	if err != nil {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), formatError(err))
	}
	return err
}

// NewRootCmd builds the milepost root command with its persistent flags.
func NewRootCmd() *cobra.Command {
	a := &app{}
	root := &cobra.Command{
		Use:           "milepost",
		Short:         "A personal issue tracker",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Annotations[noClientAnnotation] == "true" {
				return nil
			}
			return a.init(cmd)
		},
	}

	flags := root.PersistentFlags()
	flags.String("url", envOr("MILEPOST_URL", defaultURL), "milepost server URL (env MILEPOST_URL)")
	flags.String("actor", defaultActor(), "actor name sent with requests (env MILEPOST_ACTOR)")
	flags.Bool("json", false, "print output as JSON")

	root.AddCommand(
		newVersionCmd(),
		newServerCmd(a),
		newProjectCmd(a),
		newTaskCmd(a),
		newCommentCmd(a),
		newLinkCmd(a),
		newPRCmd(a),
		newBranchCmd(a),
		newMilestoneCmd(a),
		newLabelCmd(a),
		newWorkKindCmd(a),
		newSearchCmd(a),
		newDataCmd(a),
		newPushCmd(a),
		newConfigCmd(),
		newDocsCmd(),
		newUpdaterCmd(),
		newRunnerCmd(a),
		newMCPCmd(a),
		newAgentCmd(a),
		newTerminalCmd(),
		newSortGuardCmd(),
	)
	return root
}

// init resolves flags, then config file and environment, into a client.
// An explicit flag wins over the config file.
func (a *app) init(cmd *cobra.Command) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	flags := cmd.Flags()
	a.url, _ = flags.GetString("url")
	if !flags.Changed("url") {
		a.url = cfg.URL
	}
	actor, _ := flags.GetString("actor")
	if !flags.Changed("actor") && cfg.Actor != "" {
		actor = cfg.Actor
	}
	a.json, _ = flags.GetBool("json")
	a.dbPath = cfg.DBPath()
	// The agent id lets the server hold a chat about a task to its rules. The
	// host's own client (agent_host.go) must not send it.
	a.client = client.New(a.url, actor, cfg.Token).WithAgent(os.Getenv("MILEPOST_AGENT_ID"))
	return nil
}

// ctx returns the command's context, never nil.
func ctx(cmd *cobra.Command) context.Context {
	if c := cmd.Context(); c != nil {
		return c
	}
	return context.Background()
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func defaultActor() string {
	if v := os.Getenv("MILEPOST_ACTOR"); v != "" {
		return v
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}
