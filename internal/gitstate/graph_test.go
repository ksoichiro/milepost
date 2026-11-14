package gitstate

import (
	"context"
	"os/exec"
	"slices"
	"testing"
)

func TestGraphOrderAndParents(t *testing.T) {
	r := newRepo(t)
	base := r.git("rev-parse", "HEAD")
	feat := r.feature("feat")
	r.commit("main work")
	r.git("merge", "-q", "--no-ff", "-m", "merge feat", "feat")
	merge := r.git("rev-parse", "HEAD")
	open := r.feature("open")

	res := Git{}.Graph(context.Background(), r.dir, 10)
	if res.Error != "" || res.Truncated {
		t.Fatalf("graph = %+v", res)
	}
	if len(res.Commits) != 5 {
		t.Fatalf("commits = %+v", res.Commits)
	}
	index := map[string]int{}
	for i, c := range res.Commits {
		index[c.SHA] = i
	}
	// Topological order: every commit comes before its parents.
	for i, c := range res.Commits {
		for _, p := range c.Parents {
			if j, ok := index[p]; ok && j <= i {
				t.Fatalf("parent %s of %s at %d, child at %d", p, c.SHA, j, i)
			}
		}
	}
	m := res.Commits[index[merge]]
	if len(m.Parents) != 2 || m.Parents[1] != feat || m.Subject != "merge feat" || m.CommittedAt.IsZero() {
		t.Fatalf("merge commit = %+v", m)
	}
	if c := res.Commits[index[base]]; len(c.Parents) != 0 {
		t.Fatalf("root parents = %v", c.Parents)
	}
	if _, ok := index[open]; !ok {
		t.Fatal("open branch tip missing")
	}
	names := []string{}
	for _, b := range res.Refs {
		names = append(names, b.Name)
		if b.Name == "open" && b.Tip != open {
			t.Fatalf("open ref = %+v", b)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"feat", "main", "open"}) {
		t.Fatalf("refs = %v", names)
	}
}

func TestGraphTruncated(t *testing.T) {
	r := newRepo(t)
	for _, m := range []string{"a", "b", "c"} {
		r.commit(m)
	}
	res := Git{}.Graph(context.Background(), r.dir, 2)
	if res.Error != "" || !res.Truncated || len(res.Commits) != 2 || res.Commits[0].Subject != "c" {
		t.Fatalf("graph = %+v", res)
	}
	if res := (Git{}).Graph(context.Background(), r.dir, 4); res.Truncated || len(res.Commits) != 4 {
		t.Fatalf("exact fit = %+v", res)
	}
}

func TestGraphWithoutCommits(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", "-b", "main", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	res := Git{}.Graph(context.Background(), dir, 10)
	if res.Error != "" || len(res.Commits) != 0 || len(res.Refs) != 0 {
		t.Fatalf("graph = %+v", res)
	}
}

func TestGraphErrors(t *testing.T) {
	if res := (Git{}).Graph(context.Background(), "", 10); res.Error == "" {
		t.Fatal("want a note without repo_path")
	}
	if res := (Git{}).Graph(context.Background(), t.TempDir(), 10); res.Error == "" {
		t.Fatal("want a note outside a repository")
	}
}

func TestWebURL(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:owner/repo.git":          "https://github.com/owner/repo",
		"git@github.com:owner/repo":              "https://github.com/owner/repo",
		"https://github.com/owner/repo.git":      "https://github.com/owner/repo",
		"https://github.com/owner/repo/":         "https://github.com/owner/repo",
		"https://user@github.com/owner/repo.git": "https://github.com/owner/repo",
		"ssh://git@github.com/owner/repo.git":    "https://github.com/owner/repo",
		"ssh://git@github.com:22/owner/repo.git": "https://github.com/owner/repo",
		"/srv/git/repo.git":                      "",
		"file:///srv/git/repo.git":               "",
		"":                                       "",
	} {
		if got := webURL(in); got != want {
			t.Errorf("webURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGraphWebURL(t *testing.T) {
	r := newRepo(t)
	if res := (Git{}).Graph(context.Background(), r.dir, 10); res.WebURL != "" || res.Error != "" {
		t.Fatalf("no origin = %+v", res)
	}
	r.git("remote", "add", "origin", "git@github.com:owner/repo.git")
	if res := (Git{}).Graph(context.Background(), r.dir, 10); res.WebURL != "https://github.com/owner/repo" {
		t.Fatalf("web url = %q", res.WebURL)
	}
}

func TestGraphTagsResolveToCommits(t *testing.T) {
	r := newRepo(t)
	base := r.git("rev-parse", "HEAD")
	r.git("tag", "light")
	head := r.commit("release work")
	r.git("tag", "-a", "-m", "release", "v1.0")

	res := Git{}.Graph(context.Background(), r.dir, 10)
	if res.Error != "" {
		t.Fatalf("graph = %+v", res)
	}
	got := map[string]string{}
	for _, tag := range res.Tags {
		got[tag.Name] = tag.SHA
	}
	// The annotated tag points at the commit, not at its own object.
	if len(got) != 2 || got["light"] != base || got["v1.0"] != head {
		t.Fatalf("tags = %+v", res.Tags)
	}
}

func TestGraphWithoutTags(t *testing.T) {
	r := newRepo(t)
	if res := (Git{}).Graph(context.Background(), r.dir, 10); res.Tags == nil || len(res.Tags) != 0 {
		t.Fatalf("tags = %#v", res.Tags)
	}
}
