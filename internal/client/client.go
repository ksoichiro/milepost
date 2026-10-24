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
	"strings"

	"github.com/ksoichiro/fuda/internal/model"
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

// Client talks to a fuda server.
type Client struct {
	base  string
	actor string
	token string
	http  *http.Client
}

// New returns a client for the server at baseURL. Empty actor or token omit the header.
func New(baseURL, actor, token string) *Client {
	return &Client{base: strings.TrimRight(baseURL, "/"), actor: actor, token: token, http: &http.Client{}}
}

// NewInProcess returns a client that serves requests through h without a network.
func NewInProcess(h http.Handler, actor string) *Client {
	c := New("http://fuda.invalid", actor, "")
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
		req.Header.Set("X-Fuda-Actor", c.actor)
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
