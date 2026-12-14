package model

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ChangeKind says what a set of changed files consists of.
type ChangeKind string

const (
	// ChangeNone is an empty file list.
	ChangeNone ChangeKind = "none"
	// ChangeDocs means every file is documentation.
	ChangeDocs ChangeKind = "docs"
	// ChangeTests means every file is a test file.
	ChangeTests ChangeKind = "tests"
	// ChangeDocsTests means documentation and tests only, with both present.
	ChangeDocsTests ChangeKind = "docs_tests"
	// ChangeCode means at least one file is neither documentation nor a test.
	ChangeCode ChangeKind = "code"
)

// DocPatterns are the files a documentation-only change may touch. It is the
// single definition: the "documentation-only" list in AGENTS.md is written for
// humans and the `paths-ignore` of .github/workflows/ci.yml is checked against
// it by a test, since a workflow file cannot call Go.
var DocPatterns = []string{"docs/**", "*.md", "deploy/README.md", ".github/ISSUE_TEMPLATE/**", ".github/PULL_REQUEST_TEMPLATE.md"}

// TestPatterns are the files that only test code.
var TestPatterns = []string{"**/*_test.go", "**/*.test.ts", "**/*.test.tsx", "web/e2e/**", "**/testdata/**"}

func matchesAny(patterns []string, f string) bool {
	for _, p := range patterns {
		if globRegexp(p).MatchString(f) {
			return true
		}
	}
	return false
}

// IsDocFile reports whether the slash-separated, repository-relative path is
// documentation.
func IsDocFile(f string) bool { return matchesAny(DocPatterns, cleanChangedPath(f)) }

// IsTestFile reports whether the path is a test file.
func IsTestFile(f string) bool { return matchesAny(TestPatterns, cleanChangedPath(f)) }

func cleanChangedPath(f string) string {
	return strings.TrimPrefix(filepath.ToSlash(f), "./")
}

// ClassifyChange classifies the changed files of a branch or pull request. A
// file that is neither documentation nor a test counts as code, so one
// production file next to any number of tests makes the whole change code.
// Instruction files are not handled here: callers screen them out first.
func ClassifyChange(files []string) ChangeKind {
	if len(files) == 0 {
		return ChangeNone
	}
	var docs, tests bool
	for _, f := range files {
		switch {
		case IsDocFile(f):
			docs = true
		case IsTestFile(f):
			tests = true
		default:
			return ChangeCode
		}
	}
	switch {
	case docs && tests:
		return ChangeDocsTests
	case docs:
		return ChangeDocs
	default:
		return ChangeTests
	}
}

// DiffSize is how large a change is: files touched and lines added plus
// removed.
type DiffSize struct {
	Files int `json:"files"`
	Lines int `json:"lines"`
}

// DiffLimit is the largest change an auto-merge stage accepts.
type DiffLimit struct {
	Files int
	Lines int
}

// Initial limits of the gated auto-merge. Adjust them once real data exists.
var (
	// DiffLimitDocsTests applies to documentation and test changes (stage 1).
	DiffLimitDocsTests = DiffLimit{Files: 20, Lines: 500}
	// DiffLimitCode applies to code changes (stage 2).
	DiffLimitCode = DiffLimit{Files: 15, Lines: 300}
)

// ParseNumstat sums the output of `git diff --numstat`. A binary file has "-"
// instead of counts: it counts as a file and adds no lines, because a line
// count means nothing for it.
func ParseNumstat(out string) DiffSize {
	var s DiffSize
	for _, line := range strings.Split(out, "\n") {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) < 3 {
			continue
		}
		s.Files++
		for _, n := range fields[:2] {
			if v, err := strconv.Atoi(n); err == nil {
				s.Lines += v
			}
		}
	}
	return s
}

// ciPathsIgnoreRe finds the quoted entries of the `paths-ignore` lists.
var ciPathsIgnoreRe = regexp.MustCompile(`(?m)^\s+- "([^"]+)"\s*$`)

// PathsIgnoreFromWorkflow returns the sorted, de-duplicated `paths-ignore`
// entries of a GitHub Actions workflow, read as text because the project has no
// YAML dependency. The entries must be double-quoted list items.
func PathsIgnoreFromWorkflow(workflow string) []string {
	var out []string
	inBlock := false
	for _, line := range strings.Split(workflow, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "paths-ignore:"):
			inBlock = true
		case inBlock && ciPathsIgnoreRe.MatchString(line):
			out = append(out, ciPathsIgnoreRe.FindStringSubmatch(line)[1])
		case inBlock:
			inBlock = false
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
