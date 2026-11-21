package gitstate

import (
	"context"
	"fmt"
	"strings"
)

// MainBranch names the branch the repository at repo merges into: the one
// origin/HEAD points at, else the only one of main and master that exists
// locally. It fails when it cannot tell (both exist and origin/HEAD is unset,
// or neither does), because merging into a guessed branch would be wrong.
func (g Git) MainBranch(ctx context.Context, repo string) (string, error) {
	out, code, err := g.run(ctx, repo, "symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD")
	if err != nil {
		return "", err
	}
	if code == 0 {
		if name := strings.TrimPrefix(strings.TrimSpace(out), "origin/"); name != "" {
			return name, nil
		}
	}
	var found []string
	for _, name := range []string{"main", "master"} {
		ok, err := g.refExists(ctx, repo, "refs/heads/"+name)
		if err != nil {
			return "", err
		}
		if ok {
			found = append(found, name)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", fmt.Errorf("main branch not found (no origin/HEAD, main or master)")
	}
	return "", fmt.Errorf("cannot tell the main branch: both main and master exist and origin/HEAD is not set")
}
