package server_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/prwatch"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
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
	t.Parallel()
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
	if _, err := c.DeleteTask(ctx, "MOD-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetTask(ctx, "MOD-1"); apiStatus(t, err) != http.StatusNotFound {
		t.Errorf("after delete: %v", err)
	}
}

func TestLowercaseDisplayIDResolves(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	_, c := newTestServer(t)
	setupProject(t, c)
	a := mkTask(t, c, "A")
	b := mkTask(t, c, "B")
	cc := mkTask(t, c, "C")
	before, err := c.GetTask(context.Background(), cc.DisplayID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.UpdateTask(context.Background(), cc.DisplayID, model.UpdateTaskInput{Priority: sp("P0"), After: &a.DisplayID, Before: &b.DisplayID})
	if apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("err = %v", err)
	}
	// A rejected request must not leave a partial write behind, including the
	// field change that rode along with the bad anchors.
	after, err := c.GetTask(context.Background(), cc.DisplayID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Rank != before.Rank || after.Priority != nil || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("task changed after rejected update: rank %q -> %q, priority %v, updated_at %v -> %v",
			before.Rank, after.Rank, after.Priority, before.UpdatedAt, after.UpdatedAt)
	}
}

func TestPatchExpectedUpdatedAtConflictIs409(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	setupProject(t, c)
	tk := mkTask(t, c, "A")
	stale := tk.UpdatedAt.Add(-time.Hour)
	_, err := c.UpdateTask(context.Background(), tk.DisplayID, model.UpdateTaskInput{Title: sp("X"), ExpectedUpdatedAt: &stale})
	if apiStatus(t, err) != http.StatusConflict {
		t.Errorf("err = %v", err)
	}
}

// The web UI's offline queue tells a stale edit from other 409s by this phrase
// (web/src/offline/replay.ts, isStaleConflict). Change both together.
func TestPatchStaleEditDetailNamesTheModification(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	setupProject(t, c)
	tk := mkTask(t, c, "A")
	stale := tk.UpdatedAt.Add(-time.Hour)
	_, err := c.UpdateTask(context.Background(), tk.DisplayID, model.UpdateTaskInput{Title: sp("X"), ExpectedUpdatedAt: &stale})
	if err == nil || !strings.Contains(err.Error(), "was modified at") {
		t.Errorf("err = %v, want it to contain %q", err, "was modified at")
	}
}

func TestDeleteTaskWithChildrenIs409(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	setupProject(t, c)
	a := mkTask(t, c, "A")
	mkTask(t, c, "B", func(in *model.CreateTaskInput) { in.Parent = &a.DisplayID })
	if _, err := c.DeleteTask(context.Background(), a.DisplayID); apiStatus(t, err) != http.StatusConflict {
		t.Error("want 409")
	}
}

func TestMoveTaskAfter(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	ts, _ := newTestServer(t)
	c := client.New(ts.URL, "claude-code", "").WithHTTPClient(testHTTPClient(t))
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

func TestCommentEditOnlyByAuthor(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t)
	author := client.New(ts.URL, "claude-code", "").WithHTTPClient(testHTTPClient(t))
	other := client.New(ts.URL, "someone-else", "").WithHTTPClient(testHTTPClient(t))
	ctx := context.Background()
	setupProject(t, author)
	mkTask(t, author, "A")
	cm, err := author.AddComment(ctx, "mod-1", model.CreateCommentInput{Body: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	var ae *client.APIError
	if _, err := other.UpdateComment(ctx, cm.ID, "hijack"); !errors.As(err, &ae) || ae.Status != http.StatusForbidden {
		t.Errorf("update by other = %v, want 403", err)
	}
	if err := other.DeleteComment(ctx, cm.ID); !errors.As(err, &ae) || ae.Status != http.StatusForbidden {
		t.Errorf("delete by other = %v, want 403", err)
	}
	list, err := author.ListComments(ctx, "MOD-1")
	if err != nil || len(list) != 1 || list[0].Body != "hello" {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestMissingActorHeaderRecordsUnknown(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)
	mkTask(t, c, "A")
	resp, err := testHTTPClient(t).Post(ts.URL+"/api/v1/tasks/MOD-1/comments", "application/json", strings.NewReader(`{"body":"raw"}`))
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
		req.Header.Set("X-Milepost-Actor", "claude-code")
		resp, err := testHTTPClient(t).Do(req)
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
	t.Parallel()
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

// fakePRChecker records the URLs it is asked about.
type fakePRChecker struct {
	mu    sync.Mutex
	urls  []string
	err   error
	c     model.PRCheck
	first chan struct{} // closed on the first Check; created lazily
}

// firstCh returns the channel closed by the first Check. Callers hold mu.
func (f *fakePRChecker) firstCh() chan struct{} {
	if f.first == nil {
		f.first = make(chan struct{})
	}
	return f.first
}

func (f *fakePRChecker) Check(_ context.Context, url string) (model.PRCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.urls = append(f.urls, url)
	if len(f.urls) == 1 {
		close(f.firstCh())
	}
	return f.c, f.err
}

// waitChecked blocks until the first Check happened. It waits on the call
// itself, not a fixed deadline, so a slow machine cannot make it flake. The
// test binary's own timeout bounds a Check that never comes.
func (f *fakePRChecker) waitChecked(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	ch := f.firstCh()
	f.mu.Unlock()
	<-ch
}

func (f *fakePRChecker) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.urls...)
}

func newWatchedServer(t *testing.T, chk *fakePRChecker) (*client.Client, *store.Store) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	w := prwatch.New(ctx, st, chk, time.Now)
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", PRWatch: w}))
	t.Cleanup(func() { ts.Close(); cancel() })
	return client.New(ts.URL, "tester", "").WithHTTPClient(testHTTPClient(t)), st
}

// linkDirect records MOD-1's pull request through the store, so no link-time
// background check runs and the refresh endpoint is the only possible checker.
// Watching is off because refresh skips pull requests the watcher keeps fresh.
func linkDirect(t *testing.T, st *store.Store) {
	t.Helper()
	if err := st.SetPRWatchMinutes(context.Background(), "tester", 0); err != nil {
		t.Fatal(err)
	}
	_, err := st.LinkPullRequest(context.Background(), "tester", model.DisplayID{Prefix: "MOD", Number: 1},
		model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/7"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLinkPullRequestChecksSoon(t *testing.T) {
	t.Parallel()
	chk := &fakePRChecker{c: model.PRCheck{State: "OPEN", Checks: "passing", Mergeable: "MERGEABLE"}}
	c, _ := newWatchedServer(t, chk)
	setupProject(t, c)
	mkTask(t, c, "A")
	if _, err := c.LinkPullRequest(context.Background(), "MOD-1", model.LinkPullRequestInput{URL: "https://GitHub.com/o/r/pull/7/files"}); err != nil {
		t.Fatal(err)
	}
	chk.waitChecked(t)
	got := chk.seen()
	if len(got) != 1 || got[0] != "https://github.com/o/r/pull/7" {
		t.Errorf("checked = %v, want the normalized URL once", got)
	}
}

func TestRefreshPullRequests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	chk := &fakePRChecker{c: model.PRCheck{State: "OPEN", Checks: "passing", Mergeable: "MERGEABLE"}}
	c, st := newWatchedServer(t, chk)
	setupProject(t, c)
	mkTask(t, c, "A")
	if _, err := c.RefreshPullRequests(ctx, "MOD-99"); apiStatus(t, err) != http.StatusNotFound {
		t.Error("unknown task want 404")
	}
	linkDirect(t, st)
	d, err := c.RefreshPullRequests(ctx, "MOD-1")
	if err != nil || len(d.PullRequests) != 1 {
		t.Fatalf("refresh = %+v, %v", d, err)
	}
	if got := chk.seen(); len(got) != 1 {
		t.Errorf("checker calls = %v, want 1 from the refresh", got)
	}
	if p := d.PullRequests[0]; p.CheckedAt == nil || p.State == nil || *p.State != "OPEN" {
		t.Errorf("status not recorded: %+v", p)
	}
}

func TestRefreshPullRequestsCheckerError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	chk := &fakePRChecker{err: errors.New("gh down")}
	c, st := newWatchedServer(t, chk)
	setupProject(t, c)
	mkTask(t, c, "A")
	linkDirect(t, st)
	d, err := c.RefreshPullRequests(ctx, "MOD-1")
	if err != nil || len(d.PullRequests) != 1 {
		t.Fatalf("refresh = %+v, %v", d, err)
	}
	if got := chk.seen(); len(got) != 1 {
		t.Errorf("checker calls = %v, want 1 from the refresh", got)
	}
	if p := d.PullRequests[0]; p.State != nil || p.CheckedAt != nil {
		t.Errorf("fields changed on error: %+v", p)
	}
}

func TestRefreshWithoutWatcherReturnsDetail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, c := newTestServer(t)
	setupProject(t, c)
	mkTask(t, c, "A")
	if _, err := c.LinkPullRequest(ctx, "MOD-1", model.LinkPullRequestInput{URL: "https://github.com/o/r/pull/7"}); err != nil {
		t.Fatal(err)
	}
	d, err := c.RefreshPullRequests(ctx, "MOD-1")
	if err != nil || len(d.PullRequests) != 1 {
		t.Fatalf("refresh = %+v, %v", d, err)
	}
}

func TestGetTaskRunsNoCheck(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	chk := &fakePRChecker{}
	c, st := newWatchedServer(t, chk)
	setupProject(t, c)
	mkTask(t, c, "A")
	linkDirect(t, st)
	if _, err := c.GetTask(ctx, "MOD-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListTasks(ctx, model.ListOptions{}); err != nil {
		t.Fatal(err)
	}
	// A check would run in the background, so give one a moment to show up.
	time.Sleep(100 * time.Millisecond)
	if got := chk.seen(); len(got) != 0 {
		t.Errorf("GET called the checker: %v", got)
	}
}

func TestAgentHeaderReachesStore(t *testing.T) {
	t.Parallel()
	e := newAgentAPI(t, nil)
	chat, err := e.st.CreateAgentChat(t.Context(), "owner", "MOD", model.NewAgentChat{
		ConversationID: "44444444-4444-4444-4444-444444444444", Prompt: "about MOD-1", Task: "MOD-1"})
	if err != nil {
		t.Fatal(err)
	}
	patch := func(agentID string) (int, string) {
		req, err := http.NewRequest(http.MethodPatch, e.url+"/api/v1/tasks/MOD-1", strings.NewReader(`{"status":"In Progress"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+agentToken)
		if agentID != "" {
			req.Header.Set("X-Milepost-Agent", agentID)
		}
		resp, err := testHTTPClient(t).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := resp.Body.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		return resp.StatusCode, b.String()
	}
	if status, body := patch(chat.ID); status != http.StatusUnprocessableEntity || !strings.Contains(body, "A chat about a task cannot start work on it") {
		t.Errorf("with the header = %d %s, want 422 with the rule text", status, body)
	}
	if status, body := patch(""); status != http.StatusOK {
		t.Errorf("without the header = %d %s, want 200", status, body)
	}
}

func TestMoveTaskToProject(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "OTH", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	a := mkTask(t, c, "A")
	mkTask(t, c, "B")
	res, err := c.MoveTaskToProject(ctx, "mod-1", "oth")
	if err != nil {
		t.Fatal(err)
	}
	if res.Task.DisplayID != "OTH-1" || res.OldDisplayID != "MOD-1" || res.Task.ID != a.ID || res.Changes == nil {
		t.Fatalf("result = %+v", res)
	}
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil || d.DisplayID != "OTH-1" {
		t.Fatalf("GetTask(MOD-1) = %v, %v", d, err)
	}
	if _, err := c.MoveTaskToProject(ctx, "MOD-2", "MOD"); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Fatalf("same project: err = %v, want 422", err)
	}
	if _, err := c.MoveTaskToProject(ctx, "MOD-9", "OTH"); apiStatus(t, err) != http.StatusNotFound {
		t.Fatalf("unknown task: err = %v, want 404", err)
	}
}
