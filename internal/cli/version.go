package cli

import (
	"fmt"
	"runtime/debug"

	"github.com/spf13/cobra"
)

// Version is overridden at build time via -ldflags. Builds without it fall
// back to the commit Go stamps into the binary, so a plain `go build` still
// tells which commit is running.
var Version = "dev"

func init() {
	info, _ := debug.ReadBuildInfo()
	Version = resolveVersion(Version, info)
}

func resolveVersion(ldflags string, info *debug.BuildInfo) string {
	if ldflags != "dev" || info == nil {
		return ldflags
	}
	var revision string
	var modified bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if revision == "" {
		return ldflags
	}
	// Seven characters match the abbreviation git describe prints.
	if len(revision) > 7 {
		revision = revision[:7]
	}
	if modified {
		revision += "-dirty"
	}
	return revision
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the milepost version",
		Args:  cobra.NoArgs,
		// version never calls the API, so it must not load the client config
		// (token_command may fail where the keychain is unavailable).
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "milepost %s\n", Version)
			return err
		},
	}
}
