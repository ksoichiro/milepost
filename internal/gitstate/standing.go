package gitstate

import (
	"context"

	"github.com/ksoichiro/milepost/internal/model"
)

// Standing is where an existing local branch stands against main. State is one
// of the model.BranchState values git alone can tell.
type Standing struct {
	State, Tip string
}

// Standings says for each branch whether its commits are in main, in order.
// Unlike EvaluateMany it also looks at origin/main, as a pull request merged on
// the remote does not move the local main, and it tells a branch whose commits
// are all in main without a merge commit (a fresh or fast-forwarded branch) from
// one with commits of its own. Anything git cannot answer is
// model.BranchUnknown, never a guess.
func (g Git) Standings(ctx context.Context, repoPath string, branches []string) []Standing {
	out := make([]Standing, len(branches))
	deadline := g.Deadline
	if deadline <= 0 {
		deadline = DefaultDeadline
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	env := &mainState{}
	if repoPath != "" {
		env = g.mainEnv(ctx, repoPath)
	}
	mains := []*mainState{env}
	if env.originTip != "" && env.originTip != env.mainTip {
		origin := *env
		origin.mainTip = env.originTip
		mains = append(mains, &origin)
	}
	g.forEach(len(branches), func(i int) {
		out[i].State = model.BranchUnknown
		if repoPath == "" || env.err != nil {
			return
		}
		tip, err := g.tip(ctx, repoPath, branches[i], "")
		if err != nil || tip == "" {
			return
		}
		out[i].Tip = tip
		contained := false
		for _, m := range mains {
			res := g.judge(ctx, repoPath, tip, m)
			if res.Error != "" {
				return
			}
			if res.Stage != model.BranchStageBranch {
				out[i].State = model.BranchMerged
				return
			}
			in, err := g.isAncestor(ctx, repoPath, tip, m.mainTip)
			if err != nil {
				return
			}
			contained = contained || in
		}
		out[i].State = model.BranchNotMerged
		if contained {
			out[i].State = model.BranchContained
		}
	})
	return out
}
