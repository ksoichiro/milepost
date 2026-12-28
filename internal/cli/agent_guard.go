package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/agent/host"
	"github.com/ksoichiro/milepost/internal/idguard"
	"github.com/ksoichiro/milepost/internal/model"
)

const idguardEnv = idguard.EnvAllow

// newAgentGuardCmd is the plugin's PreToolUse hook for the Bash tool. It stops
// git push and gh pr create/edit when the commits, branch name, PR title or PR
// body about to reach the remote carry a task ID of the repository's project
// (spec section 4.12). It also stops git merge and gh pr merge when the
// merge brings in a change to the project's instruction paths (CLAUDE.md,
// skills, hooks), which the owner must confirm. Git hooks would also catch humans and tools that are
// not milepost agents, so the check lives in the agent plugin only. It fails open
// on anything it cannot determine: a broken guard must not block all work.
func newAgentGuardCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:         "guard",
		Short:       "PreToolUse hook: block task IDs in what git push and gh pr send to the remote",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			reason, err := runAgentGuard(cmd, a)
			if err != nil {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "milepost agent guard: %v\n", err)
				return nil
			}
			if reason == "" {
				return nil
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{
				"hookSpecificOutput": map[string]any{
					"hookEventName":            "PreToolUse",
					"permissionDecision":       "deny",
					"permissionDecisionReason": reason,
				},
			})
		},
	}
}

func runAgentGuard(cmd *cobra.Command, a *app) (string, error) {
	var in struct {
		ToolName  string `json:"tool_name"`
		CWD       string `json:"cwd"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}
	raw, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	command := in.ToolInput.Command
	if in.ToolName != "Bash" {
		return "", nil
	}
	check := idguard.Classify(command)
	checkIDs := !idguard.Allowed(command, os.Getenv(idguard.EnvAllow)) && (check.Push || check.Text != "")
	merge := classifyMerge(command)
	checkMerge := merge.any() && !instructionMergeAllowed(command, os.Getenv(instructionEnvAllow))
	checkAuthor := merge.pr && !externalPRAllowed(command, os.Getenv(externalPREnvAllow))
	if !checkIDs && !checkMerge && !checkAuthor {
		return "", nil
	}

	if err := a.init(cmd); err != nil {
		return "", err
	}
	dir := in.CWD
	if dir == "" {
		if dir, err = os.Getwd(); err != nil {
			return "", err
		}
	}
	p, err := guardProject(ctx(cmd), a, dir)
	if err != nil || p == nil {
		return "", err
	}
	// Its own time: a server that does not answer must not use up what the git
	// commands below need.
	c, cancel := context.WithTimeout(ctx(cmd), agentContextTimeout)
	defer cancel()

	var reasons []string
	if checkMerge {
		if r := instructionMergeReason(c, dir, p, merge); r != "" {
			reasons = append(reasons, r)
		}
	}
	if checkAuthor {
		if r := externalPRReason(c, dir, merge); r != "" {
			reasons = append(reasons, r)
		}
	}
	if checkIDs {
		if r := taskIDReason(c, dir, p, check); r != "" {
			reasons = append(reasons, r)
		}
	}
	return strings.Join(reasons, "\n\n"), nil
}

// guardProject returns the project of dir's repository, nil when milepost does
// not track it. An agent session on a runner has the facts of its own project
// beside its token, and they stand in for a server that does not answer.
func guardProject(parent context.Context, a *app, dir string) (*model.Project, error) {
	c, cancel := context.WithTimeout(parent, agentContextTimeout)
	defer cancel()
	root, _ := repoRoot(dir)
	projects, err := a.client.ListProjects(c, false)
	if err == nil {
		return matchProject(projects, root), nil
	}
	tokenFile := os.Getenv("MILEPOST_TOKEN_FILE")
	if tokenFile == "" {
		return nil, err
	}
	facts, ferr := host.ReadProjectFacts(tokenFile)
	if ferr != nil || facts.Prefix == "" {
		return nil, err
	}
	if own, ok := repoRoot(facts.Worktree); !ok || own != root {
		return nil, err
	}
	return &model.Project{Prefix: facts.Prefix, InstructionPaths: facts.InstructionPaths}, nil
}

// taskIDReason is the denial for task IDs in what reaches the remote, or "".
func taskIDReason(c context.Context, dir string, p *model.Project, check idguard.Check) string {
	var found []string
	add := func(where, text string) {
		if ids := idguard.Scan(p.Prefix, text); len(ids) > 0 {
			found = append(found, fmt.Sprintf("- %s: %s", where, strings.Join(ids, ", ")))
		}
	}
	add("command", check.Text)
	for _, f := range check.BodyFiles {
		if !filepath.IsAbs(f) {
			f = filepath.Join(dir, f)
		}
		if b, err := os.ReadFile(f); err == nil {
			add("PR body file "+filepath.Base(f), string(b))
		}
	}
	if check.Push {
		found = append(found, unpushedIDs(c, dir, p.Prefix)...)
	}
	if len(found) == 0 {
		return ""
	}
	return "Task IDs must not reach the repository's remote (milepost design 4.12). Found:\n" +
		strings.Join(found, "\n") +
		"\nRemove them (reword the commit, rename the branch, edit the PR text) and retry. " +
		"Link the work to the task with a comment, record_branch or link_pull_request instead. " +
		"Only if the owner explicitly says to let it through, run the same command with " + idguard.EnvAllow + "=1 in front."
}

// unpushedIDs scans what git push would newly publish: the current branch name
// and the messages and added lines of commits no remote-tracking ref has. A
// merged-in remote history is excluded by the same rule.
func unpushedIDs(c context.Context, dir, prefix string) []string {
	var found []string
	if name := gitOut(c, dir, "rev-parse", "--abbrev-ref", "HEAD"); name != "" {
		if ids := idguard.Scan(prefix, name); len(ids) > 0 {
			found = append(found, fmt.Sprintf("- branch name %s: %s", name, strings.Join(ids, ", ")))
		}
	}
	// A NUL cannot go through argv, so plain markers separate the parts.
	const sep, diffSep = "@@milepost-commit@@", "@@milepost-diff@@"
	log := gitOut(c, dir, "log", "HEAD", "--not", "--remotes", "-U0", "--format="+sep+"%h %B"+diffSep, "-p")
	for _, entry := range strings.Split(log, sep) {
		msg, diff, ok := strings.Cut(entry, diffSep)
		if !ok || strings.TrimSpace(msg) == "" {
			continue
		}
		short, body, _ := strings.Cut(msg, " ")
		if ids := idguard.Scan(prefix, body); len(ids) > 0 {
			found = append(found, fmt.Sprintf("- commit message of %s: %s", short, strings.Join(ids, ", ")))
		}
		found = append(found, addedLineIDs(prefix, short, diff)...)
	}
	return found
}

// addedLineIDs scans only the lines a diff adds, so removing an old ID is fine.
func addedLineIDs(prefix, short, diff string) []string {
	var found []string
	file := ""
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")
		case strings.HasPrefix(line, "+"):
			if ids := idguard.Scan(prefix, line[1:]); len(ids) > 0 {
				found = append(found, fmt.Sprintf("- %s (commit %s): %s", file, short, strings.Join(ids, ", ")))
			}
		}
	}
	return found
}

func gitOut(c context.Context, dir string, args ...string) string {
	git := exec.CommandContext(c, "git", args...)
	git.Dir = dir
	out, err := git.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
