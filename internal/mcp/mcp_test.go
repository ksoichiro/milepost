package mcp_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost/internal/agent/host"
	"github.com/ksoichiro/milepost/internal/client"
	milepostmcp "github.com/ksoichiro/milepost/internal/mcp"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/repos"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// newSession wires a real in-process milepost server to an MCP client session.
func newSession(t *testing.T, actor string, opts ...milepostmcp.Option) (*mcp.ClientSession, *client.Client) {
	t.Helper()
	ctx := context.Background()
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	c := client.NewInProcess(server.New(st, server.Options{Version: "test"}), actor)
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Module"}); err != nil {
		t.Fatal(err)
	}

	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := milepostmcp.NewServer(c, "test", opts...).Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, c
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func text(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) != 1 {
		t.Fatalf("content = %v", res.Content)
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T", res.Content[0])
	}
	return tc.Text
}

func structured(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("structured content %s: %v", b, err)
	}
	return m
}

func TestToolsListed(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, tool := range res.Tools {
		got[tool.Name] = tool.Description
	}
	want := []string{
		"list_projects", "list_tasks", "search_tasks", "get_task", "create_task", "update_task",
		"move_task", "move_task_to_project", "delete_task", "add_comment", "update_comment", "delete_comment", "link_tasks", "unlink_tasks", "link_pull_request", "record_branch", "list_milestones", "list_labels",
		"create_milestone", "update_milestone", "delete_milestone", "list_statuses", "list_task_types", "get_usage_docs",
		"create_project",
	}
	for _, n := range want {
		if _, ok := got[n]; !ok {
			t.Errorf("tool %s missing", n)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d tools, want %d", len(got), len(want))
	}
	for _, n := range []string{"MOD-42", "category:", "open:true", "commit SHAs", "Never write"} {
		if !strings.Contains(got["list_tasks"]+got["create_task"]+got["update_task"], n) {
			t.Errorf("descriptions lack %q", n)
		}
	}
}

// A help chat denies every milepost tool except get_usage_docs by name, so a tool
// the server gains must be added to host.AllMilepostTools or it would ask the owner.
func TestAllMilepostToolsCoversServerTools(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if !slices.Contains(host.AllMilepostTools, tool.Name) {
			t.Errorf("tool %s is missing from host.AllMilepostTools", tool.Name)
		}
	}
	for _, n := range host.HelpMilepostTools {
		if !slices.Contains(host.AllMilepostTools, n) {
			t.Errorf("help tool %s is missing from host.AllMilepostTools", n)
		}
	}
}

func TestCreateAndGetTaskTool(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	res := call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "First", "body": "Hello body"})
	if res.IsError {
		t.Fatalf("create: %s", text(t, res))
	}
	id, _ := structured(t, res)["display_id"].(string)
	if id != "MOD-1" {
		t.Fatalf("display_id = %q", id)
	}
	res = call(t, cs, "get_task", map[string]any{"id": id})
	if res.IsError {
		t.Fatalf("get: %s", text(t, res))
	}
	if structured(t, res)["display_id"] != "MOD-1" {
		t.Errorf("structured = %v", res.StructuredContent)
	}
	md := text(t, res)
	for _, s := range range3("MOD-1", "First", "Hello body") {
		if !strings.Contains(md, s) {
			t.Errorf("markdown lacks %q:\n%s", s, md)
		}
	}
}

// The body rows of activity carry the whole description before and after, which
// get_task would send a second time next to body. The structured output leaves
// them out (the Markdown already says only "changed description"), other rows keep
// their values.
func TestGetTaskStructuredOmitsBodyActivityValues(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Old title", "body": "first body text"})
	if res := call(t, cs, "update_task", map[string]any{"id": "MOD-1", "body": "second body text", "title": "New title"}); res.IsError {
		t.Fatalf("update: %s", text(t, res))
	}
	res := call(t, cs, "get_task", map[string]any{"id": "MOD-1"})
	if res.IsError {
		t.Fatalf("get: %s", text(t, res))
	}
	var sawBody, sawTitle bool
	for _, row := range structured(t, res)["activity"].([]any) {
		a := row.(map[string]any)
		switch a["field"] {
		case "body":
			sawBody = true
			if a["old_value"] != nil || a["new_value"] != nil {
				t.Errorf("body activity keeps values: %v", a)
			}
		case "title":
			sawTitle = true
			if a["old_value"] != "Old title" || a["new_value"] != "New title" {
				t.Errorf("title activity lost its values: %v", a)
			}
		}
	}
	if !sawBody || !sawTitle {
		t.Errorf("activity lacks a body or title row (body=%v title=%v): %v", sawBody, sawTitle, structured(t, res)["activity"])
	}
}

func TestCreateTaskRelatedToTool(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Source"})
	res := call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Derived", "related_to": []string{"MOD-1"}})
	if res.IsError {
		t.Fatalf("create: %s", text(t, res))
	}
	res = call(t, cs, "get_task", map[string]any{"id": "MOD-2"})
	if md := text(t, res); !strings.Contains(md, "MOD-1") {
		t.Errorf("MOD-2 is not related to MOD-1:\n%s", md)
	}
	res = call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Bad", "related_to": []string{"MOD-99"}})
	if !res.IsError || !strings.Contains(text(t, res), "422") {
		t.Errorf("unknown related_to: IsError=%v %s", res.IsError, text(t, res))
	}
}

func TestTaskSummaryTools(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	res := call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "First", "summary": "asked Bob"})
	if res.IsError {
		t.Fatalf("create: %s", text(t, res))
	}
	if got := structured(t, res)["summary"]; got != "asked Bob" {
		t.Errorf("created summary = %v", got)
	}
	res = call(t, cs, "update_task", map[string]any{"id": "MOD-1", "summary": "decided: SQLite"})
	if res.IsError || structured(t, res)["summary"] != "decided: SQLite" {
		t.Fatalf("update: %s", text(t, res))
	}
	res = call(t, cs, "update_task", map[string]any{"id": "MOD-1", "clear_summary": true})
	if res.IsError || structured(t, res)["summary"] != "" {
		t.Fatalf("clear: %s", text(t, res))
	}
}

func range3(s ...string) []string { return s }

func TestListTasksToolCategoryQuery(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Open one"})
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Finished one"})
	if res := call(t, cs, "update_task", map[string]any{"id": "MOD-2", "status": "Done"}); res.IsError {
		t.Fatalf("update: %s", text(t, res))
	}
	res := call(t, cs, "list_tasks", map[string]any{"query": "category:done"})
	if res.IsError {
		t.Fatalf("list: %s", text(t, res))
	}
	items, _ := structured(t, res)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["display_id"] != "MOD-2" {
		t.Errorf("items = %v", items)
	}
}

func TestAddCommentToolActor(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Commented"})
	if res := call(t, cs, "add_comment", map[string]any{"id": "MOD-1", "body": "done in abc123"}); res.IsError {
		t.Fatalf("comment: %s", text(t, res))
	}
	md := text(t, call(t, cs, "get_task", map[string]any{"id": "MOD-1"}))
	if !strings.Contains(md, "claude-code") || !strings.Contains(md, "done in abc123") {
		t.Errorf("markdown:\n%s", md)
	}
}

func TestUpdateAndDeleteCommentTools(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Commented"})
	call(t, cs, "add_comment", map[string]any{"id": "MOD-1", "body": "merged as wrong1"})
	md := text(t, call(t, cs, "get_task", map[string]any{"id": "MOD-1"}))
	m := regexp.MustCompile(`comment ID (\w+)`).FindStringSubmatch(md)
	if m == nil {
		t.Fatalf("get_task shows no comment ID:\n%s", md)
	}
	if res := call(t, cs, "update_comment", map[string]any{"comment_id": m[1], "body": "merged as right2"}); res.IsError {
		t.Fatalf("update_comment: %s", text(t, res))
	}
	md = text(t, call(t, cs, "get_task", map[string]any{"id": "MOD-1"}))
	if !strings.Contains(md, "right2") || strings.Contains(md, "wrong1") {
		t.Errorf("markdown:\n%s", md)
	}
	if res := call(t, cs, "delete_comment", map[string]any{"comment_id": m[1]}); res.IsError {
		t.Fatalf("delete_comment: %s", text(t, res))
	}
	md = text(t, call(t, cs, "get_task", map[string]any{"id": "MOD-1"}))
	if strings.Contains(md, "right2") {
		t.Errorf("comment still shown:\n%s", md)
	}
}

func TestAPIErrorBecomesToolError(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	res := call(t, cs, "get_task", map[string]any{"id": "MOD-99"})
	if !res.IsError {
		t.Fatal("expected IsError")
	}
	if !strings.Contains(text(t, res), "404") {
		t.Errorf("text = %q", text(t, res))
	}
}

func TestOtherToolsSmoke(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	for name, args := range map[string]map[string]any{
		"list_projects":   {},
		"list_statuses":   {"project": "MOD"},
		"list_task_types": {"project": "MOD"},
		"list_milestones": {"project": "MOD"},
	} {
		if res := call(t, cs, name, args); res.IsError {
			t.Errorf("%s: %s", name, text(t, res))
		}
	}
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Alpha searchable"})
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Beta"})
	steps := []struct {
		name string
		args map[string]any
	}{
		{"search_tasks", map[string]any{"query": "searchable"}},
		{"create_milestone", map[string]any{"project": "MOD", "name": "v1", "target_date": "2030-01-01"}},
		{"update_task", map[string]any{"id": "MOD-1", "milestone": "v1", "priority": "P1"}},
		{"update_task", map[string]any{"id": "MOD-1", "clear_priority": true, "clear_milestone": true}},
		{"link_tasks", map[string]any{"a": "MOD-1", "b": "MOD-2"}},
		{"unlink_tasks", map[string]any{"a": "MOD-1", "b": "MOD-2"}},
		{"move_task", map[string]any{"id": "MOD-2", "position": "top"}},
		{"delete_task", map[string]any{"id": "MOD-2"}},
	}
	for _, s := range steps {
		if res := call(t, cs, s.name, s.args); res.IsError {
			t.Errorf("%s: %s", s.name, text(t, res))
		}
	}
	res := call(t, cs, "list_milestones", map[string]any{"project": "MOD"})
	ms, _ := structured(t, res)["items"].([]any)
	if len(ms) != 1 {
		t.Fatalf("milestones = %v", res.StructuredContent)
	}
	id := ms[0].(map[string]any)["id"].(string)
	if res := call(t, cs, "update_milestone", map[string]any{"id": id, "completed": true}); res.IsError {
		t.Errorf("update_milestone: %s", text(t, res))
	}
	if res := call(t, cs, "delete_milestone", map[string]any{"id": id}); res.IsError || structured(t, res)["deleted"] != id {
		t.Errorf("delete_milestone: %s", text(t, res))
	}

}

func TestReadTaskResource(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Resource me"})
	res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "milepost://tasks/MOD-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Contents) != 1 || res.Contents[0].MIMEType != "text/markdown" ||
		!strings.Contains(res.Contents[0].Text, "Resource me") {
		t.Errorf("contents = %+v", res.Contents)
	}
}

func TestSearchTasksTextHasNoControlCharacters(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Alpha", "body": "a zebrafish appears"})
	res := call(t, cs, "search_tasks", map[string]any{"query": "zebrafish"})
	if res.IsError {
		t.Fatalf("search: %s", text(t, res))
	}
	got := text(t, res)
	if !strings.Contains(got, "zebrafish") || strings.ContainsAny(got, "\x02\x03") {
		t.Errorf("text = %q", got)
	}
	// The structured hits are read by agents too; only the HTTP API keeps
	// the markers, for the web UI to highlight.
	hits, _ := structured(t, res)["hits"].([]any)
	if len(hits) != 1 {
		t.Fatalf("hits = %v", hits)
	}
	snippet, _ := hits[0].(map[string]any)["snippet"].(string)
	if !strings.Contains(snippet, "zebrafish") || strings.ContainsAny(snippet, "\x02\x03") {
		t.Errorf("structured snippet = %q", snippet)
	}
}

func TestGetUsageDocs(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	idx := call(t, cs, "get_usage_docs", map[string]any{})
	if idx.IsError {
		t.Fatal(text(t, idx))
	}
	for _, n := range []string{"readme", "configuration", "deploy", "skill", "webui"} {
		if !strings.Contains(text(t, idx), "- "+n+": ") {
			t.Errorf("index lacks %q:\n%s", n, text(t, idx))
		}
	}
	doc := call(t, cs, "get_usage_docs", map[string]any{"name": "deploy"})
	if doc.IsError || !strings.Contains(text(t, doc), "[updater]") {
		t.Errorf("deploy doc = %q", text(t, doc))
	}
	if res := call(t, cs, "get_usage_docs", map[string]any{"name": "nope"}); !res.IsError {
		t.Error("unknown name: expected IsError")
	}
}

func TestServerAdvertisesInstructions(t *testing.T) {
	cs, _ := newSession(t, "agent")
	got := cs.InitializeResult().Instructions
	for _, want := range []string{"repo_path", "repo_url", "refine_language", "commit", "task IDs", "search_tasks", "call link_pull_request", "related_to", "inbox", "get_usage_docs", "category todo", "TBD", "Ask during work", "shown alone"} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "mcp__") {
		t.Errorf("instructions name prefixed tools:\n%s", got)
	}
	if len(got) > 2000 {
		t.Errorf("instructions are %d bytes, want <= 2000", len(got))
	}
}

func TestListProjectsTextShowsRepoPath(t *testing.T) {
	cs, c := newSession(t, "agent")
	ctx := context.Background()
	dir := t.TempDir()
	if _, err := c.UpdateProject(ctx, "MOD", model.UpdateProjectInput{RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "BARE", Name: "Bare"}); err != nil {
		t.Fatal(err)
	}
	out := text(t, call(t, cs, "list_projects", nil))
	if !strings.Contains(out, "- MOD: Module ("+dir+")\n") {
		t.Errorf("list_projects = %q", out)
	}
	if !strings.Contains(out, "- BARE: Bare\n") {
		t.Errorf("project without repo_path should have no parentheses: %q", out)
	}
	on := true
	if _, err := c.UpdateProject(ctx, "BARE", model.UpdateProjectInput{Inbox: &on}); err != nil {
		t.Fatal(err)
	}
	out = text(t, call(t, cs, "list_projects", nil))
	if !strings.HasPrefix(out, "- BARE: Bare [inbox]\n") {
		t.Errorf("list_projects should list the inbox first and mark it: %q", out)
	}
}

func TestListProjectsShowsRepoURL(t *testing.T) {
	cs, c := newSession(t, "agent")
	ctx := context.Background()
	dir, noOrigin := t.TempDir(), t.TempDir()
	for _, args := range [][]string{
		{"-C", dir, "init", "-q"},
		{"-C", dir, "remote", "add", "origin", "https://user:token@github.com/o/r.git"},
		{"-C", noOrigin, "init", "-q"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if _, err := c.UpdateProject(ctx, "MOD", model.UpdateProjectInput{RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "NOR", Name: "NoRemote", RepoPath: &noOrigin}); err != nil {
		t.Fatal(err)
	}
	res := call(t, cs, "list_projects", nil)
	out := text(t, res)
	if !strings.Contains(out, "- MOD: Module ("+dir+") [repo: https://github.com/o/r]\n") {
		t.Errorf("text lacks the repository URL: %q", out)
	}
	if !strings.Contains(out, "- NOR: NoRemote ("+noOrigin+")\n") {
		t.Errorf("a project without an origin should show no URL: %q", out)
	}
	urls := map[string]any{}
	list, _ := structured(t, res)["items"].([]any)
	for _, it := range list {
		p := it.(map[string]any)
		urls[p["prefix"].(string)] = p["repo_url"]
		if _, ok := p["repo_path"]; !ok {
			t.Errorf("item lost the project fields: %v", p)
		}
		if _, ok := p["open_task_count"]; ok {
			t.Errorf("item carries the web UI counts: %v", p)
		}
	}
	if len(urls) != 2 || urls["MOD"] != "https://github.com/o/r" || urls["NOR"] != "" {
		t.Errorf("repo_url = %v", urls)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "user:") || strings.Contains(string(raw), "token@") {
		t.Errorf("result leaks the remote's credentials: %s", raw)
	}
}

func TestLinkPullRequestFillsLocalContext(t *testing.T) {
	ctx := context.Background()
	local := client.LocalPRContext{
		Getenv:    func(string) string { return "agent-1" },
		GitBranch: func() (string, error) { return "feat-x", nil },
	}
	cs, c := newSession(t, "agent", milepostmcp.WithLocalPRContext(local))
	if _, err := c.CreateTask(ctx, "MOD", model.CreateTaskInput{Title: "one"}); err != nil {
		t.Fatal(err)
	}
	res := call(t, cs, "link_pull_request", map[string]any{"id": "MOD-1", "url": "https://github.com/o/r/pull/33"})
	if res.IsError {
		t.Fatalf("error: %s", text(t, res))
	}
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.PullRequests) != 1 || d.PullRequests[0].Branch != "feat-x" || d.PullRequests[0].AgentID != "agent-1" {
		t.Errorf("pull requests = %+v", d.PullRequests)
	}
}

func TestLinkPullRequestWithoutLocalContext(t *testing.T) {
	ctx := context.Background()
	cs, c := newSession(t, "agent")
	if _, err := c.CreateTask(ctx, "MOD", model.CreateTaskInput{Title: "one"}); err != nil {
		t.Fatal(err)
	}
	res := call(t, cs, "link_pull_request", map[string]any{"id": "MOD-1", "url": "https://github.com/o/r/pull/33", "branch": "given"})
	if res.IsError {
		t.Fatalf("error: %s", text(t, res))
	}
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.PullRequests) != 1 || d.PullRequests[0].Branch != "given" || d.PullRequests[0].AgentID != "" {
		t.Errorf("pull requests = %+v", d.PullRequests)
	}
}

func TestRecordBranchFillsLocalContext(t *testing.T) {
	ctx := context.Background()
	local := client.LocalPRContext{
		Getenv:    func(string) string { return "agent-1" },
		GitBranch: func() (string, error) { return "feat-x", nil },
		GitHead:   func() (string, error) { return "0123abc\n", nil },
	}
	cs, c := newSession(t, "agent", milepostmcp.WithLocalPRContext(local))
	if _, err := c.CreateTask(ctx, "MOD", model.CreateTaskInput{Title: "one"}); err != nil {
		t.Fatal(err)
	}
	res := call(t, cs, "record_branch", map[string]any{"id": "MOD-1"})
	if res.IsError {
		t.Fatalf("error: %s", text(t, res))
	}
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Branches) != 1 || d.Branches[0].Branch != "feat-x" || d.Branches[0].HeadSHA != "0123abc" || d.Branches[0].AgentID != "agent-1" {
		t.Errorf("branches = %+v", d.Branches)
	}
}

func TestRecordBranchWithoutBranchIsAnError(t *testing.T) {
	ctx := context.Background()
	cs, c := newSession(t, "agent")
	if _, err := c.CreateTask(ctx, "MOD", model.CreateTaskInput{Title: "one"}); err != nil {
		t.Fatal(err)
	}
	if res := call(t, cs, "record_branch", map[string]any{"id": "MOD-1"}); !res.IsError {
		t.Errorf("want an error, got %s", text(t, res))
	}
	if res := call(t, cs, "record_branch", map[string]any{"id": "MOD-1", "branch": "given"}); res.IsError {
		t.Errorf("error: %s", text(t, res))
	}
}

func TestUpdateTaskRefusalIsReadable(t *testing.T) {
	ctx := context.Background()
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	repo := t.TempDir()
	if _, err := st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Module", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "one"}); err != nil {
		t.Fatal(err)
	}
	chat, err := st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{
		ConversationID: "44444444-4444-4444-4444-444444444444", Prompt: "about MOD-1", Task: "MOD-1"})
	if err != nil {
		t.Fatal(err)
	}
	c := client.NewInProcess(server.New(st, server.Options{Version: "test"}), "claude-code").WithAgent(chat.ID)
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := milepostmcp.NewServer(c, "test").Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	res := call(t, cs, "update_task", map[string]any{"id": "MOD-1", "status": "In Progress"})
	if !res.IsError {
		t.Fatal("update_task should be refused")
	}
	if msg := text(t, res); !strings.Contains(msg, "422") || !strings.Contains(msg, "A chat about a task cannot start work on it") {
		t.Errorf("message = %q", msg)
	}
}

// restartSession is newSession over a handler that records the restart call.
func restartSession(t *testing.T, opts ...milepostmcp.Option) (*mcp.ClientSession, *[]string) {
	t.Helper()
	var calls []string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+" "+string(b))
		if r.URL.Path == "/api/v1/agent-sessions/missing/restart" {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"no such session"}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := milepostmcp.NewServer(client.NewInProcess(h, "agent"), "test", opts...).Connect(context.Background(), t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(), t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, &calls
}

func hasTool(t *testing.T, cs *mcp.ClientSession, name string) bool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func TestRestartToolOnlyOnStdioServer(t *testing.T) {
	cs, _ := newSession(t, "agent")
	if hasTool(t, cs, "restart_agent_session") {
		t.Error("the HTTP server must not offer restart_agent_session")
	}
	cs, _ = restartSession(t, milepostmcp.WithLocalPRContext(client.LocalPRContext{Getenv: func(string) string { return "" }}))
	if !hasTool(t, cs, "restart_agent_session") {
		t.Error("the stdio server lacks restart_agent_session")
	}
}

func TestRestartToolNeedsAgentSession(t *testing.T) {
	cs, calls := restartSession(t, milepostmcp.WithLocalPRContext(client.LocalPRContext{Getenv: func(string) string { return "" }}))
	res := call(t, cs, "restart_agent_session", nil)
	if !res.IsError || !strings.Contains(text(t, res), "MILEPOST_AGENT_ID") {
		t.Errorf("result = %v %q", res.IsError, text(t, res))
	}
	if len(*calls) != 0 {
		t.Errorf("calls = %v", *calls)
	}
}

func TestRestartToolRestartsOwnSessionAfterTheTurn(t *testing.T) {
	env := map[string]string{"MILEPOST_AGENT_ID": "SESS1"}
	cs, calls := restartSession(t, milepostmcp.WithLocalPRContext(client.LocalPRContext{Getenv: func(k string) string { return env[k] }}))
	res := call(t, cs, "restart_agent_session", nil)
	if res.IsError {
		t.Fatalf("error: %s", text(t, res))
	}
	if want := []string{`POST /api/v1/agent-sessions/SESS1/restart {"after_turn":true}`}; !slices.Equal(*calls, want) {
		t.Errorf("calls = %q, want %q", *calls, want)
	}
	if !strings.Contains(text(t, res), "end your turn") {
		t.Errorf("text = %q", text(t, res))
	}
}

func TestRestartToolReportsAPIError(t *testing.T) {
	env := map[string]string{"MILEPOST_AGENT_ID": "missing"}
	cs, _ := restartSession(t, milepostmcp.WithLocalPRContext(client.LocalPRContext{Getenv: func(k string) string { return env[k] }}))
	res := call(t, cs, "restart_agent_session", nil)
	if !res.IsError || !strings.Contains(text(t, res), "404") {
		t.Errorf("result = %v %q", res.IsError, text(t, res))
	}
}

func TestListProjectsShowsLanguage(t *testing.T) {
	cs, c := newSession(t, "codex")
	lang := "ja"
	if _, err := c.UpdateProject(context.Background(), "MOD", model.UpdateProjectInput{RefineLanguage: &lang}); err != nil {
		t.Fatal(err)
	}
	res := call(t, cs, "list_projects", map[string]any{})
	if res.IsError {
		t.Fatal(text(t, res))
	}
	if got := text(t, res); !strings.Contains(got, "language: ja") {
		t.Errorf("list_projects text lacks the project language: %q", got)
	}
}

// An agent must not be able to start a server update through MCP.
func TestNoUpdaterTool(t *testing.T) {
	cs, _ := newSession(t, "claude-code")
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if strings.Contains(tool.Name, "updater") || strings.Contains(tool.Name, "server") {
			t.Errorf("tool %q looks like a server update", tool.Name)
		}
	}
}

func TestMoveTaskToProjectTool(t *testing.T) {
	cs, c := newSession(t, "claude-code")
	if _, err := c.CreateProject(context.Background(), model.CreateProjectInput{Prefix: "OTH", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "Wanderer"})
	res := call(t, cs, "move_task_to_project", map[string]any{"id": "MOD-1", "project": "OTH"})
	if res.IsError || !strings.Contains(text(t, res), "Moved MOD-1 to OTH-1") {
		t.Fatalf("move_task_to_project: %s", text(t, res))
	}
	got := call(t, cs, "get_task", map[string]any{"id": "MOD-1"})
	if got.IsError || structured(t, got)["display_id"] != "OTH-1" {
		t.Fatalf("get_task MOD-1 = %v", got.StructuredContent)
	}
	if res := call(t, cs, "move_task_to_project", map[string]any{"id": "OTH-1", "project": "OTH"}); !res.IsError {
		t.Fatal("moving to the same project should be an error")
	}
}

func TestLabelTools(t *testing.T) {
	cs, c := newSession(t, "claude-code")
	ctx := context.Background()
	for _, n := range []string{"bug", "needs check"} {
		if _, err := c.CreateLabel(ctx, "MOD", model.CreateLabelInput{Name: n, Description: n + " desc"}); err != nil {
			t.Fatal(err)
		}
	}

	res := call(t, cs, "list_labels", map[string]any{"project": "MOD"})
	if res.IsError {
		t.Fatalf("list_labels: %s", text(t, res))
	}
	if got := text(t, res); !strings.Contains(got, "- bug: bug desc") || !strings.Contains(got, "- needs check: needs check desc") {
		t.Errorf("list_labels text = %q", got)
	}
	if ls, _ := structured(t, res)["items"].([]any); len(ls) != 2 {
		t.Errorf("list_labels items = %v", res.StructuredContent)
	}

	res = call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "x", "labels": []string{"BUG"}})
	if res.IsError {
		t.Fatalf("create_task: %s", text(t, res))
	}
	res = call(t, cs, "update_task", map[string]any{"id": "MOD-1", "add_labels": []string{"needs check"}})
	if res.IsError {
		t.Fatalf("update_task add: %s", text(t, res))
	}
	if got := text(t, res); !strings.Contains(got, "Labels: bug, needs check") {
		t.Errorf("update_task text = %q", got)
	}
	if got := text(t, call(t, cs, "get_task", map[string]any{"id": "MOD-1"})); !strings.Contains(got, "- Labels: bug, needs check\n") {
		t.Errorf("get_task text = %q", got)
	}

	res = call(t, cs, "update_task", map[string]any{"id": "MOD-1", "remove_labels": []string{"bug"}})
	if res.IsError {
		t.Fatalf("update_task remove: %s", text(t, res))
	}
	res = call(t, cs, "update_task", map[string]any{"id": "MOD-1", "labels": []string{"bug"}})
	if res.IsError {
		t.Fatalf("update_task replace: %s", text(t, res))
	}
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Labels) != 1 || d.Labels[0].Name != "bug" {
		t.Fatalf("labels after replace = %v", d.Labels)
	}
	res = call(t, cs, "update_task", map[string]any{"id": "MOD-1", "clear_labels": true})
	if res.IsError {
		t.Fatalf("update_task clear: %s", text(t, res))
	}
	if got := text(t, call(t, cs, "get_task", map[string]any{"id": "MOD-1"})); strings.Contains(got, "- Labels:") {
		t.Errorf("get_task after clear = %q", got)
	}

	// An unknown name is refused, and the error says where to look.
	res = call(t, cs, "update_task", map[string]any{"id": "MOD-1", "add_labels": []string{"nope"}})
	if !res.IsError || !strings.Contains(text(t, res), "unknown label nope") || !strings.Contains(text(t, res), "list_labels") {
		t.Errorf("unknown label: error=%v %q", res.IsError, text(t, res))
	}
	res = call(t, cs, "create_task", map[string]any{"project": "MOD", "title": "y", "labels": []string{"nope"}})
	if !res.IsError || !strings.Contains(text(t, res), "list_labels") {
		t.Errorf("create unknown label: error=%v %q", res.IsError, text(t, res))
	}
	res = call(t, cs, "update_task", map[string]any{"id": "MOD-1", "labels": []string{"bug"}, "clear_labels": true})
	if !res.IsError {
		t.Errorf("labels with clear_labels: %q", text(t, res))
	}
}

// newSessionWithServer is newSession with the given server options, for tools
// that need more than the store (create_project needs a repos directory). With
// listen the server gets a URL of its own, for a runner to connect to.
func newSessionWithServer(t *testing.T, opts server.Options, listen ...func(url string)) (*mcp.ClientSession, *client.Client) {
	t.Helper()
	ctx := context.Background()
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	opts.Version = "test"
	srv := server.New(st, opts)
	c := client.NewInProcess(srv, "claude-code")
	for _, f := range listen {
		ts := httptest.NewServer(srv)
		t.Cleanup(ts.Close)
		c = client.New(ts.URL, "claude-code", opts.Token)
		f(ts.URL)
	}
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Module"}); err != nil {
		t.Fatal(err)
	}
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := milepostmcp.NewServer(c, "test").Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, c
}

// newSessionWithRunner is newSessionWithServer with a runner on another machine
// as the only default runner. It has not connected yet.
func newSessionWithRunner(t *testing.T) (*mcp.ClientSession, *client.Client, *client.Runner) {
	t.Helper()
	var url string
	cs, c := newSessionWithServer(t, server.Options{Token: "secret", Repos: repos.New(t.TempDir())}, func(u string) { url = u })
	added, err := c.AddRunner(t.Context(), "studio")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := client.NewRunner(url, "").Register(t.Context(), added.Code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetDefaultRunners(t.Context(), []string{"studio"}); err != nil {
		t.Fatal(err)
	}
	return cs, c, client.NewRunner(url, reg.Token)
}

func TestCreateProjectToolNamesTheRunnerAndPath(t *testing.T) {
	cs, c, r := newSessionWithRunner(t)
	if _, err := r.Heartbeat(t.Context(), model.RunnerHeartbeat{InstanceID: "i1", Starting: true, Protocol: model.RunnerProtocol,
		Capabilities: model.RunnerCapabilities{Tools: map[string]model.RunnerTool{"git": {Found: true}}}}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		got, err := r.Claim(t.Context(), model.RunnerClaimRequest{InstanceID: "i1", Class: model.RunnerClassOps, Slots: 1}, 30*time.Second)
		if err != nil || len(got.Jobs) != 1 {
			t.Errorf("claim = %+v, %v", got, err)
			return
		}
		if err := r.Report(t.Context(), got.Jobs[0].ID, model.RunnerJobReport{ClaimToken: got.Jobs[0].ClaimToken,
			Outcome: model.RunnerOutcomeSuccess, Result: json.RawMessage(`{"output":"/repos/idea"}`)}); err != nil {
			t.Error(err)
		}
	}()
	res := call(t, cs, "create_project", map[string]any{"prefix": "IDEA", "name": "Idea"})
	<-done
	out := text(t, res)
	if res.IsError || !strings.Contains(out, "/repos/idea on the runner studio") || !strings.Contains(out, "auto start are on") {
		t.Fatalf("create_project: %s", out)
	}
	p, err := c.GetProject(t.Context(), "IDEA")
	if err != nil {
		t.Fatal(err)
	}
	if !p.RefineAutoStart || !p.AgentAutoStart || p.Integration != model.IntegrationLocalMerge {
		t.Errorf("project = %+v", p)
	}
}

func TestCreateProjectToolSaysWhatTheRepositoryWaitsFor(t *testing.T) {
	cs, c, _ := newSessionWithRunner(t)
	res := call(t, cs, "create_project", map[string]any{"prefix": "IDEA", "name": "Idea"})
	out := text(t, res)
	if res.IsError || !strings.Contains(out, "waits for the runner studio (") || !strings.Contains(out, "auto start are off") {
		t.Fatalf("create_project: %s", out)
	}
	p, err := c.GetProject(t.Context(), "IDEA")
	if err != nil {
		t.Fatal(err)
	}
	if p.RefineAutoStart || p.AgentAutoStart || p.RepoCreation == nil {
		t.Errorf("project = %+v", p)
	}
}

func TestCreateProjectToolMakesARepositoryAndTurnsOnAutoStarts(t *testing.T) {
	// git init commits a README: CI runners have no identity, and the owner's
	// global config may sign commits.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	root := t.TempDir()
	cs, c := newSessionWithServer(t, server.Options{Repos: repos.New(root)})
	res := call(t, cs, "create_project", map[string]any{
		"prefix": "IDEA", "name": "Idea", "description": "A new idea", "refine_language": "Japanese",
	})
	if res.IsError {
		t.Fatalf("create_project: %s", text(t, res))
	}
	out := text(t, res)
	for _, want := range []string{"IDEA", filepath.Join(root, "idea"), "Refine auto start", "Agent auto start"} {
		if !strings.Contains(out, want) {
			t.Errorf("text %q lacks %q", out, want)
		}
	}
	p, err := c.GetProject(context.Background(), "IDEA")
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath == nil || *p.RepoPath != filepath.Join(root, "idea") || !p.RepoManaged {
		t.Errorf("repo_path = %v, managed = %v", p.RepoPath, p.RepoManaged)
	}
	if !p.RefineAutoStart || !p.AgentAutoStart {
		t.Errorf("refine_auto_start = %v, agent_auto_start = %v", p.RefineAutoStart, p.AgentAutoStart)
	}
	if p.Description != "A new idea" || p.RefineLanguage == nil || *p.RefineLanguage != "Japanese" {
		t.Errorf("description = %q, refine_language = %v", p.Description, p.RefineLanguage)
	}
}

func TestCreateProjectToolSaysWhenTheRepositoryFailed(t *testing.T) {
	cs, c := newSessionWithServer(t, server.Options{})
	res := call(t, cs, "create_project", map[string]any{"prefix": "IDEA", "name": "Idea"})
	if !res.IsError {
		t.Fatalf("create_project without a repos directory succeeded: %s", text(t, res))
	}
	if out := text(t, res); !strings.Contains(out, "IDEA was created without a repository") || !strings.Contains(out, "Create repository") {
		t.Errorf("text = %q", out)
	}
	if _, err := c.GetProject(context.Background(), "IDEA"); err != nil {
		t.Errorf("project not kept: %v", err)
	}
}

func TestCreateProjectToolRefusesAPrefixInUse(t *testing.T) {
	cs, _ := newSessionWithServer(t, server.Options{Repos: repos.New(t.TempDir())})
	res := call(t, cs, "create_project", map[string]any{"prefix": "MOD", "name": "Again"})
	if !res.IsError {
		t.Fatalf("create_project with a prefix in use succeeded: %s", text(t, res))
	}
}
