package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestClassifyMerge(t *testing.T) {
	tests := []struct {
		name    string
		command string
		refs    []string
		gitDir  string
		pr      bool
		prArgs  []string
	}{
		{"unrelated", "make ci && git push", nil, "", false, nil},
		{"plain", "git merge --no-ff feat", []string{"feat"}, "", false, nil},
		{"message flag value is not a ref", `git merge --no-ff -m "Merge x" feat`, []string{"feat"}, "", false, nil},
		{"abort has no ref", "git merge --abort", nil, "", false, nil},
		{"cd first", "cd /repo && git merge feat", []string{"feat"}, "/repo", false, nil},
		{"git -C", "git -C /repo merge feat", []string{"feat"}, "/repo", false, nil},
		{"stops at separator", "git merge feat && git push", []string{"feat"}, "", false, nil},
		{"gh pr merge number", "gh pr merge 5 --squash", nil, "", true, []string{"5"}},
		{"gh pr merge without argument", "gh pr merge --merge", nil, "", true, nil},
		{"gh pr merge with repo and body", `gh pr merge https://github.com/o/r/pull/5 -b "x y" -R o/r`, nil, "", true, []string{"https://github.com/o/r/pull/5", "-R", "o/r"}},
		{"gh pr view is ignored", "gh pr view 5", nil, "", false, nil},
		{"merge-base is not a merge", "git merge-base origin/main HEAD", nil, "", false, nil},
		{"merge-base in substitution", `git diff "$(git merge-base origin/main HEAD)" HEAD > out.patch`, nil, "", false, nil},
		{"merge-file is not a merge", "git merge-file a b c", nil, "", false, nil},
		{"merge at end of line", "git merge", nil, "", false, nil},
		{"merge before newline", "git merge feat\nmake ci", []string{"feat"}, "", false, nil},
		{"heredoc body is ignored", "cat > f <<'EOF'\ngit merge feat\nEOF\nls", nil, "", false, nil},
		{"indented heredoc body is ignored", "cat <<-EOF\n\tgit merge feat\n\tEOF\n", nil, "", false, nil},
		{"command after heredoc still counts", "cat <<EOF > f\nx\nEOF\ngit merge feat", []string{"feat"}, "", false, nil},
		{"here-string is not a heredoc", "cat <<< x\ngit merge feat", []string{"feat"}, "", false, nil},
		{"pull with remote and branch", "git pull origin feat", []string{"origin/feat"}, "", false, nil},
		{"pull with several branches", "git pull origin a b", []string{"origin/a", "origin/b"}, "", false, nil},
		{"pull without arguments", "git pull", []string{"@{upstream}"}, "", false, nil},
		{"pull remote only", "git pull origin", []string{"@{upstream}"}, "", false, nil},
		{"pull rebase", "git pull --rebase origin feat", []string{"origin/feat"}, "", false, nil},
		{"pull value flag is not a ref", "git pull -s ours -X theirs origin feat", []string{"origin/feat"}, "", false, nil},
		{"pull refspec uses the source", "git pull origin +feat:other", []string{"origin/feat"}, "", false, nil},
		{"pull cd first", "cd /repo && git pull origin feat", []string{"origin/feat"}, "/repo", false, nil},
		{"pull git -C", "git -C /repo pull origin feat", []string{"origin/feat"}, "/repo", false, nil},
		{"pull stops at separator", "git pull origin feat && make ci", []string{"origin/feat"}, "", false, nil},
		{"quoted merge still counts", `bash -c "git merge feat"`, []string{"feat"}, "", false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := classifyMerge(tt.command)
			if !reflect.DeepEqual(c.refs, tt.refs) || c.gitDir != tt.gitDir || c.pr != tt.pr || !reflect.DeepEqual(c.prArgs, tt.prArgs) {
				t.Errorf("classifyMerge = %+v", c)
			}
		})
	}
}

// instructionRepo is a repository on main with a branch that changes the files.
func instructionRepo(t *testing.T, branchFiles ...string) string {
	t.Helper()
	repo := gitInit(t)
	gitRun(t, repo, "branch", "-M", "main")
	gitRun(t, repo, "checkout", "-q", "-b", "feat")
	for _, f := range branchFiles {
		path := filepath.Join(repo, f)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, repo, "add", f)
	}
	gitRun(t, repo, "commit", "-m", "work")
	gitRun(t, repo, "checkout", "-q", "main")
	return repo
}

func TestGuardMergeStopsInstructionChanges(t *testing.T) {
	srv := newTestServer(t)
	repo := instructionRepo(t, "main.go", "plugins/fuda/skills/x/SKILL.md")
	agentProject(t, srv, repo, "")
	d, r := runGuard(t, srv, repo, "git merge --no-ff feat")
	if d != "deny" || !strings.Contains(r, "plugins/fuda/skills/x/SKILL.md") || strings.Contains(r, "main.go") || !strings.Contains(r, instructionEnvAllow) {
		t.Errorf("decision = %q, reason = %q", d, r)
	}
	// Also when the agent changes directory first, like the main checkout merge does.
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, repo, "worktree", "add", "-q", wt, "-b", "work")
	if d, _ := runGuard(t, srv, wt, "cd "+repo+" && git merge --no-ff feat"); d != "deny" {
		t.Errorf("cd form: decision = %q", d)
	}
}

func TestGuardMergeAllowsOtherChangesAndEscapeHatch(t *testing.T) {
	srv := newTestServer(t)
	repo := instructionRepo(t, "main.go", "README.md")
	agentProject(t, srv, repo, "")
	if d, r := runGuard(t, srv, repo, "git merge --no-ff feat"); d != "" {
		t.Errorf("ordinary change: decision = %q (%s)", d, r)
	}

	srv2 := newTestServer(t)
	repo2 := instructionRepo(t, "CLAUDE.md")
	agentProject(t, srv2, repo2, "")
	if d, _ := runGuard(t, srv2, repo2, "git merge --no-ff feat"); d != "deny" {
		t.Fatalf("decision = %q", d)
	}
	if d, r := runGuard(t, srv2, repo2, instructionEnvAllow+"=1 git merge --no-ff feat"); d != "" {
		t.Errorf("inline escape hatch: decision = %q (%s)", d, r)
	}
}

func TestGuardMergeFailsOpen(t *testing.T) {
	srv := newTestServer(t)
	repo := instructionRepo(t, "CLAUDE.md")
	agentProject(t, srv, repo, "")
	if d, r := runGuard(t, srv, repo, "git merge --no-ff no-such-branch"); d != "" {
		t.Errorf("unknown ref: decision = %q (%s)", d, r)
	}
	if d, r := runGuard(t, srv, t.TempDir(), "git merge --no-ff feat"); d != "" {
		t.Errorf("outside a tracked repository: decision = %q (%s)", d, r)
	}
}

// staleMainRepo is a clone whose local main lags origin/main: origin/main has
// since merged a change to CLAUDE.md, fetched but never pulled, like an agent
// worktree's repository usually is.
func staleMainRepo(t *testing.T) string {
	t.Helper()
	origin := gitInit(t)
	gitRun(t, origin, "branch", "-M", "main")
	clone := filepath.Join(t.TempDir(), "clone")
	gitRun(t, origin, "clone", "-q", origin, clone)
	if err := os.WriteFile(filepath.Join(origin, "CLAUDE.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, origin, "add", "CLAUDE.md")
	gitRun(t, origin, "commit", "-m", "instructions")
	gitRun(t, clone, "fetch", "-q", "origin")
	return clone
}

// branchFrom creates branch name from base in repo with one commit writing files.
func branchFrom(t *testing.T, repo, name, base string, files ...string) {
	t.Helper()
	gitRun(t, repo, "checkout", "-q", "-b", name, base)
	for _, f := range files {
		path := filepath.Join(repo, f)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, repo, "add", f)
	}
	gitRun(t, repo, "commit", "-m", name)
	gitRun(t, repo, "checkout", "-q", "main")
}

func TestGuardMergeIgnoresChangesAlreadyOnUpstreamMain(t *testing.T) {
	for _, tt := range []struct {
		name  string
		setup func(t *testing.T, repo string)
	}{
		{"main tracks origin/main", func(*testing.T, string) {}},
		// Without tracking configuration origin/main is the fallback.
		{"no upstream configured", func(t *testing.T, repo string) {
			gitRun(t, repo, "branch", "--unset-upstream", "main")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := newTestServer(t)
			repo := staleMainRepo(t)
			tt.setup(t, repo)
			agentProject(t, srv, repo, "")
			branchFrom(t, repo, "code", "origin/main", "main.go")
			branchFrom(t, repo, "skill", "origin/main", "main.go", ".claude/skills/x/SKILL.md")

			if d, r := runGuard(t, srv, repo, "git merge origin/main"); d != "" {
				t.Errorf("merging origin/main: decision = %q (%s)", d, r)
			}
			if d, r := runGuard(t, srv, repo, "git merge --no-ff code"); d != "" {
				t.Errorf("branch from origin/main without instruction changes: decision = %q (%s)", d, r)
			}
			d, r := runGuard(t, srv, repo, "git merge --no-ff skill")
			if d != "deny" || !strings.Contains(r, ".claude/skills/x/SKILL.md") || strings.Contains(r, "CLAUDE.md (") {
				t.Errorf("branch changing a skill: decision = %q, reason = %q", d, r)
			}
		})
	}
}

// fakeGH puts a gh on PATH that answers the two calls of the author check:
// pr view prints author, api user prints owner. An empty value makes the call fail.
func fakeGH(t *testing.T, author, owner string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		"case \"$1 $2\" in\n" +
		"\"pr view\") [ -n \"" + author + "\" ] && echo \"" + author + "\" || exit 1 ;;\n" +
		"\"api user\") [ -n \"" + owner + "\" ] && echo \"" + owner + "\" || exit 1 ;;\n" +
		"*) exit 1 ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestGuardStopsMergeOfPullRequestFromAnotherAuthor(t *testing.T) {
	srv := newTestServer(t)
	repo := instructionRepo(t, "main.go")
	agentProject(t, srv, repo, "")

	fakeGH(t, "app/dependabot", "owner")
	d, r := runGuard(t, srv, repo, "gh pr merge 5 --squash")
	if d != "deny" || !strings.Contains(r, "app/dependabot") || !strings.Contains(r, "owner") || !strings.Contains(r, externalPREnvAllow) {
		t.Errorf("another author: decision = %q, reason = %q", d, r)
	}
	if d, r := runGuard(t, srv, repo, externalPREnvAllow+"=1 gh pr merge 5 --squash"); d != "" {
		t.Errorf("inline escape hatch: decision = %q (%s)", d, r)
	}

	fakeGH(t, "Owner", "owner")
	if d, r := runGuard(t, srv, repo, "gh pr merge 5 --squash"); d != "" {
		t.Errorf("the owner's own pull request: decision = %q (%s)", d, r)
	}
}

func TestGuardPullRequestAuthorFailsOpen(t *testing.T) {
	srv := newTestServer(t)
	repo := instructionRepo(t, "main.go")
	agentProject(t, srv, repo, "")
	for _, tc := range []struct{ name, author, owner string }{
		{"author unreadable", "", "owner"},
		{"owner unreadable", "alice", ""},
	} {
		fakeGH(t, tc.author, tc.owner)
		if d, r := runGuard(t, srv, repo, "gh pr merge 5"); d != "" {
			t.Errorf("%s: decision = %q (%s)", tc.name, d, r)
		}
	}
}

func TestGuardMergeBaseIsHEAD(t *testing.T) {
	srv := newTestServer(t)
	repo := instructionRepo(t, "CLAUDE.md")
	agentProject(t, srv, repo, "")
	// A worktree branch cut from feat already has its CLAUDE.md change, so
	// merging feat brings in nothing even though main lacks the file.
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, repo, "worktree", "add", "-q", wt, "-b", "work", "feat")
	if d, r := runGuard(t, srv, wt, "git merge feat"); d != "" {
		t.Errorf("merging what HEAD already has: decision = %q (%s)", d, r)
	}
	if d, r := runGuard(t, srv, wt, "git diff \"$(git merge-base feat HEAD)\" HEAD"); d != "" {
		t.Errorf("merge-base: decision = %q (%s)", d, r)
	}
	// From main the same merge still stops.
	if d, _ := runGuard(t, srv, repo, "git merge --no-ff feat"); d != "deny" {
		t.Errorf("merging into main: decision = %q", d)
	}
}

func TestGuardPull(t *testing.T) {
	srv := newTestServer(t)
	repo := staleMainRepo(t)
	agentProject(t, srv, repo, "")
	branchFrom(t, repo, "code", "origin/main", "main.go")
	branchFrom(t, repo, "skill", "origin/main", "main.go", ".claude/skills/x/SKILL.md")
	// The guard reads remote-tracking refs, which a fetch would have made.
	gitRun(t, repo, "update-ref", "refs/remotes/origin/code", "code")
	gitRun(t, repo, "update-ref", "refs/remotes/origin/skill", "skill")

	d, r := runGuard(t, srv, repo, "git pull origin skill")
	if d != "deny" || !strings.Contains(r, ".claude/skills/x/SKILL.md") || !strings.Contains(r, instructionEnvAllow) {
		t.Errorf("pull of a skill change: decision = %q, reason = %q", d, r)
	}
	if d, _ := runGuard(t, srv, repo, "git pull --rebase origin skill"); d != "deny" {
		t.Errorf("pull --rebase: decision = %q", d)
	}
	if d, _ := runGuard(t, srv, repo, "git -C "+repo+" pull origin skill"); d != "deny" {
		t.Errorf("git -C form: decision = %q", d)
	}
	if d, r := runGuard(t, srv, repo, "git pull"); d != "" {
		t.Errorf("pull of origin/main: decision = %q (%s)", d, r)
	}
	if d, r := runGuard(t, srv, repo, "git pull origin code"); d != "" {
		t.Errorf("pull without instruction changes: decision = %q (%s)", d, r)
	}
	if d, r := runGuard(t, srv, repo, "git pull origin no-such-branch"); d != "" {
		t.Errorf("unknown remote branch: decision = %q (%s)", d, r)
	}
	if d, r := runGuard(t, srv, repo, instructionEnvAllow+"=1 git pull origin skill"); d != "" {
		t.Errorf("escape hatch: decision = %q (%s)", d, r)
	}
}
