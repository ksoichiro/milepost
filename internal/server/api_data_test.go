package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
)

func TestExportImportThroughAPI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, src := newTestServer(t)
	setupProject(t, src)
	mkTask(t, src, "one")
	mkTask(t, src, "two")
	snap, err := src.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}

	_, dst := newTestServer(t)
	if err := dst.Import(ctx, snap); err != nil {
		t.Fatal(err)
	}
	want, _ := src.ListTasks(ctx, model.ListOptions{})
	got, err := dst.ListTasks(ctx, model.ListOptions{})
	if err != nil || len(got.Items) != 2 || !reflect.DeepEqual(got.Items, want.Items) {
		t.Fatalf("imported list = %+v, %v; want %+v", got, err, want)
	}
}

func TestImportNonEmptyIs409(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, src := newTestServer(t)
	setupProject(t, src)
	snap, err := src.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := src.Import(ctx, snap); apiStatus(t, err) != http.StatusConflict {
		t.Fatalf("err = %v", err)
	}
	ps, err := src.ListProjects(ctx, true)
	if err != nil || len(ps) != 1 {
		t.Errorf("projects = %+v, %v; want 1", ps, err)
	}
}

func TestImportBadVersionIs422(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	err := c.Import(context.Background(), &model.Snapshot{Version: 4, Projects: []model.ProjectSnapshot{}, Relations: []model.Relation{}})
	if apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("err = %v", err)
	}
}

func TestBackupReturnsPath(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "backups")
	_, c := newTestServer(t, func(o *server.Options) { o.BackupDir = dir })
	setupProject(t, c)
	p, err := c.Backup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(p) != dir {
		t.Errorf("path = %q, want under %q", p, dir)
	}
	if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
		t.Errorf("backup file: %v", err)
	}
}

func TestBackupRunsPruneAndSurvivesItsFailure(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "backups")
	calls := 0
	_, c := newTestServer(t, func(o *server.Options) {
		o.BackupDir = dir
		o.PruneBackups = func() error { calls++; return errors.New("disk on fire") }
	})
	setupProject(t, c)
	if _, err := c.Backup(context.Background()); err != nil {
		t.Fatalf("a failed prune must not fail the backup: %v", err)
	}
	if calls != 1 {
		t.Errorf("prune calls = %d, want 1", calls)
	}
}

func TestBackupWithoutDirIs500(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	if _, err := c.Backup(context.Background()); apiStatus(t, err) != http.StatusInternalServerError {
		t.Errorf("err = %v", err)
	}
}

func TestImportLargeSnapshotAccepted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, src := newTestServer(t)
	setupProject(t, src)
	big := strings.Repeat("x", 50<<10)
	for i := 0; i < 30; i++ {
		mkTask(t, src, fmt.Sprintf("big %d", i), func(in *model.CreateTaskInput) { in.Body = &big })
	}
	snap, err := src.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(snap); len(b) <= 1<<20 {
		t.Fatalf("snapshot is only %d bytes, want over 1 MiB", len(b))
	}

	_, dst := newTestServer(t)
	if err := dst.Import(ctx, snap); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListTasks(ctx, model.ListOptions{Limit: 100})
	if err != nil || len(got.Items) != 30 {
		t.Errorf("imported %d tasks, %v; want 30", len(got.Items), err)
	}
}

// A version 1 file has no repo_path or refine_language keys on its projects and no
// agent_state on its tasks.
// The request schema must not require them.
func TestImportVersion1SnapshotWithoutRefineFields(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, src := newTestServer(t)
	setupProject(t, src)
	mkTask(t, src, "x")
	snap, err := src.Export(ctx)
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
	raw["version"] = 1
	nTasks := 0
	for _, p := range raw["projects"].([]any) {
		delete(p.(map[string]any), "repo_path")
		delete(p.(map[string]any), "refine_language")
		tasks, _ := p.(map[string]any)["tasks"].([]any)
		nTasks += len(tasks)
		for _, tk := range tasks {
			delete(tk.(map[string]any), "agent_state")
		}
	}
	if nTasks == 0 {
		t.Fatal("snapshot has no tasks to strip agent_state from")
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}

	ts, dst := newTestServer(t)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/v1/data/import", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Milepost-Actor", "tester")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("status = %d, want 2xx", resp.StatusCode)
	}
	ps, err := dst.ListProjects(ctx, true)
	if err != nil || len(ps) != 1 {
		t.Fatalf("projects = %+v, %v", ps, err)
	}
	if ps[0].RepoPath != nil || ps[0].RefineLanguage != nil {
		t.Fatalf("repo_path=%v refine_language=%v, want nil", ps[0].RepoPath, ps[0].RefineLanguage)
	}
}

// A snapshot exported before refine_auto_apply existed must import with the
// setting on. The request schema must not require the key.
func TestImportSnapshotWithoutRefineAutoApply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, src := newTestServer(t)
	setupProject(t, src)
	snap, err := src.Export(ctx)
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

	ts, dst := newTestServer(t)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/v1/data/import", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Milepost-Actor", "tester")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("status = %d, want 2xx", resp.StatusCode)
	}
	ps, err := dst.ListProjects(ctx, true)
	if err != nil || len(ps) != 1 {
		t.Fatalf("projects = %+v, %v", ps, err)
	}
	if !ps[0].RefineAutoApply {
		t.Fatal("refine_auto_apply = false, want true for an old snapshot")
	}
}

var prStatusKeys = []string{"state", "is_draft", "checks", "mergeable", "checked_at", "watch_until", "watching"}

// A snapshot made before pull request status existed has no status keys on
// its pull requests, and a current export must not write them (status is
// refetched from GitHub, never exported). The request schema must not require
// them.
func TestImportSnapshotWithPullRequestsWithoutStatusKeys(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, src := newTestServer(t)
	setupProject(t, src)
	mkTask(t, src, "x")
	if _, err := src.LinkPullRequest(ctx, "MOD-1", model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/7", Branch: "b"}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(ctx)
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
	nPRs := 0
	for _, p := range raw["projects"].([]any) {
		tasks, _ := p.(map[string]any)["tasks"].([]any)
		for _, tk := range tasks {
			prs, _ := tk.(map[string]any)["pull_requests"].([]any)
			for _, pr := range prs {
				nPRs++
				for _, k := range prStatusKeys {
					if _, ok := pr.(map[string]any)[k]; ok {
						t.Errorf("export has status key %q on a pull request", k)
					}
					delete(pr.(map[string]any), k)
				}
			}
		}
	}
	if nPRs != 1 {
		t.Fatalf("snapshot has %d pull requests, want 1", nPRs)
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}

	ts, dst := newTestServer(t)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/v1/data/import", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Milepost-Actor", "tester")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("status = %d, want 2xx", resp.StatusCode)
	}
	d, err := dst.GetTask(ctx, "MOD-1")
	if err != nil || len(d.PullRequests) != 1 {
		t.Fatalf("pull requests = %+v, %v", d, err)
	}
	if pr := d.PullRequests[0]; pr.URL != "https://github.com/o/r/pull/7" || pr.Branch != "b" || pr.State != nil || pr.CheckedAt != nil {
		t.Fatalf("restored pull request = %+v", pr)
	}
}

func TestImportSnapshotWithoutAgentLocalFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, src := newTestServer(t)
	setupProject(t, src)
	snap, err := src.Export(ctx)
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

	ts, dst := newTestServer(t)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/v1/data/import", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Milepost-Actor", "tester")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("status = %d, want 2xx", resp.StatusCode)
	}
	ps, err := dst.ListProjects(ctx, true)
	if err != nil || len(ps) != 1 {
		t.Fatalf("projects = %+v, %v", ps, err)
	}
	if !slices.Equal(ps[0].AgentLocalFiles, model.DefaultAgentLocalFiles) {
		t.Fatalf("agent_local_files = %v, want %v", ps[0].AgentLocalFiles, model.DefaultAgentLocalFiles)
	}
}
