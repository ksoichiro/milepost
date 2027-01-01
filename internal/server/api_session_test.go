package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/client"
	milepostmcp "github.com/ksoichiro/milepost/internal/mcp"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// sessionEnv is a server with a runner, a session on it and the token of that
// session. RUN lists the runner, OTH does not and INB is the Inbox.
type sessionEnv struct {
	*testing.T
	st       *store.Store
	h        http.Handler
	runnerID string
	sid      string
	token    string
	// ids has the path parameters that name something in a project.
	ids map[string]map[string]string
}

func newSessionEnv(t *testing.T) *sessionEnv {
	t.Helper()
	ctx := t.Context()
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "milepost.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := &sessionEnv{T: t, st: st, ids: map[string]map[string]string{}}
	e.h = New(st, Options{Version: "test", Token: "secret", Agent: agent.NewManager(st, agent.ManagerConfig{
		Images: images.New(t.TempDir()), PendingImages: images.NewPendingStore(t.TempDir()),
		Spawn: func(string) (agent.HostProcess, error) { return agent.HostProcess{}, nil }})})
	en, err := st.AddRunner(ctx, "studio")
	e.must(err)
	reg, err := st.RegisterRunner(ctx, en.Code)
	e.must(err)
	e.runnerID = reg.RunnerID
	repo := t.TempDir()
	for _, p := range []string{"RUN", "OTH"} {
		_, err := st.CreateProject(ctx, "owner", model.CreateProjectInput{Prefix: p, Name: p, RepoPath: &repo})
		e.must(err)
		task, err := st.CreateTask(ctx, "owner", p, model.CreateTaskInput{Title: "work"})
		e.must(err)
		id, err := model.ParseDisplayID(task.DisplayID)
		e.must(err)
		c, err := st.AddComment(ctx, "tester", id, model.CreateCommentInput{Body: "note"})
		e.must(err)
		m, err := st.CreateMilestone(ctx, "owner", p, model.CreateMilestoneInput{Name: "one"})
		e.must(err)
		e.ids[p] = map[string]string{"projects": p, "tasks": task.DisplayID, "comments": c.ID, "milestones": m.ID}
	}
	_, err = st.SetProjectRunners(ctx, "owner", "RUN", []model.ProjectRunnerInput{{Runner: "studio", RepoPath: "/work/run"}})
	e.must(err)
	e.sid = e.session("RUN-1")
	e.token, err = st.IssueSessionToken(ctx, e.sid, e.runnerID)
	e.must(err)
	e.ids["RUN"]["agent-sessions"] = e.sid
	e.ids["OTH"]["agent-sessions"] = e.session("OTH-1")
	return e
}

func (e *sessionEnv) must(err error) {
	e.Helper()
	if err != nil {
		e.Fatal(err)
	}
}

func (e *sessionEnv) session(display string) string {
	e.Helper()
	id, err := model.ParseDisplayID(display)
	e.must(err)
	a, err := e.st.CreateAgentSession(e.Context(), "owner", id, model.NewAgentSession{ConversationID: "c-" + display, PermissionMode: "auto"})
	e.must(err)
	return a.ID
}

func (e *sessionEnv) do(method, path, body string, header ...string) (int, string) {
	e.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("X-Milepost-Actor", "tester")
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	b, _ := io.ReadAll(w.Body)
	var p struct{ Detail string }
	_ = json.Unmarshal(b, &p)
	return w.Code, p.Detail
}

// path fills the parameters of a route with things of one project.
func (e *sessionEnv) path(pattern, project string) string {
	parts := strings.Split(pattern, "/")
	for i, p := range parts {
		if !strings.HasPrefix(p, "{") {
			continue
		}
		id := e.ids[project][parts[i-1]]
		if id == "" {
			id = "x1"
		}
		parts[i] = id
	}
	return strings.Join(parts, "/")
}

// openToSessions is the decision for every route a session token opens: "read"
// for any project, "write" for projects that list the runner, "own" for the
// session itself. A route that is not here has to answer 403.
var openToSessions = map[string]string{
	"GET /agent-sessions/{sid}/host":                 "own",
	"POST /agent-sessions/{sid}/events":              "own",
	"GET /agent-sessions/{sid}/commands":             "own",
	"POST /agent-sessions/{sid}/commands/{cid}/ack":  "own",
	"POST /agent-sessions/{sid}/commands/{cid}/fail": "own",
	"POST /agent-sessions/{sid}/images":              "own",
	"GET /agent-sessions/{sid}/images/{id}":          "own",
	"POST /agent-sessions/{sid}/restart":             "own",

	"GET /projects":                     "read",
	"GET /projects/{prefix}":            "read",
	"GET /projects/{prefix}/labels":     "read",
	"GET /projects/{prefix}/milestones": "read",
	"GET /projects/{prefix}/moved-out":  "read",
	"GET /projects/{prefix}/statuses":   "read",
	"GET /projects/{prefix}/task-types": "read",
	"GET /milestones/{id}":              "read",
	"GET /tasks":                        "read",
	"GET /tasks/{id}":                   "read",
	"GET /tasks/{id}/comments":          "read",
	"GET /tasks/{id}/descendants":       "read",
	"GET /tasks/{id}/images/{image}":    "read",
	"GET /search":                       "read",
	"GET /work-kinds":                   "read",
	"GET /refine/status":                "read",

	"POST /projects/{prefix}/tasks":            "write",
	"POST /projects/{prefix}/milestones":       "write",
	"PATCH /milestones/{id}":                   "write",
	"DELETE /milestones/{id}":                  "write",
	"POST /milestones/{id}/move":               "write",
	"PATCH /tasks/{id}":                        "write",
	"POST /tasks/{id}/move":                    "write",
	"POST /tasks/{id}/project":                 "write",
	"POST /tasks/{id}/comments":                "write",
	"PATCH /comments/{id}":                     "write",
	"DELETE /comments/{id}":                    "write",
	"POST /tasks/{id}/images":                  "write",
	"POST /tasks/{id}/relations":               "write",
	"DELETE /tasks/{id}/relations/{other}":     "write",
	"POST /tasks/{id}/pull-requests":           "write",
	"DELETE /tasks/{id}/pull-requests/{pr_id}": "write",
	"POST /tasks/{id}/branches":                "write",
	"DELETE /tasks/{id}/branches/{branch_id}":  "write",
}

// otherAuth reports the routes that do not take a session token at all.
func otherAuth(route string) bool {
	return route == "GET /health" || strings.Contains(route, " /runner/")
}

func TestSessionTokenRoutes(t *testing.T) {
	t.Parallel()
	r := chi.NewRouter()
	registerAPI(r, nil, Options{Version: "test"})
	var routes []string
	if err := chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/api/") {
			routes = append(routes, method+" "+strings.TrimPrefix(route, "/api/v1"))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(routes) < 100 {
		t.Fatalf("only %d routes found", len(routes))
	}
	for route := range openToSessions {
		if !slices.Contains(routes, route) {
			t.Errorf("%s is in the table but not registered", route)
		}
	}
	for _, route := range routes {
		if otherAuth(route) {
			continue
		}
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			method, pattern, _ := strings.Cut(route, " ")
			if !strings.HasPrefix(pattern, "/api/") {
				pattern = "/api/v1" + pattern
			}
			class := openToSessions[route]
			for project, want := range map[string]bool{"RUN": class != "", "OTH": class == "read"} {
				if !strings.Contains(pattern, "{") {
					want = class != ""
				}
				e := newSessionEnv(t)
				code, detail := e.do(method, e.path(pattern, project), "{}", "X-Milepost-Host-Token", "h1")
				if open := code != http.StatusForbidden && code != http.StatusUnauthorized && code != http.StatusGone; open != want {
					t.Errorf("%s for %s: %d %q, want open = %v", route, project, code, detail, want)
				}
			}
		})
	}
}

func TestSessionTokenIsNotForMCP(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	if code, _ := e.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); code != http.StatusUnauthorized {
		t.Fatalf("/mcp answered %d", code)
	}
}

func TestSessionTokenRefusals(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	inbox := true
	_, err := e.st.CreateProject(t.Context(), "owner", model.CreateProjectInput{Prefix: "INB", Name: "Inbox"})
	e.must(err)
	_, err = e.st.UpdateProject(t.Context(), "owner", "INB", model.UpdateProjectInput{Inbox: &inbox})
	e.must(err)
	events := "/api/v1/agent-sessions/" + e.sid + "/events"
	for _, tc := range []struct {
		name, method, path, body string
		header                   []string
		code                     int
		detail                   string
	}{
		{"no host token", "POST", events, `{"events":[]}`, nil, 403, "X-Milepost-Host-Token"},
		{"another session in the header", "GET", "/api/v1/projects", "", []string{"X-Milepost-Agent", "other"}, 403, "another session"},
		{"escaped path", "GET", "/api/v1/projects/RUN%2Flabels", "", nil, 403, "not open"},
		{"new project", "POST", "/api/v1/projects", `{"prefix":"NEW","name":"New"}`, nil, 403, "cannot create projects"},
		{"launch a project", "POST", "/api/v1/project-launches", `{"prefix":"NEW","name":"New"}`, nil, 403, "cannot create projects"},
		{"delete a task", "DELETE", "/api/v1/tasks/RUN-1", "", nil, 403, "cannot delete tasks"},
		{"task in the Inbox", "POST", "/api/v1/projects/INB/tasks", `{"title":"idea"}`, nil, 201, ""},
		{"change a task in the Inbox", "PATCH", "/api/v1/tasks/INB-1", `{"title":"other"}`, nil, 403, "does not list"},
		{"move a task out of the Inbox", "POST", "/api/v1/tasks/INB-1/project", `{"project":"RUN"}`, nil, 403, "does not list"},
		{"move to another project", "POST", "/api/v1/tasks/RUN-1/project", `{"project":"OTH"}`, nil, 403, "does not list"},
	} {
		if code, detail := e.do(tc.method, tc.path, tc.body, tc.header...); code != tc.code || !strings.Contains(detail, tc.detail) {
			t.Errorf("%s: %d %q, want %d %q", tc.name, code, detail, tc.code, tc.detail)
		}
	}
}

// asChat makes the token of e that of an Ask chat on the runner. An empty task
// makes a chat about the project alone.
func (e *sessionEnv) asChat(project, task string) {
	e.Helper()
	a, err := e.st.CreateAgentChat(e.Context(), "owner", project, model.NewAgentChat{Prompt: "an idea", Task: task, ConversationID: "c-chat-" + project + task})
	e.must(err)
	e.sid = a.ID
	e.token, err = e.st.IssueSessionToken(e.Context(), a.ID, e.runnerID)
	e.must(err)
}

// withInbox adds the Inbox with one idea, INB-1, and another task, INB-2.
func (e *sessionEnv) withInbox() {
	e.Helper()
	inbox := true
	_, err := e.st.CreateProject(e.Context(), "owner", model.CreateProjectInput{Prefix: "INB", Name: "Inbox"})
	e.must(err)
	_, err = e.st.UpdateProject(e.Context(), "owner", "INB", model.UpdateProjectInput{Inbox: &inbox})
	e.must(err)
	for _, title := range []string{"idea", "other idea"} {
		_, err = e.st.CreateTask(e.Context(), "owner", "INB", model.CreateTaskInput{Title: title})
		e.must(err)
	}
}

// gitOnline makes the runner one that can make a repository.
func (e *sessionEnv) gitOnline() {
	e.Helper()
	_, err := e.st.HeartbeatRunner(e.Context(), e.runnerID, model.RunnerHeartbeat{InstanceID: "i1", Starting: true, Protocol: model.RunnerProtocol,
		Capabilities: model.RunnerCapabilities{Tools: map[string]model.RunnerTool{"git": {Found: true}}}})
	e.must(err)
}

// answerRepo is the runner making one repository. The result is what it reports.
func (e *sessionEnv) answerRepo(result string) {
	done := make(chan struct{})
	// The context of the test ends before its cleanups, so this never hangs when
	// no repository is asked for.
	e.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		for e.Context().Err() == nil {
			got, err := e.st.ClaimRunnerJobs(e.Context(), e.runnerID, model.RunnerClaimRequest{InstanceID: "i1", Class: model.RunnerClassOps, Slots: 1})
			if err != nil {
				if e.Context().Err() == nil {
					e.Error(err)
				}
				return
			}
			for _, j := range got.Jobs {
				if j.Kind != model.RunnerJobRepoCreate {
					continue
				}
				if err := e.st.ReportRunnerJob(e.Context(), e.runnerID, j.ID, model.RunnerJobReport{ClaimToken: j.ClaimToken,
					Outcome: model.RunnerOutcomeSuccess, Result: json.RawMessage(result)}); err != nil {
					e.Error(err)
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
}

func (e *sessionEnv) mcp() *mcp.ClientSession {
	e.Helper()
	ts := httptest.NewServer(e.h)
	e.Cleanup(ts.Close)
	c := client.New(ts.URL, "tester", e.token).WithHTTPClient(ts.Client()).WithAgent(e.sid)
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := milepostmcp.NewServer(c, "test").Connect(e.Context(), t1, nil)
	e.must(err)
	e.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(e.Context(), t2, nil)
	e.must(err)
	e.Cleanup(func() { _ = cs.Close() })
	return cs
}

// An idea in the Inbox becomes a project from its Ask chat on a runner, with
// the tools the chat's instructions name.
func TestAskChatOnARunnerLaunchesAProject(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	e.withInbox()
	e.gitOnline()
	// The default list does not name the chat's runner.
	_, err := e.st.SetDefaultRunners(t.Context(), "owner", []string{"local"})
	e.must(err)
	e.asChat("INB", "INB-1")
	cs := e.mcp()
	tool := func(name string, args map[string]any) string {
		t.Helper()
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		e.must(err)
		text := res.Content[0].(*mcp.TextContent).Text
		if res.IsError {
			t.Fatalf("%s: %s", name, text)
		}
		return text
	}

	e.answerRepo(`{"output":"/repos/new"}`)
	out := tool("create_project", map[string]any{"prefix": "NEW", "name": "New", "description": "An idea", "refine_language": "Japanese"})
	if !strings.Contains(out, "/repos/new on the runner studio") || !strings.Contains(out, "auto start are on") {
		t.Errorf("create_project: %s", out)
	}
	p, err := e.st.GetProject(t.Context(), "NEW")
	e.must(err)
	if !p.RefineAutoStart || !p.AgentAutoStart || p.RepoPath != nil || p.Integration != model.IntegrationLocalMerge ||
		p.Description != "An idea" || p.RefineLanguage == nil || *p.RefineLanguage != "Japanese" {
		t.Errorf("project = %+v", p)
	}
	list, err := e.st.ProjectRunners(t.Context(), "NEW")
	e.must(err)
	if len(list) != 1 || list[0].Name != "studio" {
		t.Errorf("runners = %+v, want studio alone", list)
	}

	tool("move_task_to_project", map[string]any{"id": "INB-1", "project": "NEW"})
	tool("create_task", map[string]any{"project": "NEW", "title": "Build the PoC", "parent": "NEW-1", "status": "Todo"})
	tool("update_task", map[string]any{"id": "NEW-1", "summary": "Launched as NEW: PoC in NEW-2"})
	tool("add_comment", map[string]any{"id": "NEW-1", "body": "Created the project"})

	for _, tc := range []struct{ name, method, path, body, detail string }{
		{"settings of the new project", "PATCH", "/api/v1/projects/NEW", `{"name":"Other"}`, "cannot change project settings"},
		{"settings of another project", "PATCH", "/api/v1/projects/OTH", `{"agent_auto_start":true}`, "cannot change project settings"},
		{"plain project", "POST", "/api/v1/projects", `{"prefix":"TWO","name":"Two"}`, "cannot create projects"},
		{"repository of another project", "POST", "/api/v1/projects/INB/repository", `{}`, "cannot create repositories"},
		{"another task of the Inbox", "POST", "/api/v1/tasks/INB-2/project", `{"project":"NEW"}`, "does not list"},
	} {
		if code, detail := e.do(tc.method, tc.path, tc.body); code != http.StatusForbidden || !strings.Contains(detail, tc.detail) {
			t.Errorf("%s: %d %q, want 403 %q", tc.name, code, detail, tc.detail)
		}
	}
}

func TestAskChatOnARunnerMovesItsTaskOnlyToAProjectOfTheRunner(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	e.withInbox()
	e.asChat("INB", "INB-1")
	if code, detail := e.do("POST", "/api/v1/tasks/INB-1/project", `{"project":"OTH"}`); code != http.StatusForbidden || !strings.Contains(detail, "does not list") {
		t.Errorf("to a project that does not list the runner: %d %q", code, detail)
	}
	if code, detail := e.do("POST", "/api/v1/tasks/INB-1/project", `{"project":"RUN"}`); code != http.StatusOK {
		t.Errorf("to a project that lists the runner: %d %q", code, detail)
	}
}

// The chat's instructions tell it to keep its task up to date, which has to work
// where no runner is listed. Nothing else in that project opens with it.
func TestAskChatOnARunnerWritesItsOwnTaskOnly(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	e.withInbox()
	other, err := e.st.AddComment(t.Context(), "tester", model.DisplayID{Prefix: "INB", Number: 1}, model.CreateCommentInput{Body: "note"})
	e.must(err)
	taskToken := e.token
	writes := []struct{ name, method, path, body string }{
		{"update", "PATCH", "", `{"title":"better idea","body":"settled"}`},
		{"status", "PATCH", "", `{"status":"Todo"}`},
		{"comment", "POST", "/comments", `{"body":"why"}`},
		{"image for an update or a comment", "POST", "/images", "x"},
	}
	refused := func(name, method, path, body string) {
		t.Helper()
		if code, detail := e.do(method, path, body); code != http.StatusForbidden || !strings.Contains(detail, "does not list") {
			t.Errorf("%s: %d %q, want 403", name, code, detail)
		}
	}

	e.asChat("INB", "INB-1")
	for _, w := range writes {
		if code, detail := e.do(w.method, "/api/v1/tasks/INB-1"+w.path, w.body); code == http.StatusForbidden || (w.path != "/images" && code >= 300) {
			t.Errorf("%s of the chat's task: %d %q", w.name, code, detail)
		}
		refused(w.name+" of another task of the Inbox", w.method, "/api/v1/tasks/INB-2"+w.path, w.body)
		refused(w.name+" of a task of another project", w.method, "/api/v1/tasks/OTH-1"+w.path, w.body)
	}
	got, err := e.st.GetTask(t.Context(), model.DisplayID{Prefix: "INB", Number: 1})
	e.must(err)
	if got.Title != "better idea" || got.StatusName != "Todo" {
		t.Errorf("task = %q in %q", got.Title, got.StatusName)
	}
	if code, _ := e.do("PATCH", "/api/v1/tasks/INB-1", `{"status":"In Progress"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("the chat's task to In Progress: %d, want 422", code)
	}
	refused("link of the chat's task", "POST", "/api/v1/tasks/INB-1/relations", `{"other":"INB-2"}`)
	refused("change of a comment", "PATCH", "/api/v1/comments/"+other.ID, `{"body":"x"}`)

	e.asChat("INB", "")
	for _, w := range writes {
		refused(w.name+" from a chat about the project", w.method, "/api/v1/tasks/INB-1"+w.path, w.body)
	}
	e.token = taskToken
	for _, w := range writes {
		refused(w.name+" from a task session", w.method, "/api/v1/tasks/INB-1"+w.path, w.body)
	}
}

// What a launch cannot finish is named, and nothing else is opened by it.
func TestProjectLaunchFromARunner(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	e.gitOnline()
	e.asChat("RUN", "")
	launch := func(body string) (int, model.ProjectLaunch) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/project-launches", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+e.token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, req)
		var out model.ProjectLaunch
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, _ := launch(`{"prefix":"RUN","name":"Again"}`); code != http.StatusConflict {
		t.Errorf("a prefix in use: %d, want 409", code)
	}
	if code, _ := launch(`{"prefix":"BAD","name":"Bad","merge_check_command":"true"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("another setting: %d, want 422", code)
	}
	if _, err := e.st.GetProject(t.Context(), "BAD"); err == nil {
		t.Error("the refused request created a project")
	}

	e.answerRepo(`{"error":{"message":"/repos/new exists already"}}`)
	code, out := launch(`{"prefix":"NEW","name":"New"}`)
	if code != http.StatusCreated || out.Project == nil || out.Project.Prefix != "NEW" || out.Incomplete == nil ||
		out.Incomplete.Step != model.LaunchStepRepository || !strings.Contains(out.Incomplete.Reason, "/repos/new exists already") {
		t.Fatalf("launch = %d %+v", code, out)
	}
	p, err := e.st.GetProject(t.Context(), "NEW")
	e.must(err)
	if p.RefineAutoStart || p.AgentAutoStart {
		t.Errorf("auto starts are on without a repository: %+v", p)
	}

	help, err := e.st.CreateHelpChat(t.Context(), "owner", model.NewAgentChat{Prompt: "how?", ConversationID: "c-help"})
	e.must(err)
	e.token, err = e.st.IssueSessionToken(t.Context(), help.ID, e.runnerID)
	e.must(err)
	if code, _ := launch(`{"prefix":"TWO","name":"Two"}`); code != http.StatusForbidden {
		t.Errorf("a help chat: %d, want 403", code)
	}
}

func TestEndedSessionTokenAnswers410ToItsHost(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	base := "/api/v1/agent-sessions/" + e.sid
	hostCalls := [][2]string{{"GET", base + "/host"}, {"POST", base + "/events"}, {"GET", base + "/commands"},
		{"POST", base + "/commands/c1/ack"}, {"POST", base + "/commands/c1/fail"}, {"GET", base + "/images/x1"}}
	check := func(want int) {
		t.Helper()
		for _, c := range hostCalls {
			if code, _ := e.do(c[0], c[1], "{}", "X-Milepost-Host-Token", "h1"); code != want {
				t.Errorf("%s %s: %d, want %d", c[0], c[1], code, want)
			}
		}
	}
	e.must(e.st.EndSessionTokens(t.Context(), e.sid))
	check(http.StatusGone)
	if code, _ := e.do("GET", "/api/v1/projects", ""); code != http.StatusUnauthorized {
		t.Errorf("an ended token reads projects: %d", code)
	}

	var err error
	e.token, err = e.st.IssueSessionToken(t.Context(), e.sid, e.runnerID)
	e.must(err)
	_, err = e.st.RevokeRunner(t.Context(), "studio")
	e.must(err)
	check(http.StatusGone)
	e.token = "mpst_unknown"
	check(http.StatusUnauthorized)
}

// An agent finds the project of its checkout by repo_path, so it gets the path
// on its own machine.
func TestSessionTokenGetsThePathOnItsRunner(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	paths := func(token string) map[string]string {
		ps, err := client.New(ts.URL, "tester", token).WithHTTPClient(ts.Client()).ListProjects(t.Context(), false)
		e.must(err)
		out := map[string]string{}
		for _, p := range ps {
			if p.RepoPath != nil {
				out[p.Prefix] = *p.RepoPath
			}
			if len(p.RunnerPaths) > 0 {
				out[p.Prefix+" on "+p.RunnerPaths[0].Runner] = p.RunnerPaths[0].RepoPath
			}
		}
		return out
	}
	if got := paths(e.token); len(got) != 2 || got["RUN"] != "/work/run" || got["RUN on studio"] != "/work/run" {
		t.Errorf("with a session token: %v", got)
	}
	if got := paths("secret"); got["RUN"] == "/work/run" || got["OTH"] == "" || got["RUN on studio"] != "/work/run" {
		t.Errorf("with the server token: %v", got)
	}
	p, err := client.New(ts.URL, "tester", e.token).WithHTTPClient(ts.Client()).GetProject(t.Context(), "RUN")
	e.must(err)
	if p.RepoPath == nil || *p.RepoPath != "/work/run" {
		t.Errorf("get project: repo_path = %v", p.RepoPath)
	}
}

// Every MCP tool either works for an agent on a runner or says why not. A tool
// that is new fails here until someone decides about it.
func TestSessionTokenRunsEveryMCPTool(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	c := client.New(ts.URL, "tester", e.token).WithHTTPClient(ts.Client()).WithAgent(e.sid)
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := milepostmcp.NewServer(c, "test", milepostmcp.WithLocalPRContext(client.LocalPRContext{
		Getenv:    func(string) string { return "" },
		GitBranch: func() (string, error) { return "work", nil },
		GitHead:   func() (string, error) { return "", nil },
	})).Connect(t.Context(), t1, nil)
	e.must(err)
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(t.Context(), t2, nil)
	e.must(err)
	t.Cleanup(func() { _ = cs.Close() })

	ids := e.ids["RUN"]
	type args = map[string]any
	// In order: a later call may need what an earlier one made. A refusal names
	// the text its answer has to have.
	calls := []struct {
		tool    string
		args    args
		refusal string
	}{
		{"get_usage_docs", args{}, ""},
		{"list_projects", args{}, ""},
		{"list_tasks", args{"query": "project:RUN"}, ""},
		{"search_tasks", args{"query": "work"}, ""},
		{"get_task", args{"id": "RUN-1"}, ""},
		{"list_milestones", args{"project": "RUN"}, ""},
		{"list_labels", args{"project": "RUN"}, ""},
		{"list_statuses", args{"project": "RUN"}, ""},
		{"list_task_types", args{"project": "RUN"}, ""},
		{"create_task", args{"project": "RUN", "title": "second", "related_to": []string{"RUN-1"}}, ""},
		{"create_task", args{"project": "RUN", "title": "third"}, ""},
		{"update_task", args{"id": "RUN-2", "title": "second task"}, ""},
		{"move_task", args{"id": "RUN-2", "position": "top"}, ""},
		{"add_comment", args{"id": "RUN-1", "body": "note"}, ""},
		{"update_comment", args{"comment_id": ids["comments"], "body": "other"}, ""},
		{"delete_comment", args{"comment_id": ids["comments"]}, ""},
		{"link_tasks", args{"a": "RUN-1", "b": "RUN-3"}, ""},
		{"unlink_tasks", args{"a": "RUN-1", "b": "RUN-3"}, ""},
		{"link_pull_request", args{"id": "RUN-1", "url": "https://github.com/o/r/pull/1", "branch": "work"}, ""},
		{"record_branch", args{"id": "RUN-1", "branch": "work", "head_sha": "0123456789012345678901234567890123456789"}, ""},
		{"create_milestone", args{"project": "RUN", "name": "two"}, ""},
		{"update_milestone", args{"id": ids["milestones"], "name": "one again"}, ""},
		{"delete_milestone", args{"id": ids["milestones"]}, ""},
		{"move_task_to_project", args{"id": "RUN-3", "project": "OTH"}, "does not list"},
		{"create_project", args{"prefix": "NEW", "name": "New"}, "cannot create projects"},
		{"delete_task", args{"id": "RUN-2"}, "cannot delete tasks"},
		{"restart_agent_session", args{}, "*"},
	}
	tools, err := cs.ListTools(t.Context(), nil)
	e.must(err)
	for _, tool := range tools.Tools {
		if !slices.ContainsFunc(calls, func(c struct {
			tool    string
			args    args
			refusal string
		}) bool {
			return c.tool == tool.Name
		}) {
			t.Errorf("%s is not called", tool.Name)
		}
	}
	for _, call := range calls {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: call.tool, Arguments: call.args})
		if err != nil {
			t.Errorf("%s: %v", call.tool, err)
			continue
		}
		text := res.Content[0].(*mcp.TextContent).Text
		switch {
		case call.refusal == "*":
			// The session has no conversation to restart here. The route has to be
			// open all the same.
			if strings.HasPrefix(text, "403") || strings.HasPrefix(text, "401") {
				t.Errorf("%s: %s", call.tool, text)
			}
		case call.refusal == "" && res.IsError, call.refusal != "" && (!res.IsError || !strings.Contains(text, call.refusal)):
			t.Errorf("%s: %s, want refusal %q", call.tool, text, call.refusal)
		}
	}
}

// Only a host on a runner gets the facts of the project: a local one asks the
// server when it needs them.
func TestHostInfoHasTheProjectFactsOnARunner(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	own := []string{"RULES.md"}
	_, err := e.st.UpdateProject(t.Context(), "owner", "RUN", model.UpdateProjectInput{InstructionPaths: &own})
	e.must(err)
	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	for token, want := range map[string]string{e.token: "RUN [RULES.md]", "secret": " []"} {
		info, err := client.New(ts.URL, "agent-host", token).WithHTTPClient(ts.Client()).AgentHostInfo(t.Context(), e.sid, 0)
		e.must(err)
		if got := fmt.Sprint(info.ProjectPrefix, " ", info.InstructionPaths); got != want {
			t.Errorf("facts = %q, want %q", got, want)
		}
	}
}

// The server may have no checkout to ask for the origin.
func TestListProjectsTakesTheOriginFromTheRunner(t *testing.T) {
	t.Parallel()
	e := newSessionEnv(t)
	_, err := e.st.DB().ExecContext(t.Context(), `UPDATE project_runners SET path_check = '{"path":"/work/run","origin_url":"https://example.test/run"}'`)
	e.must(err)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/projects", nil)
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	var ps []model.ProjectSummary
	e.must(json.Unmarshal(w.Body.Bytes(), &ps))
	if len(ps) != 2 {
		t.Fatalf("%d projects", len(ps))
	}
	for _, p := range ps {
		if want := map[string]string{"RUN": "https://example.test/run"}[p.Prefix]; p.RepoURL != want {
			t.Errorf("%s: repo_url = %q, want %q", p.Prefix, p.RepoURL, want)
		}
	}
}
