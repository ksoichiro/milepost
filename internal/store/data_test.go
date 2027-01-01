package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/snapshot"
)

// dataFixture builds two projects with milestones, nested tasks, comments,
// activity, a relation, a waiting task and an archived project.
func dataFixture(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	ctx := t.Context()
	mustProject(t, s, "AAA")
	mustProject(t, s, "BBB")
	mustMilestone(t, s, "AAA", "v1")
	body, prio, ms := "searchable body", "P1", "v1"
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "parent", Body: &body, Priority: &prio, Milestone: &ms})
	parent := "AAA-1"
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "child", Parent: &parent})
	mustTask(t, s, "BBB", model.CreateTaskInput{Title: "other"})
	if _, err := s.CreateLabel(ctx, "me", "AAA", model.CreateLabelInput{Name: "bug", Color: "#d73a4a", Description: "broken"}); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, s, "AAA-1", model.UpdateTaskInput{Labels: &[]string{"bug"}})
	if _, err := s.AddComment(ctx, "agent-1", mustDisplayID(t, "AAA-1"), model.CreateCommentInput{Body: "uniquecommentword"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkPullRequest(ctx, "agent-1", mustDisplayID(t, "AAA-1"),
		model.LinkPullRequestInput{URL: prURL, Branch: "feat/x", AgentID: "ag-1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkTasks(ctx, "me", mustDisplayID(t, "AAA-2"), mustDisplayID(t, "BBB-1"), "related"); err != nil {
		t.Fatal(err)
	}
	done := "Done"
	mustUpdate(t, s, "AAA-2", model.UpdateTaskInput{Status: &done})
	waiting := "Waiting"
	mustUpdate(t, s, "BBB-1", model.UpdateTaskInput{Status: &waiting})
	archived := true
	if _, err := s.UpdateProject(ctx, "me", "BBB", model.UpdateProjectInput{Archived: &archived}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestExportImportRoundTrip(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	want, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(want.Projects) != 2 || len(want.Relations) != 1 || want.Projects[1].ArchivedAt == nil {
		t.Fatalf("unexpected export: %d projects, %d relations", len(want.Projects), len(want.Relations))
	}
	if len(want.Projects[0].Labels) != 1 || len(want.Projects[0].Tasks[0].Labels) != 1 {
		t.Fatal("export is missing labels")
	}
	if len(want.Projects[0].Tasks[0].Comments) != 1 || len(want.Projects[0].Tasks[1].Activity) == 0 {
		t.Fatal("export is missing comments or activity")
	}

	// Go through JSON so the wire format is part of the round trip.
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var decoded model.Snapshot
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}

	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &decoded); err != nil {
		t.Fatalf("Import: %v", err)
	}
	got, err := dst.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got.ExportedAt = want.ExportedAt
	if !reflect.DeepEqual(got, want) {
		gb, _ := json.MarshalIndent(got, "", " ")
		wb, _ := json.MarshalIndent(want, "", " ")
		t.Errorf("round trip differs\ngot:  %s\nwant: %s", gb, wb)
	}

	hits, err := dst.SearchTasks(t.Context(), "uniquecommentword", 0)
	if err != nil || len(hits) != 1 || hits[0].Task.DisplayID != "AAA-1" {
		t.Errorf("search after import = %+v, %v", hits, err)
	}
	// The counter continues after the imported numbers.
	nt, err := dst.CreateTask(t.Context(), "me", "AAA", model.CreateTaskInput{Title: "next"})
	if err != nil || nt.Number != 3 {
		t.Errorf("CreateTask after import = %+v, %v", nt, err)
	}
}

// The source reads the tasks while it is used, can be read again, and does not
// see what is written meanwhile.
func TestExportStreamReadsOneState(t *testing.T) {
	t.Parallel()
	s := dataFixture(t)
	want, err := s.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = s.ExportStream(t.Context(), func(src snapshot.Source) error {
		for _, p := range src.Head().Projects {
			if len(p.Tasks) != 0 {
				t.Errorf("head of %s has %d tasks", p.Prefix, len(p.Tasks))
			}
		}
		for range 2 {
			tasks := make([][]model.TaskSnapshot, len(want.Projects))
			if err := src.EachTask(func(i int, task *model.TaskSnapshot) error {
				tasks[i] = append(tasks[i], *task)
				return nil
			}); err != nil {
				return err
			}
			for i, p := range want.Projects {
				if !reflect.DeepEqual(tasks[i], p.Tasks) {
					t.Errorf("tasks of %s = %+v, want %+v", p.Prefix, tasks[i], p.Tasks)
				}
			}
			mustTask(t, s, "AAA", model.CreateTaskInput{Title: "written meanwhile"})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// failingSource fails in the given pass over the tasks, after the first one.
type failingSource struct {
	snapshot.Source
	pass, failIn int
}

var errSource = errors.New("read failed")

func (f *failingSource) EachTask(fn func(int, *model.TaskSnapshot) error) error {
	f.pass++
	n := 0
	return f.Source.EachTask(func(i int, t *model.TaskSnapshot) error {
		if n++; n == 2 && f.pass == f.failIn {
			return errSource
		}
		return fn(i, t)
	})
}

func TestImportSourceFailureWritesNothing(t *testing.T) {
	t.Parallel()
	snap, err := dataFixture(t).Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, pass := range []int{1, 2} {
		dst := newTestStore(t)
		err := dst.ImportSource(t.Context(), &failingSource{Source: snapshot.FromModel(snap), failIn: pass})
		if !errors.Is(err, errSource) {
			t.Errorf("pass %d: err = %v", pass, err)
		}
		for _, table := range []string{"projects", "tasks", "comments", "tasks_fts"} {
			var n int
			if err := dst.DB().QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
				t.Errorf("pass %d: %s has %d rows, %v", pass, table, n, err)
			}
		}
	}
}

func TestImportNonEmptyRejected(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	mustProject(t, dst, "ZZZ")
	if err := dst.Import(t.Context(), snap); !errors.Is(err, ErrConflict) {
		t.Fatalf("Import into non-empty = %v, want ErrConflict", err)
	}
	var n int
	if err := dst.DB().QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&n); err != nil || n != 1 {
		t.Errorf("project count = %d, %v; want 1", n, err)
	}
}

func TestImportInvalidSnapshots(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	cases := map[string]func(s *model.Snapshot){
		"version":          func(s *model.Snapshot) { s.Version = 4 },
		"duplicate prefix": func(s *model.Snapshot) { s.Projects[1].Prefix = s.Projects[0].Prefix },
		"duplicate id":     func(s *model.Snapshot) { s.Projects[1].ID = s.Projects[0].ID },
		"foreign status": func(s *model.Snapshot) {
			s.Projects[0].Tasks[0].StatusID = s.Projects[1].Statuses[0].ID
		},
		"unknown parent": func(s *model.Snapshot) {
			p := "nope"
			s.Projects[0].Tasks[1].ParentID = &p
		},
		"unknown milestone": func(s *model.Snapshot) {
			m := "nope"
			s.Projects[0].Tasks[0].MilestoneID = &m
		},
		"relation to unknown task": func(s *model.Snapshot) { s.Relations[0].TaskBID = "zzzz" },
		"pull request of another task": func(s *model.Snapshot) {
			s.Projects[0].Tasks[0].PullRequests[0].TaskID = s.Projects[0].Tasks[1].ID
		},
		"pull request url not normalized": func(s *model.Snapshot) {
			s.Projects[0].Tasks[0].PullRequests[0].URL += "/files"
		},
		"pull request number mismatch": func(s *model.Snapshot) {
			s.Projects[0].Tasks[0].PullRequests[0].Number = 99
		},
		"duplicate pull request url": func(s *model.Snapshot) {
			t := &s.Projects[0].Tasks[0]
			dup := t.PullRequests[0]
			dup.ID = "dup-pr"
			t.PullRequests = append(t.PullRequests, dup)
		},
		"next number too low": func(s *model.Snapshot) { s.Projects[0].NextTaskNumber = 2 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			snap, err := src.Export(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			mutate(snap)
			dst := newTestStore(t)
			if err := dst.Import(t.Context(), snap); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Import = %v, want ErrInvalid", err)
			}
			var n int
			if err := dst.DB().QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&n); err != nil || n != 0 {
				t.Errorf("project count = %d, %v; want 0", n, err)
			}
		})
	}
}

func TestExportEmptyHasNonNilSlices(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	snap, err := s.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(snap)
	if !strings.Contains(string(b), `"projects":[]`) || !strings.Contains(string(b), `"relations":[]`) {
		t.Errorf("empty export JSON = %s", b)
	}
}

func TestBackupCreatesReadableCopy(t *testing.T) {
	t.Parallel()
	s := dataFixture(t)
	dir := t.TempDir() + "/nested/backups"
	path, err := s.Backup(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, dir+"/milepost-") || !strings.HasSuffix(path, ".db") {
		t.Errorf("backup path = %q", path)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&n); err != nil || n != 2 {
		t.Errorf("backup project count = %d, %v; want 2", n, err)
	}
}

// A prefix becomes a directory name in the Markdown export, so an import must
// not let one in that the API would have refused.
func TestImportRejectsInvalidPrefix(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	snap.Projects[0].Prefix = "../x"
	dst := newTestStore(t)
	err = dst.Import(t.Context(), snap)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("Import = %v, want ErrInvalid", err)
	}
	if !strings.Contains(err.Error(), "../x") {
		t.Errorf("error %q does not name the prefix", err)
	}
	var n int
	if err := dst.DB().QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&n); err != nil || n != 0 {
		t.Errorf("project count = %d, %v; want 0", n, err)
	}
}

func TestExportImportCarriesRefineFields(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	dir := t.TempDir()
	if _, err := src.CreateProject(t.Context(), "me", model.CreateProjectInput{
		Prefix: "AAA", Name: "a", RepoPath: ptr(dir), RefineLanguage: ptr("English"),
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Version != 3 {
		t.Fatalf("version = %d, want 3", snap.Version)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath == nil || *p.RepoPath != dir || p.RefineLanguage == nil || *p.RefineLanguage != "English" {
		t.Fatalf("imported repo_path=%v refine_language=%v", p.RepoPath, p.RefineLanguage)
	}
}

func TestImportVersion1Snapshot(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	// Strip the version 2 fields so the fixture matches what an older build wrote.
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	raw["version"] = 1
	for _, p := range raw["projects"].([]any) {
		delete(p.(map[string]any), "repo_path")
		delete(p.(map[string]any), "refine_language")
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	var v1 model.Snapshot
	if err := json.Unmarshal(b, &v1); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &v1); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath != nil || p.RefineLanguage != nil {
		t.Fatalf("v1 import: repo_path=%v refine_language=%v, want nil", p.RepoPath, p.RefineLanguage)
	}
}

func TestImportDoesNotCheckRepoPath(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	snap.Projects[0].RepoPath = ptr("/nonexistent/x")
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatalf("import: %v", err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath == nil || *p.RepoPath != "/nonexistent/x" {
		t.Fatalf("repo_path = %v", p.RepoPath)
	}
}

func TestExportImportCarriesPullRequests(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	prs := snap.Projects[0].Tasks[0].PullRequests
	if len(prs) != 1 || prs[0].URL != prURL || prs[0].Branch != "feat/x" || prs[0].AgentID != "ag-1" || prs[0].Actor != "agent-1" {
		t.Fatalf("exported PRs = %+v", prs)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	got, err := dst.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Projects[0].Tasks[0].PullRequests, prs) {
		t.Fatalf("imported PRs = %+v, want %+v", got.Projects[0].Tasks[0].PullRequests, prs)
	}
}

func TestImportVersion2SnapshotWithoutPullRequests(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	raw["version"] = 2
	for _, p := range raw["projects"].([]any) {
		for _, task := range p.(map[string]any)["tasks"].([]any) {
			delete(task.(map[string]any), "pull_requests")
		}
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	var v2 model.Snapshot
	if err := json.Unmarshal(b, &v2); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &v2); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := dst.DB().QueryRow(`SELECT COUNT(*) FROM pull_requests`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("pull_requests = %d, %v; want 0", n, err)
	}
}

func TestImportWithoutRefineAutoApply(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, p := range raw["projects"].([]any) {
		delete(p.(map[string]any), "refine_auto_apply")
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	var old model.Snapshot
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &old); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if !p.RefineAutoApply {
		t.Fatal("a snapshot without refine_auto_apply must import as true")
	}
}

func TestRoundTripKeepsRefineAutoApplyFalse(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	if _, err := src.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RefineAutoApply: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if p.RefineAutoApply {
		t.Fatal("false must survive an export and import")
	}
}

func TestExportImportKeepsRefineAutoStart(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	if _, err := src.CreateProject(t.Context(), "me", model.CreateProjectInput{
		Prefix: "AAA", Name: "a", RepoPath: ptr(t.TempDir()), RefineAutoStart: ptr(true),
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if !p.RefineAutoStart {
		t.Fatal("imported RefineAutoStart = false, want true")
	}
}

func TestExportImportKeepsAgentAutoStart(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	if _, err := src.CreateProject(t.Context(), "me", model.CreateProjectInput{
		Prefix: "AAA", Name: "a", RepoPath: ptr(t.TempDir()), AgentAutoStart: ptr(true), AgentAutoStartUnblocked: ptr(true),
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if !p.AgentAutoStart {
		t.Fatal("imported AgentAutoStart = false, want true")
	}
	if !p.AgentAutoStartUnblocked {
		t.Fatal("imported AgentAutoStartUnblocked = false, want true")
	}
}

func TestExportImportKeepsAgentLocalFiles(t *testing.T) {
	t.Parallel()
	for name, list := range map[string][]string{"custom": {"x.md", "dir/*.json"}, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			src := dataFixture(t)
			if _, err := src.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AgentLocalFiles: &list}); err != nil {
				t.Fatal(err)
			}
			snap, err := src.Export(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(snap)
			if err != nil {
				t.Fatal(err)
			}
			var back model.Snapshot
			if err := json.Unmarshal(b, &back); err != nil {
				t.Fatal(err)
			}
			dst := newTestStore(t)
			if err := dst.Import(t.Context(), &back); err != nil {
				t.Fatal(err)
			}
			p, err := dst.GetProject(t.Context(), "AAA")
			if err != nil {
				t.Fatal(err)
			}
			if p.AgentLocalFiles == nil || !slices.Equal(p.AgentLocalFiles, list) {
				t.Fatalf("AgentLocalFiles = %#v, want %#v", p.AgentLocalFiles, list)
			}
		})
	}
}

func TestExportImportKeepsInstructionPaths(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	list := []string{"docs/**", "X.md"}
	if _, err := src.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{InstructionPaths: &list}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.InstructionPaths, list) {
		t.Fatalf("InstructionPaths = %#v, want %#v", p.InstructionPaths, list)
	}
}

func TestImportWithoutAgentLocalFilesGetsDefault(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, p := range raw["projects"].([]any) {
		delete(p.(map[string]any), "agent_local_files")
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	var old model.Snapshot
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &old); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.AgentLocalFiles, model.DefaultAgentLocalFiles) {
		t.Fatalf("AgentLocalFiles = %v, want the defaults", p.AgentLocalFiles)
	}
}

func TestExportImportCarriesRefineAnalysisEnabled(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	if _, err := src.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "OFF", Name: "off", RefineAnalysisEnabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "ONN", Name: "on"}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	// A snapshot from before the setting has no key and must import as on.
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, p := range raw["projects"].([]any) {
		if m := p.(map[string]any); m["prefix"] == "ONN" {
			delete(m, "refine_analysis_enabled")
		}
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	for prefix, want := range map[string]bool{"OFF": false, "ONN": true} {
		p, err := dst.GetProject(t.Context(), prefix)
		if err != nil {
			t.Fatal(err)
		}
		if p.RefineAnalysisEnabled != want {
			t.Errorf("%s: refine_analysis_enabled = %v, want %v", prefix, p.RefineAnalysisEnabled, want)
		}
	}
}

func TestExportImportKeepsLaunchTemplate(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	tmpl := "Work on {id}: {title}"
	if _, err := src.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{LaunchTemplate: &tmpl}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if p.LaunchTemplate != tmpl {
		t.Fatalf("LaunchTemplate = %q, want %q", p.LaunchTemplate, tmpl)
	}
}

func TestExportImportKeepsManagedRepository(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	mustProject(t, src, "REC")
	dir := t.TempDir()
	if _, err := src.SetProjectRepository(t.Context(), "tester", "REC", dir, "ssh://git@example.com/a/b.git"); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "REC")
	if err != nil {
		t.Fatal(err)
	}
	if !p.RepoManaged || p.RepoCloneURL != "ssh://git@example.com/a/b.git" {
		t.Fatalf("project = %+v", p)
	}
}

// aliasFixture moves AAA-1 to BBB, so AAA keeps the alias 1.
func aliasFixture(t *testing.T) (*Store, *model.Snapshot) {
	t.Helper()
	src := moveSetup(t)
	mustMove(t, src, "AAA-1", "BBB")
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return src, snap
}

func TestExportImportCarriesTaskAliases(t *testing.T) {
	t.Parallel()
	_, snap := aliasFixture(t)
	aliases := snap.Projects[0].TaskAliases
	if snap.Projects[0].Prefix != "AAA" || len(aliases) != 1 || aliases[0].Number != 1 {
		t.Fatalf("exported aliases = %+v", aliases)
	}
	if len(snap.Projects[1].TaskAliases) != 0 {
		t.Fatalf("BBB aliases = %+v, want none", snap.Projects[1].TaskAliases)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	d, err := dst.GetTask(t.Context(), mustDisplayID(t, "AAA-1"))
	if err != nil || d.DisplayID != "BBB-4" {
		t.Fatalf("GetTask(AAA-1) after import = %v, %v", d, err)
	}
	got, err := dst.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Projects[0].TaskAliases, aliases) {
		t.Fatalf("re-exported aliases = %+v, want %+v", got.Projects[0].TaskAliases, aliases)
	}
}

func TestImportRejectsInvalidTaskAliases(t *testing.T) {
	t.Parallel()
	cases := map[string]func(s *model.Snapshot){
		"number not below next": func(s *model.Snapshot) { s.Projects[0].TaskAliases[0].Number = s.Projects[0].NextTaskNumber },
		"number of a live task": func(s *model.Snapshot) { s.Projects[0].TaskAliases[0].Number = 2 },
		"unknown task":          func(s *model.Snapshot) { s.Projects[0].TaskAliases[0].TaskID = "nope" },
		"duplicate number": func(s *model.Snapshot) {
			s.Projects[0].TaskAliases = append(s.Projects[0].TaskAliases, s.Projects[0].TaskAliases[0])
		},
		"non-positive number": func(s *model.Snapshot) { s.Projects[0].TaskAliases[0].Number = 0 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			_, snap := aliasFixture(t)
			mutate(snap)
			dst := newTestStore(t)
			if err := dst.Import(t.Context(), snap); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Import = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestExportImportCarriesInboxAutoMove(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	mustProject(t, src, "OFF")
	mustProject(t, src, "ONN")
	off := false
	if _, err := src.UpdateProject(t.Context(), "me", "OFF", model.UpdateProjectInput{InboxAutoMove: &off}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	// A snapshot from before the setting has no key and must import as on.
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, p := range raw["projects"].([]any) {
		if m := p.(map[string]any); m["prefix"] == "ONN" {
			delete(m, "inbox_auto_move")
		}
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	for prefix, want := range map[string]bool{"OFF": false, "ONN": true} {
		p, err := dst.GetProject(t.Context(), prefix)
		if err != nil {
			t.Fatal(err)
		}
		if p.InboxAutoMove != want {
			t.Errorf("%s: inbox_auto_move = %v, want %v", prefix, p.InboxAutoMove, want)
		}
	}
}

func TestExportImportCarriesInboxAutoSort(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	mustProject(t, src, "OFF")
	mustProject(t, src, "ONN")
	off := false
	if _, err := src.UpdateProject(t.Context(), "me", "OFF", model.UpdateProjectInput{InboxAutoSort: &off}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	// A snapshot from before the setting has no key and must import as on.
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, p := range raw["projects"].([]any) {
		if m := p.(map[string]any); m["prefix"] == "ONN" {
			delete(m, "inbox_auto_sort")
		}
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	for prefix, want := range map[string]bool{"OFF": false, "ONN": true} {
		p, err := dst.GetProject(t.Context(), prefix)
		if err != nil {
			t.Fatal(err)
		}
		if p.InboxAutoSort != want {
			t.Errorf("%s: inbox_auto_sort = %v, want %v", prefix, p.InboxAutoSort, want)
		}
	}
}

func TestExportImportCarriesSchedules(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	mustProject(t, src, "AAA")
	mustProject(t, src, "BBB")
	sc := mustSchedule(t, src, "AAA", model.CreateScheduleInput{Title: "Report {date}", Status: ptr("Todo"), SkipIfOpen: ptr(true)})
	mustSchedule(t, src, "BBB", model.CreateScheduleInput{Title: "off", Enabled: ptr(false)})
	gen, err := src.FireSchedule(t.Context(), sc.ID, scheduleNow.Add(time.Minute), scheduleNow)
	if err != nil || gen == nil {
		t.Fatal(gen, err)
	}
	want, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(want.Projects[0].Schedules) != 1 || len(want.Projects[0].ScheduleRuns) != 1 || len(want.Projects[1].ScheduleRuns) != 0 {
		t.Fatalf("export schedules = %+v", want.Projects)
	}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var decoded model.Snapshot
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &decoded); err != nil {
		t.Fatalf("Import: %v", err)
	}
	got, err := dst.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got.ExportedAt = want.ExportedAt
	if !reflect.DeepEqual(got, want) {
		gb, _ := json.MarshalIndent(got, "", " ")
		wb, _ := json.MarshalIndent(want, "", " ")
		t.Errorf("round trip differs\ngot:  %s\nwant: %s", gb, wb)
	}
	// The imported template is still hidden and the run still resolves.
	page, err := dst.ListTasks(t.Context(), model.ListOptions{})
	if err != nil || len(page.Items) != 1 || page.Items[0].DisplayID != gen.DisplayID {
		t.Errorf("tasks after import = %+v, %v", page, err)
	}
	d, err := dst.GetTask(t.Context(), mustDisplayID(t, gen.DisplayID))
	if err != nil || d.ScheduleRun == nil {
		t.Errorf("run after import = %+v, %v", d, err)
	}

	// Snapshots written before schedules existed lack both keys.
	var old map[string]any
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatal(err)
	}
	for _, p := range old["projects"].([]any) {
		delete(p.(map[string]any), "schedules")
		delete(p.(map[string]any), "schedule_runs")
	}
	ob, _ := json.Marshal(old)
	var oldSnap model.Snapshot
	if err := json.Unmarshal(ob, &oldSnap); err != nil {
		t.Fatal(err)
	}
	if err := newTestStore(t).Import(t.Context(), &oldSnap); err != nil {
		t.Errorf("Import without schedules: %v", err)
	}
}

func TestImportRejectsInvalidSchedules(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	mustProject(t, src, "AAA")
	sc := mustSchedule(t, src, "AAA", model.CreateScheduleInput{})
	if _, err := src.FireSchedule(t.Context(), sc.ID, scheduleNow.Add(time.Minute), scheduleNow); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(p *model.ProjectSnapshot){
		"unknown template":     func(p *model.ProjectSnapshot) { p.Schedules[0].TemplateTaskID = "nope" },
		"bad cron":             func(p *model.ProjectSnapshot) { p.Schedules[0].Cron = "x" },
		"unknown status":       func(p *model.ProjectSnapshot) { p.Schedules[0].StatusID = ptr("nope") },
		"other project":        func(p *model.ProjectSnapshot) { p.Schedules[0].ProjectID = "nope" },
		"run unknown schedule": func(p *model.ProjectSnapshot) { p.ScheduleRuns[0].ScheduleID = "nope" },
		"run unknown task":     func(p *model.ProjectSnapshot) { p.ScheduleRuns[0].TaskID = "nope" },
		"duplicate run": func(p *model.ProjectSnapshot) {
			p.ScheduleRuns = append(p.ScheduleRuns, p.ScheduleRuns[0])
		},
	}
	for name, mutate := range cases {
		snap, err := src.Export(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		mutate(&snap.Projects[0])
		if err := newTestStore(t).Import(t.Context(), snap); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestExportImportKeepsAutoMerge(t *testing.T) {
	t.Parallel()
	src := dataFixture(t)
	mode, cmd, source := model.AutoMergeDocsTests, "make ci", model.CheckSourceGitHubCI
	if _, err := src.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{AutoMerge: &mode, AutoMergeCheckCommand: &cmd, AutoMergeCheckSource: &source}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "AAA")
	if err != nil {
		t.Fatal(err)
	}
	if p.AutoMerge != model.AutoMergeDocsTests || p.AutoMergeCheckCommand != "make ci" || p.AutoMergeCheckSource != model.CheckSourceGitHubCI {
		t.Fatalf("imported = %q, %q, %q", p.AutoMerge, p.AutoMergeCheckCommand, p.AutoMergeCheckSource)
	}
	// A snapshot from before the setting has no source: it means command.
	snap.Projects[0].AutoMergeCheckSource = ""
	old := newTestStore(t)
	if err := old.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	if p, err := old.GetProject(t.Context(), "AAA"); err != nil || p.AutoMergeCheckSource != model.CheckSourceCommand {
		t.Fatalf("old snapshot: %v, %q", err, p.AutoMergeCheckSource)
	}
	// github_ci on a local-merge project is refused like the API refuses it.
	snap.Projects[0].AutoMergeCheckSource = model.CheckSourceGitHubCI
	snap.Projects[0].Integration = model.IntegrationLocalMerge
	if err := newTestStore(t).Import(t.Context(), snap); !errors.Is(err, ErrInvalid) {
		t.Fatalf("github_ci with local-merge: err = %v, want ErrInvalid", err)
	}
}

// reviewFixture marks both merges of MOD, so the snapshot carries two marks.
func reviewFixture(t *testing.T) *model.Snapshot {
	t.Helper()
	src, _, _ := newReviewStore(t)
	if _, err := src.PutMergedReview(t.Context(), "owner", "MOD", reviewSHA, model.PutMergedReviewInput{Verdict: "problem", Note: "broke it"}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.PutMergedReview(t.Context(), "agent", "MOD", reviewSHA2, model.PutMergedReviewInput{Verdict: "ok"}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestExportImportCarriesMergeReviews(t *testing.T) {
	t.Parallel()
	snap := reviewFixture(t)
	reviews := snap.Projects[0].MergeReviews
	if len(reviews) != 2 || reviews[0].MergeCommit != reviewSHA || reviews[0].Verdict != "problem" ||
		reviews[0].Note != "broke it" || reviews[0].Actor != "owner" || reviews[0].CreatedAt.IsZero() ||
		reviews[1].MergeCommit != reviewSHA2 || reviews[1].Verdict != "ok" || reviews[1].Actor != "agent" {
		t.Fatalf("exported reviews = %+v", reviews)
	}
	// Through JSON, as a real export and import goes.
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	got, err := dst.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Projects[0].MergeReviews, reviews) {
		t.Fatalf("re-exported reviews = %+v, want %+v", got.Projects[0].MergeReviews, reviews)
	}
}

func TestExportOmitsEmptyMergeReviews(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	mustProject(t, src, "NON")
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "merge_reviews") {
		t.Fatalf("snapshot without marks has a merge_reviews key: %s", b)
	}
}

func TestImportSnapshotWithoutMergeReviews(t *testing.T) {
	t.Parallel()
	snap := reviewFixture(t)
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	// Drop the key, as in a snapshot written before marks existed.
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, p := range raw["projects"].([]any) {
		delete(p.(map[string]any), "merge_reviews")
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	var old model.Snapshot
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &old); err != nil {
		t.Fatal(err)
	}
	got, err := dst.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Projects[0].MergeReviews) != 0 {
		t.Fatalf("reviews = %+v, want none", got.Projects[0].MergeReviews)
	}
}

func TestImportRejectsInvalidMergeReviews(t *testing.T) {
	t.Parallel()
	cases := map[string]func(s *model.Snapshot){
		"malformed merge_commit": func(s *model.Snapshot) { s.Projects[0].MergeReviews[0].MergeCommit = "abc" },
		"unknown verdict":        func(s *model.Snapshot) { s.Projects[0].MergeReviews[0].Verdict = "maybe" },
		"duplicate merge_commit": func(s *model.Snapshot) {
			s.Projects[0].MergeReviews[1].MergeCommit = s.Projects[0].MergeReviews[0].MergeCommit
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			snap := reviewFixture(t)
			mutate(snap)
			dst := newTestStore(t)
			if err := dst.Import(t.Context(), snap); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Import = %v, want ErrInvalid", err)
			}
		})
	}
}
