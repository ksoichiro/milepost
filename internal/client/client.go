// Package client is the typed HTTP client used by the CLI, MCP bridge and server tests.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// APIError is a non-2xx response decoded from RFC 9457 problem details.
type APIError struct {
	Status int
	Title  string
	Detail string
}

func (e *APIError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%d %s: %s", e.Status, e.Title, e.Detail)
	}
	return fmt.Sprintf("%d %s", e.Status, e.Title)
}

// HealthInfo is the body of GET /api/v1/health.
type HealthInfo struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

// Client talks to a milepost server.
type Client struct {
	base  string
	actor string
	token string
	// agent is the agent session this client writes for, sent as X-Milepost-Agent.
	agent string
	// hostToken is the agent host's token, sent as X-Milepost-Host-Token.
	hostToken string
	http      *http.Client
}

// New returns a client for the server at baseURL. Empty actor or token omit the header.
func New(baseURL, actor, token string) *Client {
	return &Client{base: strings.TrimRight(baseURL, "/"), actor: actor, token: token, http: &http.Client{}}
}

// WithHTTPClient returns a copy that uses hc for HTTP requests.
func (c *Client) WithHTTPClient(hc *http.Client) *Client {
	cp := *c
	cp.http = hc
	return &cp
}

// WithAgent returns a copy of the client that names the agent session it
// writes for, so the server can apply the rules of that session's kind.
func (c *Client) WithAgent(id string) *Client {
	cp := *c
	cp.agent = id
	return &cp
}

// WithHostToken returns a copy of the client that sends the token an agent
// host got from AgentHostInfo, so the server can refuse the host once another
// one has taken over its session.
func (c *Client) WithHostToken(token string) *Client {
	cp := *c
	cp.hostToken = token
	return &cp
}

// NewInProcess returns a client that serves requests through h without a network.
func NewInProcess(h http.Handler, actor string) *Client {
	c := New("http://milepost.invalid", actor, "")
	c.http = &http.Client{Transport: handlerTransport{h}}
	return c
}

type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

// do performs one request. in (if non-nil) is sent as JSON; out (if non-nil)
// receives the decoded JSON response.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		body = bytes.NewReader(b)
	}
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.actor != "" {
		req.Header.Set("X-Milepost-Actor", c.actor)
	}
	if c.agent != "" {
		req.Header.Set("X-Milepost-Agent", c.agent)
	}
	if c.hostToken != "" {
		req.Header.Set("X-Milepost-Host-Token", c.hostToken)
		// Only an agent host has this token. It can run for days, over several
		// updates of the server.
		req.Header.Set("X-Milepost-Host-Protocol", strconv.Itoa(model.RunnerProtocol))
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return decodeError(resp)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func decodeError(resp *http.Response) error {
	ae := &APIError{Status: resp.StatusCode}
	var p struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	if b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20)); err == nil && json.Unmarshal(b, &p) == nil {
		ae.Title, ae.Detail = p.Title, p.Detail
	}
	if ae.Title == "" {
		ae.Title = http.StatusText(resp.StatusCode)
	}
	return ae
}

// Health returns the server status and version.
func (c *Client) Health(ctx context.Context) (*HealthInfo, error) {
	var out HealthInfo
	if err := c.do(ctx, http.MethodGet, "/api/v1/health", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- projects ---

func (c *Client) ListProjects(ctx context.Context, includeArchived bool) ([]model.Project, error) {
	q := url.Values{}
	if includeArchived {
		q.Set("include_archived", "true")
	}
	var out []model.Project
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListProjectSummaries is ListProjects with the fields only the list has, such
// as the GitHub URL of the repository.
func (c *Client) ListProjectSummaries(ctx context.Context, includeArchived bool) ([]model.ProjectSummary, error) {
	q := url.Values{}
	if includeArchived {
		q.Set("include_archived", "true")
	}
	var out []model.ProjectSummary
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) CreateProject(ctx context.Context, in model.CreateProjectInput) (*model.Project, error) {
	var out model.Project
	if err := c.do(ctx, http.MethodPost, "/api/v1/projects", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetProject(ctx context.Context, prefix string) (*model.Project, error) {
	var out model.Project
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+url.PathEscape(prefix), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateProject(ctx context.Context, prefix string, in model.UpdateProjectInput) (*model.Project, error) {
	var out model.Project
	if err := c.do(ctx, http.MethodPatch, "/api/v1/projects/"+url.PathEscape(prefix), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateProjectRepository creates (in.URL empty) or clones the project's
// repository under the server's repos directory.
func (c *Client) CreateProjectRepository(ctx context.Context, prefix string, in model.CreateRepositoryInput) (*model.Project, error) {
	var out model.Project
	if err := c.do(ctx, http.MethodPost, "/api/v1/projects/"+url.PathEscape(prefix)+"/repository", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// LaunchProject creates a project with a new local repository and turns on its
// auto starts. A launch that stopped after the project was created is not an
// error: Incomplete says where.
func (c *Client) LaunchProject(ctx context.Context, in model.LaunchProjectInput) (*model.ProjectLaunch, error) {
	var out model.ProjectLaunch
	if err := c.do(ctx, http.MethodPost, "/api/v1/project-launches", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListMovedOut lists the tasks moved out of the project in the last days
// and not moved back.
func (c *Client) ListMovedOut(ctx context.Context, prefix string, days int) ([]model.MovedOutTask, error) {
	var out []model.MovedOutTask
	q := url.Values{"days": {strconv.Itoa(days)}}
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+url.PathEscape(prefix)+"/moved-out", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// --- task types ---

func (c *Client) ListTaskTypes(ctx context.Context, prefix string) ([]model.TaskType, error) {
	var out []model.TaskType
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+url.PathEscape(prefix)+"/task-types", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) CreateTaskType(ctx context.Context, prefix string, in model.CreateTypeInput) (*model.TaskType, error) {
	var out model.TaskType
	if err := c.do(ctx, http.MethodPost, "/api/v1/projects/"+url.PathEscape(prefix)+"/task-types", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateTaskType(ctx context.Context, id string, in model.UpdateTypeInput) (*model.TaskType, error) {
	var out model.TaskType
	if err := c.do(ctx, http.MethodPatch, "/api/v1/task-types/"+url.PathEscape(id), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) MoveTaskType(ctx context.Context, id string, in model.MoveInput) (*model.TaskType, error) {
	var out model.TaskType
	if err := c.do(ctx, http.MethodPost, "/api/v1/task-types/"+url.PathEscape(id)+"/move", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteTaskType deletes a type; replaceWith (optional) is the type tasks move to.
func (c *Client) DeleteTaskType(ctx context.Context, id, replaceWith string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/task-types/"+url.PathEscape(id), replaceQuery(replaceWith), nil, nil)
}

// --- statuses ---

func (c *Client) ListStatuses(ctx context.Context, prefix string) ([]model.Status, error) {
	var out []model.Status
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+url.PathEscape(prefix)+"/statuses", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) CreateStatus(ctx context.Context, prefix string, in model.CreateStatusInput) (*model.Status, error) {
	var out model.Status
	if err := c.do(ctx, http.MethodPost, "/api/v1/projects/"+url.PathEscape(prefix)+"/statuses", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateStatus(ctx context.Context, id string, in model.UpdateStatusInput) (*model.Status, error) {
	var out model.Status
	if err := c.do(ctx, http.MethodPatch, "/api/v1/statuses/"+url.PathEscape(id), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) MoveStatus(ctx context.Context, id string, in model.MoveInput) (*model.Status, error) {
	var out model.Status
	if err := c.do(ctx, http.MethodPost, "/api/v1/statuses/"+url.PathEscape(id)+"/move", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteStatus deletes a status; replaceWith (optional) is the status tasks move to.
func (c *Client) DeleteStatus(ctx context.Context, id, replaceWith string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/statuses/"+url.PathEscape(id), replaceQuery(replaceWith), nil, nil)
}

func replaceQuery(replaceWith string) url.Values {
	if replaceWith == "" {
		return nil
	}
	return url.Values{"replace_with": {replaceWith}}
}

// --- tasks ---

func (c *Client) CreateTask(ctx context.Context, prefix string, in model.CreateTaskInput) (*model.Task, error) {
	var out model.Task
	if err := c.do(ctx, http.MethodPost, "/api/v1/projects/"+url.PathEscape(prefix)+"/tasks", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetTask(ctx context.Context, id string) (*model.TaskDetail, error) {
	var out model.TaskDetail
	if err := c.do(ctx, http.MethodGet, "/api/v1/tasks/"+url.PathEscape(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Descendants lists every task below id, in any project, depth first.
func (c *Client) Descendants(ctx context.Context, id string) ([]model.Task, error) {
	var out []model.Task
	if err := c.do(ctx, http.MethodGet, "/api/v1/tasks/"+url.PathEscape(id)+"/descendants", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) UpdateTask(ctx context.Context, id string, in model.UpdateTaskInput) (*model.Task, error) {
	var out model.Task
	if err := c.do(ctx, http.MethodPatch, "/api/v1/tasks/"+url.PathEscape(id), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteTask deletes a task. The result lists the agent worktrees that were
// kept on disk.
func (c *Client) DeleteTask(ctx context.Context, id string) (*model.DeleteTaskResult, error) {
	var out model.DeleteTaskResult
	if err := c.do(ctx, http.MethodDelete, "/api/v1/tasks/"+url.PathEscape(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) MoveTask(ctx context.Context, id string, in model.MoveInput) (*model.Task, error) {
	var out model.Task
	if err := c.do(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(id)+"/move", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MoveTaskToProject moves a task to the project with the given prefix, where
// it gets a new display ID.
func (c *Client) MoveTaskToProject(ctx context.Context, id, project string) (*model.MoveTaskToProjectResult, error) {
	var out model.MoveTaskToProjectResult
	in := model.MoveTaskToProjectInput{Project: project}
	if err := c.do(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(id)+"/project", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StartInboxSort asks the server to sort an inbox task; the run continues in
// the background.
func (c *Client) StartInboxSort(ctx context.Context, id string) (*model.InboxSort, error) {
	var out model.InboxSort
	if err := c.do(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(id)+"/inbox-sorts", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// LatestInboxSort returns the newest sort of a task, nil when it was never sorted.
func (c *Client) LatestInboxSort(ctx context.Context, id string) (*model.InboxSort, error) {
	var out []model.InboxSort
	if err := c.do(ctx, http.MethodGet, "/api/v1/tasks/"+url.PathEscape(id)+"/inbox-sorts", nil, nil, &out); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	return &out[0], nil
}

// --- refine ---

// StartRefinement asks the server to refine a task; the run continues in the background.
func (c *Client) StartRefinement(ctx context.Context, id string) (*model.Refinement, error) {
	var out model.Refinement
	if err := c.do(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(id)+"/refinements", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StartRefinementOn is StartRefinement on the named backend, "claude" or
// "codex". An empty backend uses the server default.
func (c *Client) StartRefinementOn(ctx context.Context, id, backend string) (*model.Refinement, error) {
	var body any
	if backend != "" {
		body = map[string]string{"backend": backend}
	}
	var out model.Refinement
	if err := c.do(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(id)+"/refinements", nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ApplyRefinement writes a succeeded refinement's proposal into the task.
func (c *Client) ApplyRefinement(ctx context.Context, id, rid string) (*model.Task, error) {
	var out model.Task
	path := "/api/v1/tasks/" + url.PathEscape(id) + "/refinements/" + url.PathEscape(rid) + "/apply"
	if err := c.do(ctx, http.MethodPost, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DismissRefinement closes a succeeded refinement's proposal without applying it.
func (c *Client) DismissRefinement(ctx context.Context, id, rid string) (*model.Task, error) {
	var out model.Task
	path := "/api/v1/tasks/" + url.PathEscape(id) + "/refinements/" + url.PathEscape(rid) + "/dismiss"
	if err := c.do(ctx, http.MethodPost, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// StopRefinement stops a running refinement and returns it as it ended.
func (c *Client) StopRefinement(ctx context.Context, id, rid string) (*model.Refinement, error) {
	var out model.Refinement
	path := "/api/v1/tasks/" + url.PathEscape(id) + "/refinements/" + url.PathEscape(rid) + "/stop"
	if err := c.do(ctx, http.MethodPost, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReviewRefinement marks an auto-applied refinement as reviewed.
func (c *Client) ReviewRefinement(ctx context.Context, id, rid string) (*model.Task, error) {
	var out model.Task
	path := "/api/v1/tasks/" + url.PathEscape(id) + "/refinements/" + url.PathEscape(rid) + "/review"
	if err := c.do(ctx, http.MethodPost, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RefineStatus(ctx context.Context) (*model.RefineStatus, error) {
	var out model.RefineStatus
	if err := c.do(ctx, http.MethodGet, "/api/v1/refine/status", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- settings ---

func (c *Client) Settings(ctx context.Context) (*model.Settings, error) {
	var out model.Settings
	if err := c.do(ctx, http.MethodGet, "/api/v1/settings", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateSettings(ctx context.Context, in model.UpdateSettingsInput) (*model.Settings, error) {
	var out model.Settings
	if err := c.do(ctx, http.MethodPatch, "/api/v1/settings", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetAutoStartOverride forces agent auto start on or off for the given hours.
func (c *Client) SetAutoStartOverride(ctx context.Context, in model.SetAutoStartOverrideInput) (*model.AutoStartOverride, error) {
	var out model.AutoStartOverride
	if err := c.do(ctx, http.MethodPut, "/api/v1/agent-auto-start/override", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ClearAutoStartOverride ends the manual override early.
func (c *Client) ClearAutoStartOverride(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/agent-auto-start/override", nil, nil, nil)
}

// --- comments ---

func (c *Client) ListComments(ctx context.Context, id string) ([]model.Comment, error) {
	var out []model.Comment
	if err := c.do(ctx, http.MethodGet, "/api/v1/tasks/"+url.PathEscape(id)+"/comments", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) AddComment(ctx context.Context, id string, in model.CreateCommentInput) (*model.Comment, error) {
	var out model.Comment
	if err := c.do(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(id)+"/comments", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateComment(ctx context.Context, commentID, body string) (*model.Comment, error) {
	var out model.Comment
	in := model.UpdateCommentInput{Body: body}
	if err := c.do(ctx, http.MethodPatch, "/api/v1/comments/"+url.PathEscape(commentID), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteComment(ctx context.Context, commentID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/comments/"+url.PathEscape(commentID), nil, nil, nil)
}

// --- relations ---

// LinkTasks links a and b; an empty kind means "related".
func (c *Client) LinkTasks(ctx context.Context, a, b, kind string) error {
	in := model.RelationInput{Other: b, Kind: kind}
	return c.do(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(a)+"/relations", nil, in, nil)
}

// UnlinkTasks removes the link between a and b; an empty kind means "related".
func (c *Client) UnlinkTasks(ctx context.Context, a, b, kind string) error {
	var q url.Values
	if kind != "" {
		q = url.Values{"kind": {kind}}
	}
	return c.do(ctx, http.MethodDelete, "/api/v1/tasks/"+url.PathEscape(a)+"/relations/"+url.PathEscape(b), q, nil, nil)
}

// --- pull requests ---

// LinkPullRequest records a pull request on a task and returns the task.
func (c *Client) LinkPullRequest(ctx context.Context, id string, in model.LinkPullRequestInput) (*model.TaskDetail, error) {
	var out model.TaskDetail
	if err := c.do(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(id)+"/pull-requests", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RefreshPullRequests asks the server to check the task's pull requests on
// GitHub now and returns the task with the result.
func (c *Client) RefreshPullRequests(ctx context.Context, id string) (*model.TaskDetail, error) {
	var out model.TaskDetail
	if err := c.do(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(id)+"/pull-requests/refresh", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UnlinkPullRequest removes a pull request (by its ID) from a task.
func (c *Client) UnlinkPullRequest(ctx context.Context, id, prID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/tasks/"+url.PathEscape(id)+"/pull-requests/"+url.PathEscape(prID), nil, nil, nil)
}

// --- branches ---

// RecordBranch records a branch on a task and returns the task.
func (c *Client) RecordBranch(ctx context.Context, id string, in model.RecordBranchInput) (*model.TaskDetail, error) {
	var out model.TaskDetail
	if err := c.do(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(id)+"/branches", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveBranch removes a recorded branch (by its ID) from a task.
func (c *Client) RemoveBranch(ctx context.Context, id, branchID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/tasks/"+url.PathEscape(id)+"/branches/"+url.PathEscape(branchID), nil, nil, nil)
}

// --- labels ---

func (c *Client) ListLabels(ctx context.Context, prefix string) ([]model.LabelSummary, error) {
	var out []model.LabelSummary
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+url.PathEscape(prefix)+"/labels", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) CreateLabel(ctx context.Context, prefix string, in model.CreateLabelInput) (*model.Label, error) {
	var out model.Label
	if err := c.do(ctx, http.MethodPost, "/api/v1/projects/"+url.PathEscape(prefix)+"/labels", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateLabel(ctx context.Context, id string, in model.UpdateLabelInput) (*model.Label, error) {
	var out model.Label
	if err := c.do(ctx, http.MethodPatch, "/api/v1/labels/"+url.PathEscape(id), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteLabel(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/labels/"+url.PathEscape(id), nil, nil, nil)
}

// --- milestones ---

func (c *Client) ListMilestones(ctx context.Context, prefix string) ([]model.Milestone, error) {
	var out []model.Milestone
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+url.PathEscape(prefix)+"/milestones", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) CreateMilestone(ctx context.Context, prefix string, in model.CreateMilestoneInput) (*model.Milestone, error) {
	var out model.Milestone
	if err := c.do(ctx, http.MethodPost, "/api/v1/projects/"+url.PathEscape(prefix)+"/milestones", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateMilestone(ctx context.Context, id string, in model.UpdateMilestoneInput) (*model.Milestone, error) {
	var out model.Milestone
	if err := c.do(ctx, http.MethodPatch, "/api/v1/milestones/"+url.PathEscape(id), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetMilestone(ctx context.Context, id string) (*model.Milestone, error) {
	var out model.Milestone
	if err := c.do(ctx, http.MethodGet, "/api/v1/milestones/"+url.PathEscape(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteMilestone(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/milestones/"+url.PathEscape(id), nil, nil, nil)
}

func (c *Client) MoveMilestone(ctx context.Context, id string, in model.MoveInput) (*model.Milestone, error) {
	var out model.Milestone
	if err := c.do(ctx, http.MethodPost, "/api/v1/milestones/"+url.PathEscape(id)+"/move", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// --- work kinds ---

func (c *Client) ListWorkKinds(ctx context.Context) (*model.WorkKindsResponse, error) {
	var out model.WorkKindsResponse
	if err := c.do(ctx, http.MethodGet, "/api/v1/work-kinds", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateWorkKind(ctx context.Context, in model.CreateWorkKindInput) (*model.WorkKind, error) {
	var out model.WorkKind
	if err := c.do(ctx, http.MethodPost, "/api/v1/work-kinds", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateWorkKind(ctx context.Context, id string, in model.UpdateWorkKindInput) (*model.WorkKind, error) {
	var out model.WorkKind
	if err := c.do(ctx, http.MethodPatch, "/api/v1/work-kinds/"+url.PathEscape(id), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteWorkKind(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/work-kinds/"+url.PathEscape(id), nil, nil, nil)
}

// --- list, search and data ---

// ListTasks lists tasks; zero-valued options are omitted from the request.
func (c *Client) ListTasks(ctx context.Context, opts model.ListOptions) (*model.Page[model.Task], error) {
	q := url.Values{}
	if opts.Query != "" {
		q.Set("q", opts.Query)
	}
	if opts.Sort != "" {
		q.Set("sort", opts.Sort)
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	if opts.Limit != 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	var out model.Page[model.Task]
	if err := c.do(ctx, http.MethodGet, "/api/v1/tasks", q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Search runs a full-text search; a zero limit uses the server default.
func (c *Client) Search(ctx context.Context, q string, limit int) ([]model.SearchHit, error) {
	v := url.Values{"q": {q}}
	if limit != 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	var out model.SearchResponse
	if err := c.do(ctx, http.MethodGet, "/api/v1/search", v, nil, &out); err != nil {
		return nil, err
	}
	return out.Hits, nil
}

// Export returns a snapshot of the whole database.
func (c *Client) Export(ctx context.Context) (*model.Snapshot, error) {
	var out model.Snapshot
	if err := c.do(ctx, http.MethodGet, "/api/v1/data/export", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Import loads a snapshot into an empty database.
func (c *Client) Import(ctx context.Context, s *model.Snapshot) error {
	return c.do(ctx, http.MethodPost, "/api/v1/data/import", nil, s, nil)
}

// ExportTo copies the snapshot of the whole database to w as the server sends it,
// without holding it in memory. After an error w may have got a part of it.
func (c *Client) ExportTo(ctx context.Context, w io.Writer) error {
	return c.doRaw(ctx, http.MethodGet, "/api/v1/data/export", "", nil, func(resp *http.Response) error {
		_, err := io.Copy(w, resp.Body)
		return err
	})
}

// ImportFrom is Import for a snapshot that r gives as JSON. It is sent while it
// is read.
func (c *Client) ImportFrom(ctx context.Context, r io.Reader) error {
	return c.doRaw(ctx, http.MethodPost, "/api/v1/data/import", "application/json", r, func(*http.Response) error { return nil })
}

// Backup asks the server to write a database copy and returns its path on the server.
func (c *Client) Backup(ctx context.Context) (string, error) {
	var out struct {
		Path string `json:"path"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v1/data/backup", nil, nil, &out); err != nil {
		return "", err
	}
	return out.Path, nil
}

// SendPush sends a notification to every subscribed browser and returns how many
// there are.
func (c *Client) SendPush(ctx context.Context, m model.PushMessage) (int, error) {
	var out struct {
		Subscriptions int `json:"subscriptions"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v1/push/notifications", nil, m, &out); err != nil {
		return 0, err
	}
	return out.Subscriptions, nil
}

// --- agent hosts ---

// AgentHostInfo is what an agent host needs to start claude.
type AgentHostInfo = model.AgentHostInfo

// pollGrace is added to a long poll's wait for its request deadline, so the
// server's own wait never looks like a dead connection.
const pollGrace = 10 * time.Second

func agentSessionPath(sessionID string) string {
	return "/api/v1/agent-sessions/" + url.PathEscape(sessionID)
}

// RestartAgentSession asks the server to restart the host of an agent session
// so claude reads its settings again. With afterTurn the server waits for the
// current turn to end; without it the session must be idle.
func (c *Client) RestartAgentSession(ctx context.Context, sessionID string, afterTurn bool) error {
	in := struct {
		AfterTurn bool `json:"after_turn"`
	}{afterTurn}
	return c.do(ctx, http.MethodPost, agentSessionPath(sessionID)+"/restart", nil, in, nil)
}

// AgentHostInfo returns the session's start parameters. spoolSeq is the highest event seq in the host's spool, 0 for none.
func (c *Client) AgentHostInfo(ctx context.Context, sessionID string, spoolSeq int64) (*AgentHostInfo, error) {
	var out AgentHostInfo
	q := url.Values{}
	if spoolSeq > 0 {
		q.Set("spool_seq", strconv.FormatInt(spoolSeq, 10))
	}
	if err := c.do(ctx, http.MethodGet, agentSessionPath(sessionID)+"/host", q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type agentEventIn struct {
	Seq     int64           `json:"seq"`
	Source  string          `json:"source"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// PostAgentEvents uploads events and returns how many the server had not seen.
func (c *Client) PostAgentEvents(ctx context.Context, sessionID string, evs []model.AgentEvent) (int, error) {
	in := struct {
		Events []agentEventIn `json:"events"`
	}{Events: make([]agentEventIn, len(evs))}
	for i, e := range evs {
		in.Events[i] = agentEventIn{Seq: e.Seq, Source: e.Source, Type: e.Type, Payload: e.Payload}
	}
	var out struct {
		Inserted int `json:"inserted"`
	}
	if err := c.do(ctx, http.MethodPost, agentSessionPath(sessionID)+"/events", nil, in, &out); err != nil {
		return 0, err
	}
	return out.Inserted, nil
}

// PollAgentCommands waits up to wait for the session's commands.
func (c *Client) PollAgentCommands(ctx context.Context, sessionID string, wait time.Duration) ([]model.AgentCommand, error) {
	ctx, cancel := context.WithTimeout(ctx, wait+pollGrace)
	defer cancel()
	var out struct {
		Commands []model.AgentCommand `json:"commands"`
	}
	q := url.Values{"wait": {wait.String()}}
	if err := c.do(ctx, http.MethodGet, agentSessionPath(sessionID)+"/commands", q, nil, &out); err != nil {
		return nil, err
	}
	return out.Commands, nil
}

// AckAgentCommand confirms that a command was written to claude.
func (c *Client) AckAgentCommand(ctx context.Context, sessionID, commandID string) error {
	return c.do(ctx, http.MethodPost, agentSessionPath(sessionID)+"/commands/"+url.PathEscape(commandID)+"/ack", nil, nil, nil)
}

// FailAgentCommand tells the server that a command could not be carried out,
// so the sender gets reason instead of a timeout.
func (c *Client) FailAgentCommand(ctx context.Context, sessionID, commandID, reason string) error {
	return c.do(ctx, http.MethodPost, agentSessionPath(sessionID)+"/commands/"+url.PathEscape(commandID)+"/fail", nil, map[string]string{"reason": reason}, nil)
}

// --- agent images ---

// ImageInfo describes an image uploaded for an agent message.
type ImageInfo struct {
	ID        string `json:"id"`
	MediaType string `json:"media_type"`
	Size      int    `json:"size"`
}

// UploadAgentImage uploads an image for a message of the session. The server
// detects the type from the bytes.
func (c *Client) UploadAgentImage(ctx context.Context, sessionID string, data []byte) (ImageInfo, error) {
	var out ImageInfo
	err := c.doRaw(ctx, http.MethodPost, agentSessionPath(sessionID)+"/images", "application/octet-stream", bytes.NewReader(data), func(resp *http.Response) error {
		return json.NewDecoder(resp.Body).Decode(&out)
	})
	return out, err
}

// FetchAgentImage returns the bytes and media type of an image of the session.
func (c *Client) FetchAgentImage(ctx context.Context, sessionID, id string) ([]byte, string, error) {
	var data []byte
	var mediaType string
	err := c.doRaw(ctx, http.MethodGet, agentSessionPath(sessionID)+"/images/"+url.PathEscape(id), "", nil, func(resp *http.Response) error {
		var err error
		data, err = io.ReadAll(resp.Body)
		mediaType = resp.Header.Get("Content-Type")
		return err
	})
	return data, mediaType, err
}

// doRaw is do for bodies and responses that are not JSON. read gets a 2xx
// response.
func (c *Client) doRaw(ctx context.Context, method, path, contentType string, body io.Reader, read func(*http.Response) error) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.actor != "" {
		req.Header.Set("X-Milepost-Actor", c.actor)
	}
	if c.agent != "" {
		req.Header.Set("X-Milepost-Agent", c.agent)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return decodeError(resp)
	}
	return read(resp)
}

// --- task images ---

func taskImagesPath(id string) string { return "/api/v1/tasks/" + url.PathEscape(id) + "/images" }

// UploadTaskImage uploads an image for the description or a comment of a task.
// The image belongs to nothing until image_ids of a write names it.
func (c *Client) UploadTaskImage(ctx context.Context, id string, data []byte) (ImageInfo, error) {
	var out ImageInfo
	err := c.doRaw(ctx, http.MethodPost, taskImagesPath(id), "application/octet-stream", bytes.NewReader(data), func(resp *http.Response) error {
		return json.NewDecoder(resp.Body).Decode(&out)
	})
	return out, err
}

// FetchTaskImage returns the bytes and media type of an image of the task.
func (c *Client) FetchTaskImage(ctx context.Context, id, imageID string) ([]byte, string, error) {
	var data []byte
	var mediaType string
	err := c.doRaw(ctx, http.MethodGet, taskImagesPath(id)+"/"+url.PathEscape(imageID), "", nil, func(resp *http.Response) error {
		var err error
		data, err = io.ReadAll(resp.Body)
		mediaType = resp.Header.Get("Content-Type")
		return err
	})
	return data, mediaType, err
}

// EditComment rewrites a comment and, when in.ImageIDs is set, its images.
func (c *Client) EditComment(ctx context.Context, commentID string, in model.UpdateCommentInput) (*model.Comment, error) {
	var out model.Comment
	if err := c.do(ctx, http.MethodPatch, "/api/v1/comments/"+url.PathEscape(commentID), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ProjectBranchGraph returns the commit graph of a project's local branches.
// limit 0 uses the server's default.
func (c *Client) ProjectBranchGraph(ctx context.Context, prefix string, limit int) (*model.BranchGraph, error) {
	q := url.Values{}
	if limit != 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out model.BranchGraph
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+url.PathEscape(prefix)+"/branches/graph", q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListProjectBranches returns every branch of a project, following the pages
// of the branch overview until the last one.
func (c *Client) ListProjectBranches(ctx context.Context, prefix string) (*model.ProjectBranches, error) {
	var all model.ProjectBranches
	all.Branches = []model.ProjectBranch{}
	cursor := ""
	for {
		q := url.Values{}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page model.ProjectBranches
		if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+url.PathEscape(prefix)+"/branches", q, nil, &page); err != nil {
			return nil, err
		}
		all.RepoPath = page.RepoPath
		all.Branches = append(all.Branches, page.Branches...)
		// A note on any page stays visible; the first one is the most telling.
		if all.Error == "" {
			all.Error = page.Error
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			return &all, nil
		}
		cursor = page.NextCursor
	}
}
