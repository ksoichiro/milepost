package server_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/client"
	"github.com/ksoichiro/fuda/internal/model"
)

func setupProject(t *testing.T, c *client.Client) {
	t.Helper()
	if _, err := c.CreateProject(context.Background(), model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
}

func mkTask(t *testing.T, c *client.Client, title string, mut ...func(*model.CreateTaskInput)) *model.Task {
	t.Helper()
	in := model.CreateTaskInput{Title: title}
	for _, f := range mut {
		f(&in)
	}
	tk, err := c.CreateTask(context.Background(), "mod", in)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func sp(s string) *string { return &s }

func TestTaskCrudThroughClient(t *testing.T) {
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	tk := mkTask(t, c, "First")
	if tk.DisplayID != "MOD-1" {
		t.Fatalf("display id = %q", tk.DisplayID)
	}
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil || d.Title != "First" {
		t.Fatalf("get = %+v, %v", d, err)
	}
	if d.Children == nil || d.Comments == nil {
		t.Errorf("detail slices should not be nil: %+v", d)
	}
	up, err := c.UpdateTask(ctx, "MOD-1", model.UpdateTaskInput{Title: sp("Renamed"), Status: sp("Done")})
	if err != nil || up.Title != "Renamed" || up.StatusName != "Done" {
		t.Fatalf("update = %+v, %v", up, err)
	}
	if err := c.DeleteTask(ctx, "MOD-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetTask(ctx, "MOD-1"); apiStatus(t, err) != http.StatusNotFound {
		t.Errorf("after delete: %v", err)
	}
}

func TestLowercaseDisplayIDResolves(t *testing.T) {
	_, c := newTestServer(t)
	setupProject(t, c)
	mkTask(t, c, "First")
	d, err := c.GetTask(context.Background(), "mod-1")
	if err != nil || d.DisplayID != "MOD-1" {
		t.Fatalf("get = %+v, %v", d, err)
	}
	if _, err := c.GetTask(context.Background(), "nonsense"); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("bad id: %v", err)
	}
	if _, err := c.GetTask(context.Background(), "mod-99"); apiStatus(t, err) != http.StatusNotFound {
		t.Errorf("unknown id: %v", err)
	}
}

func TestPatchParentCycleIs422(t *testing.T) {
	_, c := newTestServer(t)
	setupProject(t, c)
	a := mkTask(t, c, "A")
	b := mkTask(t, c, "B", func(in *model.CreateTaskInput) { in.Parent = &a.DisplayID })
	_, err := c.UpdateTask(context.Background(), a.DisplayID, model.UpdateTaskInput{Parent: &b.DisplayID})
	if apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("err = %v", err)
	}
}

func TestPatchWithBeforeMovesAndChangesPriority(t *testing.T) {
	_, c := newTestServer(t)
	setupProject(t, c)
	a := mkTask(t, c, "A")
	mkTask(t, c, "B")
	cc := mkTask(t, c, "C")
	got, err := c.UpdateTask(context.Background(), cc.DisplayID, model.UpdateTaskInput{Priority: sp("P0"), Before: &a.DisplayID})
	if err != nil {
		t.Fatal(err)
	}
	if got.Rank >= a.Rank {
		t.Errorf("rank %q should sort before %q", got.Rank, a.Rank)
	}
	if got.Priority == nil || *got.Priority != model.Priority("P0") {
		t.Errorf("priority = %v", got.Priority)
	}
}

func TestPatchTwoAnchorsIs422(t *testing.T) {
	_, c := newTestServer(t)
	setupProject(t, c)
	a := mkTask(t, c, "A")
	b := mkTask(t, c, "B")
	cc := mkTask(t, c, "C")
	_, err := c.UpdateTask(context.Background(), cc.DisplayID, model.UpdateTaskInput{After: &a.DisplayID, Before: &b.DisplayID})
	if apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("err = %v", err)
	}
}

func TestPatchExpectedUpdatedAtConflictIs409(t *testing.T) {
	_, c := newTestServer(t)
	setupProject(t, c)
	tk := mkTask(t, c, "A")
	stale := tk.UpdatedAt.Add(-time.Hour)
	_, err := c.UpdateTask(context.Background(), tk.DisplayID, model.UpdateTaskInput{Title: sp("X"), ExpectedUpdatedAt: &stale})
	if apiStatus(t, err) != http.StatusConflict {
		t.Errorf("err = %v", err)
	}
}

func TestDeleteTaskWithChildrenIs409(t *testing.T) {
	_, c := newTestServer(t)
	setupProject(t, c)
	a := mkTask(t, c, "A")
	mkTask(t, c, "B", func(in *model.CreateTaskInput) { in.Parent = &a.DisplayID })
	if apiStatus(t, c.DeleteTask(context.Background(), a.DisplayID)) != http.StatusConflict {
		t.Error("want 409")
	}
}

func TestMoveTaskAfter(t *testing.T) {
	_, c := newTestServer(t)
	setupProject(t, c)
	a := mkTask(t, c, "A")
	b := mkTask(t, c, "B")
	mkTask(t, c, "C")
	moved, err := c.MoveTask(context.Background(), a.DisplayID, model.MoveInput{After: &b.DisplayID})
	if err != nil {
		t.Fatal(err)
	}
	if moved.Rank <= b.Rank {
		t.Errorf("rank %q should sort after %q", moved.Rank, b.Rank)
	}
}

func TestCommentActorRecorded(t *testing.T) {
	ts, _ := newTestServer(t)
	c := client.New(ts.URL, "claude-code", "")
	ctx := context.Background()
	setupProject(t, c)
	mkTask(t, c, "A")
	cm, err := c.AddComment(ctx, "mod-1", model.CreateCommentInput{Body: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Actor != "claude-code" {
		t.Errorf("actor = %q", cm.Actor)
	}
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil || len(d.Comments) != 1 || d.Comments[0].Actor != "claude-code" {
		t.Fatalf("detail = %+v, %v", d, err)
	}
	found := false
	for _, a := range d.Activity {
		if a.Actor == "claude-code" {
			found = true
		}
	}
	if !found {
		t.Errorf("no activity row by claude-code: %+v", d.Activity)
	}
	up, err := c.UpdateComment(ctx, cm.ID, "edited")
	if err != nil || up.Body != "edited" {
		t.Fatalf("update = %+v, %v", up, err)
	}
	list, err := c.ListComments(ctx, "MOD-1")
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}
	if err := c.DeleteComment(ctx, cm.ID); err != nil {
		t.Fatal(err)
	}
	list, err = c.ListComments(ctx, "MOD-1")
	if err != nil || len(list) != 0 {
		t.Fatalf("list after delete = %v, %v", list, err)
	}
}

func TestMissingActorHeaderRecordsUnknown(t *testing.T) {
	ts, c := newTestServer(t)
	setupProject(t, c)
	mkTask(t, c, "A")
	resp, err := http.Post(ts.URL+"/api/v1/tasks/MOD-1/comments", "application/json", strings.NewReader(`{"body":"raw"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	d, err := c.GetTask(context.Background(), "MOD-1")
	if err != nil || len(d.Comments) != 1 || d.Comments[0].Actor != "unknown" {
		t.Fatalf("detail = %+v, %v", d, err)
	}
}

func TestLinkAndUnlink(t *testing.T) {
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	mkTask(t, c, "A")
	mkTask(t, c, "B")
	if err := c.LinkTasks(ctx, "MOD-1", "mod-2", ""); err != nil {
		t.Fatal(err)
	}
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil || len(d.Related) != 1 {
		t.Fatalf("related = %+v, %v", d, err)
	}
	if err := c.UnlinkTasks(ctx, "MOD-1", "MOD-2", "related"); err != nil {
		t.Fatal(err)
	}
	d, _ = c.GetTask(ctx, "MOD-1")
	if len(d.Related) != 0 {
		t.Errorf("related after unlink = %+v", d.Related)
	}
	if apiStatus(t, c.UnlinkTasks(ctx, "MOD-1", "MOD-2", "")) != http.StatusNotFound {
		t.Error("unlink missing want 404")
	}
	if apiStatus(t, c.LinkTasks(ctx, "MOD-1", "bad", "")) != http.StatusUnprocessableEntity {
		t.Error("bad other want 422")
	}
}

func TestParallelPatchesSucceed(t *testing.T) {
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	const n = 20
	ids := make([]string, n)
	for i := range ids {
		ids[i] = mkTask(t, c, fmt.Sprintf("T%d", i)).DisplayID
	}
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			title := fmt.Sprintf("Patched %d", i)
			_, errs[i] = c.UpdateTask(ctx, ids[i], model.UpdateTaskInput{Title: &title})
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("patch %d: %v", i, err)
		}
	}
	for i, id := range ids {
		d, err := c.GetTask(ctx, id)
		if err != nil || d.Title != fmt.Sprintf("Patched %d", i) {
			t.Errorf("%s = %+v, %v", id, d, err)
		}
	}
}

func TestLinkPullRequestStatusAndActor(t *testing.T) {
	ts, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	mkTask(t, c, "A")
	post := func(body string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/tasks/MOD-1/pull-requests", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Fuda-Actor", "claude-code")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	const pr = `{"url":"https://github.com/o/r/pull/7","branch":"feat/x"}`
	if got := post(pr); got != http.StatusCreated {
		t.Fatalf("first POST = %d, want 201", got)
	}
	if got := post(pr); got != http.StatusOK {
		t.Fatalf("second POST = %d, want 200", got)
	}
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil || len(d.PullRequests) != 1 {
		t.Fatalf("detail = %+v, %v", d, err)
	}
	if got := d.PullRequests[0]; got.Actor != "claude-code" || got.Number != 7 || got.Branch != "feat/x" {
		t.Errorf("pull request = %+v", got)
	}
}

func TestPullRequestErrorsAndUnlink(t *testing.T) {
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	mkTask(t, c, "A")
	if _, err := c.LinkPullRequest(ctx, "MOD-1", model.LinkPullRequestInput{URL: "not a url"}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Error("bad url want 422")
	}
	in := model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/7"}
	if _, err := c.LinkPullRequest(ctx, "MOD-99", in); apiStatus(t, err) != http.StatusNotFound {
		t.Error("unknown task want 404")
	}
	d, err := c.LinkPullRequest(ctx, "mod-1", in)
	if err != nil || len(d.PullRequests) != 1 {
		t.Fatalf("link = %+v, %v", d, err)
	}
	if apiStatus(t, c.UnlinkPullRequest(ctx, "MOD-1", "nope")) != http.StatusNotFound {
		t.Error("unlink unknown want 404")
	}
	if err := c.UnlinkPullRequest(ctx, "MOD-1", d.PullRequests[0].ID); err != nil {
		t.Fatal(err)
	}
	d, _ = c.GetTask(ctx, "MOD-1")
	if len(d.PullRequests) != 0 {
		t.Errorf("after unlink = %+v", d.PullRequests)
	}
}
