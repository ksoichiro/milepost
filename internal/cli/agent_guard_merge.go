package cli

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
)

// instructionEnvAllow lets a merge through that the guard stopped because it
// changes the files that tell agents what to do. Only the owner may say so.
const instructionEnvAllow = "MILEPOST_ALLOW_INSTRUCTION_CHANGES"

// externalPREnvAllow lets an agent merge a pull request that the owner did not
// create. Only the owner may say so.
const externalPREnvAllow = "MILEPOST_ALLOW_EXTERNAL_PR"

var (
	gitMergeRe = regexp.MustCompile(`(?:\bcd\s+("[^"]*"|'[^']*'|[^\s;&|]+)\s*&&\s*)?\bgit\s+((?:-C\s+(?:"[^"]*"|'[^']*'|\S+)\s+)?)(merge|pull)((?:[ \t][^;&|\n]*)?)(?:$|[\n;&|)])`)
	ghMergeRe  = regexp.MustCompile(`\bgh\s+pr\s+merge\b([^;&|\n]*)`)
	gitCFlagRe = regexp.MustCompile(`-C\s+("[^"]*"|'[^']*'|\S+)`)
)

// mergeCheck says what a shell command merges. The zero value means it merges
// nothing the guard looks at.
type mergeCheck struct {
	// gitDir is where git merge runs when the command changes directory first
	// (cd X && git merge, git -C X merge); empty means the hook's cwd.
	gitDir string
	// refs are the branches or commits given to git merge.
	refs []string
	// pr is set for gh pr merge; prArgs are the arguments for gh pr diff.
	pr     bool
	prArgs []string
}

func (m mergeCheck) any() bool { return len(m.refs) > 0 || m.pr }

// Options of git merge and gh pr merge that take a value, which must not be
// mistaken for the branch or pull request.
var (
	gitMergeValueFlags = map[string]bool{"-m": true, "-F": true, "-s": true, "-X": true, "--file": true, "--strategy": true, "--strategy-option": true}
	// git pull passes its fetch options through too.
	gitPullValueFlags = map[string]bool{"-s": true, "-X": true, "--strategy": true, "--strategy-option": true, "-j": true, "--jobs": true, "-o": true, "--server-option": true, "--upload-pack": true, "--depth": true, "--deepen": true, "--shallow-since": true, "--shallow-exclude": true, "--negotiation-tip": true}
	ghMergeValueFlags = map[string]bool{"-t": true, "--subject": true, "-b": true, "--body": true, "-F": true, "--body-file": true, "-A": true, "--author-email": true, "--match-head-commit": true}
)

var heredocRe = regexp.MustCompile(`(?:^|[^<])<<(-?)[ \t]*(?:'([A-Za-z_]\w*)'|"([A-Za-z_]\w*)"|\\?([A-Za-z_]\w*))`)

// stripHeredocBodies drops the text of here-documents: the command only
// writes it somewhere, so a "git merge" inside it merges nothing. Quoted
// strings elsewhere stay, because bash -c "git merge feat" does run.
func stripHeredocBodies(command string) string {
	var out []string
	delim, dash := "", false
	for _, line := range strings.Split(command, "\n") {
		if delim != "" {
			end := line
			if dash {
				end = strings.TrimLeft(end, "\t")
			}
			if end == delim {
				delim = ""
			}
			continue
		}
		out = append(out, line)
		if m := heredocRe.FindStringSubmatch(line); m != nil {
			delim, dash = m[2]+m[3]+m[4], m[1] == "-"
		}
	}
	return strings.Join(out, "\n")
}

// classifyMerge reads a Bash command line for git merge, git pull and gh pr merge.
func classifyMerge(command string) mergeCheck {
	command = stripHeredocBodies(command)
	var c mergeCheck
	if m := gitMergeRe.FindStringSubmatch(command); m != nil {
		args := shellFields(m[4])
		if m[3] == "pull" {
			c.refs = pullRefs(args)
		} else {
			for i := 0; i < len(args); i++ {
				a := args[i]
				switch {
				case gitMergeValueFlags[a]:
					i++
				case strings.HasPrefix(a, "-"):
				default:
					c.refs = append(c.refs, a)
				}
			}
		}
		switch {
		case m[2] != "":
			if f := gitCFlagRe.FindStringSubmatch(m[2]); f != nil {
				c.gitDir = strings.Trim(f[1], `"'`)
			}
		case m[1] != "":
			c.gitDir = strings.Trim(m[1], `"'`)
		}
	}
	if m := ghMergeRe.FindStringSubmatch(command); m != nil {
		c.pr = true
		args := shellFields(m[1])
		for i := 0; i < len(args); i++ {
			a := args[i]
			switch {
			case a == "-R" || a == "--repo":
				if i+1 < len(args) {
					c.prArgs = append(c.prArgs, "-R", args[i+1])
				}
				i++
			case strings.HasPrefix(a, "--repo="):
				c.prArgs = append(c.prArgs, "-R", strings.TrimPrefix(a, "--repo="))
			case ghMergeValueFlags[a]:
				i++
			case strings.HasPrefix(a, "-"):
			default:
				c.prArgs = append([]string{a}, c.prArgs...)
			}
		}
	}
	return c
}

// pullRefs names what git pull brings in: <remote>/<branch> for each refspec
// (the remote-tracking ref, so the hook needs no network), or the current
// branch's upstream when no branch is given.
func pullRefs(args []string) []string {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case gitPullValueFlags[a]:
			i++
		case strings.HasPrefix(a, "-"):
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) < 2 {
		return []string{"@{upstream}"}
	}
	var refs []string
	for _, spec := range pos[1:] {
		src := strings.TrimPrefix(spec, "+")
		if i := strings.Index(src, ":"); i >= 0 {
			src = src[:i]
		}
		if src == "" || src == "tag" {
			continue
		}
		refs = append(refs, pos[0]+"/"+strings.TrimPrefix(src, "refs/heads/"))
	}
	return refs
}

// shellFields splits on blanks and keeps quoted text together, which is all
// the guard needs to find the branch name in a merge command.
func shellFields(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	started := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, started = r, true
		case r == ' ' || r == '\t':
			if started || cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if started || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// instructionMergeAllowed reports whether the owner's escape hatch is on: the
// variable in the hook's own environment, or set inline in the command.
func instructionMergeAllowed(command, env string) bool {
	return env == "1" || strings.Contains(command, instructionEnvAllow+"=1") || strings.Contains(command, legacyEnvName(instructionEnvAllow)+"=1")
}

// externalPRAllowed reports whether the owner's escape hatch for pull requests
// of other authors is on: the variable in the hook's environment, or inline.
func externalPRAllowed(command, env string) bool {
	return env == "1" || strings.Contains(command, externalPREnvAllow+"=1") || strings.Contains(command, legacyEnvName(externalPREnvAllow)+"=1")
}

// externalPRReason is the denial for merging a pull request that the account
// gh is signed in as did not create (the owner, design section 3.1 of the gated
// auto-merge). It is empty for the owner's own pull request, and also when the
// author or the owner cannot be read: like the instruction check, a broken gh
// must not block all work.
func externalPRReason(c context.Context, dir string, m mergeCheck) string {
	if !m.pr {
		return ""
	}
	args := append([]string{"pr", "view"}, m.prArgs...)
	author, err := commandOut(c, dir, "gh", append(args, "--json", "author", "--jq", ".author.login")...)
	if err != nil || author == "" {
		return ""
	}
	owner, err := commandOut(c, dir, "gh", "api", "user", "--jq", ".login")
	if err != nil || owner == "" || strings.EqualFold(author, owner) {
		return ""
	}
	return fmt.Sprintf("This pull request was created by %s, not by the owner (%s). "+
		"Merging a change from someone else without the owner reading it is not allowed.\n"+
		"Do not merge it. Tell the owner which pull request it is and stop until they confirm. "+
		"Only if the owner explicitly says to let it through, run the same command with %s=1 in front.",
		author, owner, externalPREnvAllow)
}

// instructionMergeReason lists what the merge would change among the project's
// instruction paths. It is empty when nothing matches, and also when the
// changed files cannot be listed: a broken guard must not block all work.
func instructionMergeReason(c context.Context, dir string, p *model.Project, m mergeCheck) string {
	patterns := model.EffectiveInstructionPaths(p.InstructionPaths)
	if m.gitDir != "" {
		if filepath.IsAbs(m.gitDir) {
			dir = m.gitDir
		} else {
			dir = filepath.Join(dir, m.gitDir)
		}
	}
	var found []string
	upstream := mainUpstream(c, dir)
	for _, ref := range m.refs {
		// git merge brings the ref's changes into the checked-out branch, so
		// the base is HEAD: in a worktree, changes HEAD already has (an
		// origin/main merged in earlier) must not stop the merge.
		out, err := commandOut(c, dir, "git", "diff", "--name-only", "-z", "HEAD..."+ref)
		if err != nil {
			continue
		}
		files := model.MatchInstructionPaths(patterns, strings.Split(out, "\x00"))
		// Local main often lags its upstream in an agent's repository, so
		// HEAD...ref (HEAD being main there) also lists what the upstream already merged (merging
		// origin/main itself, or a branch cut from it). Only a file that the
		// ref changes against both bases is the ref's own change.
		if upstream != "" && len(files) > 0 {
			if up, err := commandOut(c, dir, "git", "diff", "--name-only", "-z", upstream+"..."+ref); err == nil {
				own := map[string]bool{}
				for _, f := range strings.Split(up, "\x00") {
					own[f] = true
				}
				kept := files[:0]
				for _, f := range files {
					if own[f] {
						kept = append(kept, f)
					}
				}
				files = kept
			}
		}
		for _, f := range files {
			found = append(found, fmt.Sprintf("- %s (merging %s)", f, ref))
		}
	}
	if m.pr {
		args := append([]string{"pr", "diff"}, m.prArgs...)
		out, err := commandOut(c, dir, "gh", append(args, "--name-only")...)
		if err == nil {
			for _, f := range model.MatchInstructionPaths(patterns, strings.Split(out, "\n")) {
				found = append(found, fmt.Sprintf("- %s (pull request)", f))
			}
		}
	}
	if len(found) == 0 {
		return ""
	}
	return "This merge changes files that alter what agents are told or allowed to do (CLAUDE.md, skills, hooks and the like):\n" +
		strings.Join(found, "\n") +
		"\nDo not merge it. Tell the owner which files changed and stop until they confirm. " +
		"Only if the owner explicitly says to let it through, run the same command with " + instructionEnvAllow + "=1 in front."
}

// mainUpstream names the ref that local main tracks, or origin/main when no
// tracking is configured. It is empty when neither exists.
func mainUpstream(c context.Context, dir string) string {
	for _, ref := range []string{"main@{upstream}", "origin/main"} {
		if _, err := commandOut(c, dir, "git", "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
			return ref
		}
	}
	return ""
}

func commandOut(c context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(c, name, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// legacyEnvName is the pre-rename name of a switch. An agent session started
// before the rename may still tell the agent to write it in front of a command,
// and the hook sees only the command text for an inline assignment.
func legacyEnvName(name string) string {
	return "FUDA_" + strings.TrimPrefix(name, "MILEPOST_")
}
