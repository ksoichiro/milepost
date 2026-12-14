package model

import (
	"os"
	"slices"
	"testing"
)

func TestClassifyChange(t *testing.T) {
	cases := []struct {
		name  string
		files []string
		want  ChangeKind
	}{
		{"empty", nil, ChangeNone},
		{"docs only", []string{"docs/a/b.md", "README.md", "deploy/README.md"}, ChangeDocs},
		{"github templates", []string{".github/ISSUE_TEMPLATE/bug_report.md", ".github/PULL_REQUEST_TEMPLATE.md"}, ChangeDocs},
		{"other github file is code", []string{".github/dependabot.yml"}, ChangeCode},
		{"tests only", []string{"internal/x/x_test.go", "web/src/a.test.tsx", "web/src/b.test.ts", "web/e2e/c.spec.ts", "internal/x/testdata/f.json"}, ChangeTests},
		{"docs and tests", []string{"docs/a.md", "x_test.go"}, ChangeDocsTests},
		{"code", []string{"internal/x/x.go"}, ChangeCode},
		{"code with tests", []string{"internal/x/x.go", "internal/x/x_test.go"}, ChangeCode},
		{"code with docs", []string{"docs/a.md", "main.go"}, ChangeCode},
		{"unclassifiable is code", []string{"Makefile"}, ChangeCode},
		{"nested md is not a root doc", []string{"web/README.md"}, ChangeCode},
		{"other deploy file is code", []string{"deploy/fuda.plist"}, ChangeCode},
		{"leading dot slash", []string{"./docs/a.md"}, ChangeDocs},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ClassifyChange(c.files); got != c.want {
				t.Fatalf("ClassifyChange(%v) = %q, want %q", c.files, got, c.want)
			}
		})
	}
}

func TestParseNumstat(t *testing.T) {
	out := "3\t1\ta.go\n10\t0\tb.md\n-\t-\timg.png\n"
	got := ParseNumstat(out)
	if want := (DiffSize{Files: 3, Lines: 14}); got != want {
		t.Fatalf("ParseNumstat = %+v, want %+v", got, want)
	}
	if got := ParseNumstat(""); got != (DiffSize{}) {
		t.Fatalf("empty = %+v", got)
	}
}

func TestDiffLimits(t *testing.T) {
	if DiffLimitDocsTests != (DiffLimit{Files: 20, Lines: 500}) || DiffLimitCode != (DiffLimit{Files: 15, Lines: 300}) {
		t.Fatalf("limits drifted from the design: %+v %+v", DiffLimitDocsTests, DiffLimitCode)
	}
}

// The workflow cannot call Go, so this keeps its paths-ignore equal to the
// documentation definition.
func TestCIPathsIgnoreMatchesDocPatterns(t *testing.T) {
	b, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	got := PathsIgnoreFromWorkflow(string(b))
	want := slices.Clone(DocPatterns)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("ci.yml paths-ignore = %v, DocPatterns = %v: update both together", got, want)
	}
}

func TestPathsIgnoreFromWorkflow(t *testing.T) {
	in := "on:\n  push:\n    paths-ignore:\n      - \"a/**\"\n      - b\n    branches: [main]\n  pull_request:\n    paths-ignore:\n      - \"a/**\"\n"
	if got := PathsIgnoreFromWorkflow(in); !slices.Equal(got, []string{"a/**"}) {
		t.Fatalf("got %v", got)
	}
}
