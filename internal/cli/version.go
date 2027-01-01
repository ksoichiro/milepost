package cli

import (
	"fmt"
	"runtime/debug"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/model"
)

// Version is overridden at build time via -ldflags. Builds without it fall
// back to the commit Go stamps into the binary, so a plain `go build` still
// tells which commit is running.
var Version = "dev"

// Commit and Tree are set at build time next to Version. Commit is the full
// commit, and Tree is "clean" only when the build had no local changes: such a
// build is the same as any other one of its commit, every other build is a
// local one. Go's own stamp is only the fallback, because it was missing in
// builds from a worktree.
var (
	Commit = ""
	Tree   = ""
	// Sequence is the number of first-parent commits up to Commit, which
	// orders the builds of main. Empty in a plain go build.
	Sequence = ""
)

const treeClean = "clean"

// isClean reports whether the build is the same as any other one of its commit.
func isClean() bool { return Commit != "" && Tree == treeClean }

// sequence returns Sequence as a number, 0 when the build does not know it.
func sequence() int {
	n, err := strconv.Atoi(Sequence)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func init() {
	info, _ := debug.ReadBuildInfo()
	Version = resolveVersion(Version, info)
	Commit, Tree = resolveCommit(Commit, Tree, info)
}

func resolveCommit(commit, tree string, info *debug.BuildInfo) (string, string) {
	if commit != "" || info == nil {
		return commit, tree
	}
	tree = ""
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.modified":
			if s.Value == "false" {
				tree = treeClean
			}
		}
	}
	return commit, tree
}

// cleanCommit is the commit of a clean build and empty for a local one.
func cleanCommit() string {
	if !isClean() {
		return ""
	}
	return Commit
}

// buildInfo is what `milepost version --json` prints. The publish job reads it
// from the binary it signs (internal/cmd/publish).
type buildInfo struct {
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Clean    bool   `json:"clean"`
	Protocol int    `json:"protocol"`
	Sequence int    `json:"sequence"`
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
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				return printJSON(cmd.OutOrStdout(), buildInfo{
					Version: Version, Commit: Commit, Clean: isClean(),
					Protocol: model.RunnerProtocol, Sequence: sequence(),
				})
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "milepost %s\n", Version)
			return err
		},
	}
}
