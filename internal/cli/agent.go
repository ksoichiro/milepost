package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/fuda/internal/model"
)

// agentContextTimeout keeps a session start hook from stalling the agent when
// the server is slow or unreachable.
const agentContextTimeout = 2 * time.Second

func newAgentCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "agent", Short: "Helpers for AI agent integrations"}
	cmd.AddCommand(newAgentContextCmd(a), newAgentGuardCmd(a), newAgentStubClaudeCmd(), newAgentHostCmd())
	return cmd
}

// newAgentContextCmd prints what an agent needs to know about the fuda project
// of the current repository. It runs from a SessionStart hook whose stdout
// becomes agent context, so stdout carries only the context lines, diagnostics
// go to stderr, and the command never fails.
func newAgentContextCmd(a *app) *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:         "context",
		Short:       "Print the fuda project for the current repository (for session start hooks)",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := runAgentContext(cmd, a, dir); err != nil {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "fuda agent context: %v\n", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "directory inside the repository (default: working directory)")
	return cmd
}

func runAgentContext(cmd *cobra.Command, a *app, dir string) error {
	if err := a.init(cmd); err != nil {
		return err
	}
	c, cancel := context.WithTimeout(ctx(cmd), agentContextTimeout)
	defer cancel()

	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		dir = wd
	}
	projects, err := a.client.ListProjects(c, false)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	root, inRepo := repoRoot(dir)
	p := matchProject(projects, root)
	if p == nil {
		if !inRepo {
			// A session in ~ or a scratch directory has nothing to do with fuda.
			return nil
		}
		_, err = fmt.Fprintln(out, "No fuda project has this repository as its repo_path. Set repo_path in the project's settings to link it.")
		return err
	}
	if _, err := fmt.Fprintf(out, "This repository is tracked in fuda as project %s (%s).\n", p.Prefix, p.Name); err != nil {
		return err
	}
	language := ""
	if p.RefineLanguage != nil {
		language = *p.RefineLanguage
	}
	if language == "" {
		// Best effort: refine status answers 503 when refine is not configured.
		if st, err := a.client.RefineStatus(c); err == nil {
			language = st.DefaultLanguage
		}
	}
	if language != "" {
		if _, err := fmt.Fprintf(out, "Write fuda task titles, bodies and comments in %s.\n", language); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(out, "When you register a task that came out of the task you are working on, pass that task's ID in related_to of create_task (--related-to of fuda task create) and name that task in its body.")
	return err
}

// repoRoot returns the main checkout of the repository containing dir. Linked
// worktrees share the common git dir, so its parent is the same for all of
// them, which is what a project's repo_path points at. Outside a repository it
// returns dir with inRepo false, so a project whose repo_path is a plain
// directory still matches.
func repoRoot(dir string) (root string, inRepo bool) {
	root = dir
	c, cancel := context.WithTimeout(context.Background(), agentContextTimeout)
	defer cancel()
	git := exec.CommandContext(c, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	git.Dir = dir
	if out, err := git.Output(); err == nil {
		if common := strings.TrimSpace(string(out)); common != "" {
			root = filepath.Dir(common)
			inRepo = true
		}
	}
	return resolvePath(root), inRepo
}

// resolvePath cleans p and resolves symlinks (macOS /var is a symlink to
// /private/var) so paths from git and from the database compare equal.
func resolvePath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return filepath.Clean(p)
}

// matchProject returns the first project whose repo_path is root.
func matchProject(ps []model.Project, root string) *model.Project {
	for i := range ps {
		if ps[i].RepoPath == nil || *ps[i].RepoPath == "" {
			continue
		}
		if resolvePath(*ps[i].RepoPath) == root {
			return &ps[i]
		}
	}
	return nil
}
