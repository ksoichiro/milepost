package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
)

func TestBuildPreventionDraft(t *testing.T) {
	t.Parallel()
	const sha = "1111111111111111111111111111111111111111"
	task := []model.ProjectBranchTask{{DisplayID: "MOD-3", Title: "Add the thing"}}
	many := make([]string, 205)
	for i := range many {
		many[i] = fmt.Sprintf("internal/f%03d.go", i)
	}
	tests := []struct {
		name        string
		src         preventionSource
		wantTitle   string
		wantRelated []string
		contains    []string
		excludes    []string
	}{
		{
			name: "task and note",
			src: preventionSource{SHA: sha, Subject: "Merge pull request #7 from o/feat", Branch: "feat",
				Tasks: task, Note: "broke the build", InstructionPatterns: model.DefaultInstructionPaths, Files: []string{"web/a.ts", "CLAUDE.md", "internal/a.go", "docs/x.md"}},
			wantTitle:   "Prevent: Add the thing",
			wantRelated: []string{"MOD-3"},
			contains: []string{
				"- Merge commit: `" + sha + "`",
				"- Branch: `feat`",
				"- Task: MOD-3 Add the thing",
				"## Note\n\nbroke the build\n",
				// Grouped in the kind order of the merged list.
				"### instruction\n\n- `CLAUDE.md`\n\n### docs\n\n- `docs/x.md`\n\n### web\n\n- `web/a.ts`\n\n### go\n\n- `internal/a.go`\n",
				"## What should have caught this\n\n- Lint:\n- Test:\n- Type check:\n- Instruction:\n",
			},
		},
		{
			name:        "no task and no note",
			src:         preventionSource{SHA: sha, Subject: "Merge branch 'untracked'", Files: []string{"x.txt"}},
			wantTitle:   "Prevent: Merge branch 'untracked'",
			wantRelated: []string{},
			contains:    []string{"### other\n\n- `x.txt`\n"},
			excludes:    []string{"## Note", "- Task:", "- Branch:"},
		},
		{
			name:        "more than 200 files",
			src:         preventionSource{SHA: sha, Subject: "big", Tasks: task, Files: many},
			wantTitle:   "Prevent: Add the thing",
			wantRelated: []string{"MOD-3"},
			contains:    []string{"- `internal/f199.go`\n- and 5 more\n"},
			excludes:    []string{"internal/f200.go"},
		},
		{
			name: "japanese",
			src: preventionSource{SHA: sha, Subject: "s", Tasks: task, Note: "n", Files: []string{"a.go"},
				Language: "Japanese"},
			wantTitle:   "再発防止: Add the thing",
			wantRelated: []string{"MOD-3"},
			contains:    []string{"- マージコミット: `" + sha + "`", "- タスク: MOD-3 Add the thing", "## メモ\n\nn\n", "## 変更ファイル", "## 何で防げたか"},
			excludes:    []string{"What should have caught this"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := buildPreventionDraft(tc.src)
			if got.Title != tc.wantTitle {
				t.Errorf("title = %q, want %q", got.Title, tc.wantTitle)
			}
			if !reflect.DeepEqual(got.RelatedTo, tc.wantRelated) {
				t.Errorf("related = %v, want %v", got.RelatedTo, tc.wantRelated)
			}
			for _, s := range tc.contains {
				if !strings.Contains(got.Body, s) {
					t.Errorf("body lacks %q:\n%s", s, got.Body)
				}
			}
			for _, s := range tc.excludes {
				if strings.Contains(got.Body, s) {
					t.Errorf("body has %q:\n%s", s, got.Body)
				}
			}
			if !strings.HasSuffix(got.Body, "\n") {
				t.Errorf("body does not end with a newline")
			}
		})
	}
}

func TestDraftJapanese(t *testing.T) {
	t.Parallel()
	for lang, want := range map[string]bool{
		"Japanese": true, "japanese": true, "ja": true, "ja-JP": true, "日本語": true,
		"English": false, "": false, "Javanese": false,
	} {
		if got := draftJapanese(lang); got != want {
			t.Errorf("draftJapanese(%q) = %v, want %v", lang, got, want)
		}
	}
}

// draftGit confirms reviewSHA as a merge of main and reads it.
type draftGit struct {
	reviewGit
	commit gitstate.MergedResult
	read   string
}

func (f *draftGit) MergeCommit(_ context.Context, _ string, sha string) gitstate.MergedResult {
	f.read = sha
	return f.commit
}

func TestMergedPreventionDraft(t *testing.T) {
	t.Parallel()
	s, _, repo := newReviewStore(t)
	fake := &draftGit{
		reviewGit: reviewGit{merges: map[string]string{reviewSHA[:7]: reviewSHA}},
		commit: gitstate.MergedResult{Commits: []gitstate.MergedCommit{
			{SHA: reviewSHA, Subject: "Merge branch 'rules'", Files: []string{"CLAUDE.md"}},
		}},
	}
	s.SetGitState(fake)
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "rules task"})
	if _, err := s.RecordBranch(t.Context(), "me", mustDisplayID(t, "MOD-1"), model.RecordBranchInput{Branch: "rules"}); err != nil {
		t.Fatal(err)
	}
	lang := "Japanese"
	if _, err := s.UpdateProject(t.Context(), "me", "MOD", model.UpdateProjectInput{RefineLanguage: &lang}); err != nil {
		t.Fatal(err)
	}

	got, err := s.MergedPreventionDraft(t.Context(), "MOD", reviewSHA[:7], "the note", "English")
	if err != nil {
		t.Fatal(err)
	}
	if fake.read != reviewSHA || fake.repo != repo {
		t.Fatalf("read %q in %q", fake.read, fake.repo)
	}
	if got.Title != "再発防止: rules task" || !reflect.DeepEqual(got.RelatedTo, []string{"MOD-1"}) ||
		!strings.Contains(got.Body, "- ブランチ: `rules`") || !strings.Contains(got.Body, "the note") ||
		!strings.Contains(got.Body, "### instruction\n\n- `CLAUDE.md`") {
		t.Fatalf("draft = %+v", got)
	}

	// The server default applies when the project sets no language.
	empty := ""
	if _, err := s.UpdateProject(t.Context(), "me", "MOD", model.UpdateProjectInput{RefineLanguage: &empty}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.MergedPreventionDraft(t.Context(), "MOD", reviewSHA[:7], "", "English"); err != nil || got.Title != "Prevent: rules task" {
		t.Fatalf("default language: %+v, %v", got, err)
	}

	if _, err := s.MergedPreventionDraft(t.Context(), "MOD", "abcdef0", "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not a merge: err = %v", err)
	}
	fake.commit = gitstate.MergedResult{Error: "git failed"}
	if _, err := s.MergedPreventionDraft(t.Context(), "MOD", reviewSHA[:7], "", ""); err == nil || !strings.Contains(err.Error(), "git failed") {
		t.Fatalf("git note: err = %v", err)
	}
}
