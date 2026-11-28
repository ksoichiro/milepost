package gitstate

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// commitFile commits one file with the given path and content.
func (r *repo) commitFile(path, content string) {
	r.t.Helper()
	full := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", path)
	r.git("commit", "-q", "-m", "change "+path)
}

var wide = struct{ since, until time.Time }{time.Unix(0, 0), time.Now().Add(time.Hour)}

func TestMergedListsOnlyMergeCommits(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	r.commitFile("CLAUDE.md", "a\nb\n")
	r.commitFile("web/x.ts", "c\n")
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--no-ff", "-m", "Merge branch 'feat'", "feat")
	merge := r.git("rev-parse", "HEAD")
	// A squash merge is a plain commit with one parent.
	r.git("checkout", "-q", "-b", "sq")
	r.commit("sq work")
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--squash", "sq")
	r.git("commit", "-q", "-m", "squashed sq")
	// A fast-forward adds no merge commit either.
	r.git("checkout", "-q", "-b", "ff")
	r.commit("ff work")
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--ff-only", "ff")

	res := Git{}.Merged(context.Background(), r.dir, wide.since, wide.until)
	if res.Error != "" || len(res.Commits) != 1 {
		t.Fatalf("result = %+v", res)
	}
	c := res.Commits[0]
	if c.SHA != merge || c.Subject != "Merge branch 'feat'" || c.MergedAt.IsZero() {
		t.Fatalf("commit = %+v", c)
	}
	if c.FileCount != 2 || c.Additions != 3 || c.Deletions != 0 {
		t.Fatalf("size = %+v", c)
	}
	if !slices.Equal(c.Files, []string{"CLAUDE.md", "web/x.ts"}) {
		t.Fatalf("files = %v", c.Files)
	}
}

func TestMergedSHAsMatchesMerged(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	r.commitFile("a.txt", "a\n")
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--no-ff", "-m", "Merge branch 'feat'", "feat")
	merge := r.git("rev-parse", "HEAD")

	got, err := Git{}.MergedSHAs(context.Background(), r.dir, wide.since, wide.until)
	if err != nil || !slices.Equal(got, []string{merge}) {
		t.Fatalf("shas = %v, err = %v, want [%s]", got, err, merge)
	}
	none, err := Git{}.MergedSHAs(context.Background(), r.dir, time.Unix(0, 0), time.Unix(1, 0))
	if err != nil || len(none) != 0 {
		t.Fatalf("out of range = %v, err = %v", none, err)
	}
	if got, err := (Git{}).MergedSHAs(context.Background(), "", wide.since, wide.until); err != nil || got != nil {
		t.Fatalf("no repo = %v, err = %v", got, err)
	}
}

func TestMergedRangeIsByCommitterDate(t *testing.T) {
	r := newRepo(t)
	r.feature("old")
	r.feature("new")
	t.Setenv("GIT_COMMITTER_DATE", "2026-11-20T12:00:00+00:00")
	r.git("merge", "-q", "--no-ff", "-m", "merge old", "old")
	t.Setenv("GIT_COMMITTER_DATE", "2026-11-22T12:00:00+00:00")
	r.git("merge", "-q", "--no-ff", "-m", "merge new", "new")

	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	subjects := func(since, until string) []string {
		res := Git{}.Merged(context.Background(), r.dir, at(since), at(until))
		if res.Error != "" {
			t.Fatal(res.Error)
		}
		var out []string
		for _, c := range res.Commits {
			out = append(out, c.Subject)
		}
		return out
	}
	if got := subjects("2026-11-20T12:00:00Z", "2026-11-22T12:00:00Z"); !slices.Equal(got, []string{"merge new", "merge old"}) {
		t.Fatalf("both edges = %v", got)
	}
	if got := subjects("2026-11-21T00:00:00Z", "2026-11-22T23:59:59Z"); !slices.Equal(got, []string{"merge new"}) {
		t.Fatalf("later day = %v", got)
	}
	if got := subjects("2026-11-23T00:00:00Z", "2026-11-23T23:59:59Z"); len(got) != 0 {
		t.Fatalf("after = %v", got)
	}
}

func TestMergedNotes(t *testing.T) {
	if res := (Git{}).Merged(context.Background(), "", wide.since, wide.until); res.Error == "" {
		t.Fatal("empty repo path must be a note")
	}
	if res := (Git{}).Merged(context.Background(), t.TempDir(), wide.since, wide.until); res.Error == "" || len(res.Commits) != 0 {
		t.Fatalf("not a repository: %+v", res)
	}
}

func TestMainMerge(t *testing.T) {
	r := newRepo(t)
	base := r.git("rev-parse", "HEAD")
	r.feature("feat")
	r.git("merge", "-q", "--no-ff", "-m", "Merge branch 'feat'", "feat")
	merge := r.git("rev-parse", "HEAD")
	// A merge inside a side branch is not on the first-parent line of main.
	r.git("checkout", "-q", "-b", "side")
	r.git("checkout", "-q", "-b", "inner")
	r.commit("inner work")
	r.git("checkout", "-q", "side")
	r.git("merge", "-q", "--no-ff", "-m", "inner into side", "inner")
	inner := r.git("rev-parse", "HEAD")
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--no-ff", "-m", "Merge branch 'side'", "side")

	ctx := context.Background()
	tests := []struct {
		name, rev, want string
	}{
		{"full sha", merge, merge},
		{"abbreviated", merge[:10], merge},
		{"upper case", strings.ToUpper(merge), merge},
		{"single parent", base, ""},
		{"side branch merge", inner, ""},
		{"unknown", strings.Repeat("0", 40), ""},
		{"ref name", "main", ""},
		{"too short", merge[:3], ""},
		{"rev syntax", merge + "^1", ""},
	}
	for _, tc := range tests {
		got, err := Git{}.MainMerge(ctx, r.dir, tc.rev)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v, want %q", tc.name, got, err, tc.want)
		}
	}
	if got, err := (Git{}).MainMerge(ctx, t.TempDir(), merge); err != nil || got != "" {
		t.Errorf("not a repository: got %q, %v", got, err)
	}
	if got, err := (Git{}).MainMerge(ctx, "", merge); err != nil || got != "" {
		t.Errorf("no repo path: got %q, %v", got, err)
	}
}

func TestMergeCommit(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	r.commitFile("docs/a.md", "a\n")
	r.commitFile("x.go", "b\nc\n")
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--no-ff", "-m", "Merge branch 'feat'", "feat")
	merge := r.git("rev-parse", "HEAD")
	r.git("remote", "add", "origin", "git@github.com:o/r.git")

	res := Git{}.MergeCommit(context.Background(), r.dir, merge)
	if res.Error != "" || len(res.Commits) != 1 {
		t.Fatalf("result = %+v", res)
	}
	c := res.Commits[0]
	if c.SHA != merge || c.Subject != "Merge branch 'feat'" || c.MergedAt.IsZero() {
		t.Fatalf("commit = %+v", c)
	}
	if c.FileCount != 2 || c.Additions != 3 || !slices.Equal(c.Files, []string{"docs/a.md", "x.go"}) {
		t.Fatalf("diff = %+v", c)
	}
	if res.WebURL != "https://github.com/o/r" {
		t.Fatalf("web url = %q", res.WebURL)
	}
	if res := (Git{}).MergeCommit(context.Background(), r.dir, strings.Repeat("0", 40)); res.Error == "" || len(res.Commits) != 0 {
		t.Fatalf("unknown commit: %+v", res)
	}
	if res := (Git{}).MergeCommit(context.Background(), "", merge); res.Error == "" {
		t.Fatal("empty repo path must be a note")
	}
}

func TestCommitDate(t *testing.T) {
	r := newRepo(t)
	r.feature("feat")
	r.git("merge", "-q", "--no-ff", "-m", "Merge branch 'feat'", "feat")
	merge := r.git("rev-parse", "HEAD")
	ctx := context.Background()

	got, err := Git{}.CommitDate(ctx, r.dir, merge[:10])
	if err != nil || got.IsZero() || time.Since(got) > time.Hour {
		t.Fatalf("CommitDate = %v, %v", got, err)
	}
	for _, rev := range []string{"main", merge + "^1", "", strings.Repeat("0", 40)} {
		if got, err := (Git{}).CommitDate(ctx, r.dir, rev); err == nil {
			t.Errorf("rev %q: got %v, want an error", rev, got)
		}
	}
	if _, err := (Git{}).CommitDate(ctx, "", merge); err == nil {
		t.Error("no repo path: want an error")
	}
}
