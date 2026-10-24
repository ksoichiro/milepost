package cli

import (
	"os"
	"os/user"

	"github.com/spf13/cobra"
)

const defaultURL = "http://127.0.0.1:3832"

// Execute runs the root command with os.Args.
func Execute() error {
	return NewRootCmd().Execute()
}

// NewRootCmd builds the fuda root command with its persistent flags.
func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:          "fuda",
		Short:        "A personal issue tracker",
		SilenceUsage: true,
	}

	flags := root.PersistentFlags()
	flags.String("url", envOr("FUDA_URL", defaultURL), "fuda server URL (env FUDA_URL)")
	flags.String("actor", defaultActor(), "actor name sent with requests (env FUDA_ACTOR)")
	flags.Bool("json", false, "print output as JSON")

	root.AddCommand(newVersionCmd())
	return root
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func defaultActor() string {
	if v := os.Getenv("FUDA_ACTOR"); v != "" {
		return v
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}
