package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	// runnerCallTimeout bounds a call of the runner, so that a connection that
	// died without a word does not hold up its heartbeat.
	runnerCallTimeout = 10 * time.Second
	// runnerUploadTimeout is for calls that carry a result or a log.
	runnerUploadTimeout = time.Minute
)

// Runner is the client of the runner API. Its token is a runner token, which
// opens nothing else.
type Runner struct{ c *Client }

// NewRunner returns a runner client for the server at baseURL. It does not
// follow redirects, which could carry a result to another host.
func NewRunner(baseURL, token string) *Runner {
	c := New(baseURL, "", token)
	c.http = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Runner{c: c}
}

// WithHTTPClient returns a copy using hc while retaining the runner's redirect policy.
func (r *Runner) WithHTTPClient(hc *http.Client) *Runner {
	cp := *hc
	cp.CheckRedirect = r.c.http.CheckRedirect
	return &Runner{c: r.c.WithHTTPClient(&cp)}
}

func (r *Runner) post(ctx context.Context, timeout time.Duration, path string, q url.Values, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return r.c.do(ctx, http.MethodPost, "/api/v1/runner/"+path, q, in, out)
}

// Register exchanges a one-time code for a runner token.
func (r *Runner) Register(ctx context.Context, code string) (*model.RunnerRegistration, error) {
	var out model.RunnerRegistration
	if err := r.post(ctx, runnerUploadTimeout, "register", nil, model.RunnerRegisterInput{Code: code}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Heartbeat reports that the runner is alive and extends its jobs.
func (r *Runner) Heartbeat(ctx context.Context, in model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error) {
	var out model.RunnerHeartbeatReply
	if err := r.post(ctx, runnerCallTimeout, "heartbeat", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Claim waits up to wait for jobs and cancellations.
func (r *Runner) Claim(ctx context.Context, in model.RunnerClaimRequest, wait time.Duration) (*model.RunnerClaimReply, error) {
	var out model.RunnerClaimReply
	if err := r.post(ctx, wait+runnerCallTimeout, "claim", url.Values{"wait": {wait.String()}}, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AppendLog writes a piece of a job's run log.
func (r *Runner) AppendLog(ctx context.Context, jobID string, in model.RunnerJobLog) (*model.RunnerJobLogSize, error) {
	var out model.RunnerJobLogSize
	if err := r.post(ctx, runnerUploadTimeout, "jobs/"+url.PathEscape(jobID)+"/log", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// maxRunnerImage bounds an image a runner reads.
const maxRunnerImage = 16 << 20

// Image reads an image that a claimed job shows.
func (r *Runner) Image(ctx context.Context, jobID, claimToken, imageID string) (data []byte, mediaType string, err error) {
	ctx, cancel := context.WithTimeout(ctx, runnerUploadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		r.c.base+"/api/v1/runner/jobs/"+url.PathEscape(jobID)+"/images/"+url.PathEscape(imageID), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+r.c.token)
	req.Header.Set("X-Milepost-Claim-Token", claimToken)
	resp, err := r.c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", decodeError(resp)
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, maxRunnerImage+1))
	if err == nil && len(data) > maxRunnerImage {
		err = errors.New("the image is too large")
	}
	return data, resp.Header.Get("Content-Type"), err
}

// Report says how a job ended.
func (r *Runner) Report(ctx context.Context, jobID string, in model.RunnerJobReport) error {
	return r.post(ctx, runnerUploadTimeout, "jobs/"+url.PathEscape(jobID)+"/result", nil, in, nil)
}

// --- runners, for the owner ---

func runnerPath(name string) string { return "/api/v1/runners/" + url.PathEscape(name) }

func (c *Client) ListRunners(ctx context.Context) ([]model.Runner, error) {
	var out []model.Runner
	if err := c.do(ctx, http.MethodGet, "/api/v1/runners", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) AddRunner(ctx context.Context, name string) (*model.RunnerEnrollment, error) {
	var out model.RunnerEnrollment
	if err := c.do(ctx, http.MethodPost, "/api/v1/runners", nil, model.CreateRunnerInput{Name: name}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) NewRunnerCode(ctx context.Context, name string) (*model.RunnerEnrollment, error) {
	var out model.RunnerEnrollment
	if err := c.do(ctx, http.MethodPost, runnerPath(name)+"/code", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateRunner(ctx context.Context, name string, in model.UpdateRunnerInput) (*model.Runner, error) {
	var out model.Runner
	if err := c.do(ctx, http.MethodPatch, runnerPath(name), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RevokeRunner(ctx context.Context, name string) (*model.Runner, error) {
	var out model.Runner
	if err := c.do(ctx, http.MethodPost, runnerPath(name)+"/revoke", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ProbeRunner(ctx context.Context, name string, in model.RunnerProbeInput) (*model.RunnerJob, error) {
	var out model.RunnerJob
	if err := c.do(ctx, http.MethodPost, runnerPath(name)+"/probes", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListRunnerJobs returns jobs, newest first. Empty filters match everything.
func (c *Client) ListRunnerJobs(ctx context.Context, state, runner string) ([]model.RunnerJob, error) {
	q := url.Values{}
	if state != "" {
		q.Set("state", state)
	}
	if runner != "" {
		q.Set("runner", runner)
	}
	var out []model.RunnerJob
	if err := c.do(ctx, http.MethodGet, "/api/v1/runner-jobs", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) GetRunnerJob(ctx context.Context, id string) (*model.RunnerJob, error) {
	var out model.RunnerJob
	if err := c.do(ctx, http.MethodGet, "/api/v1/runner-jobs/"+url.PathEscape(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CancelRunnerJob(ctx context.Context, id string) (*model.RunnerJob, error) {
	var out model.RunnerJob
	if err := c.do(ctx, http.MethodPost, "/api/v1/runner-jobs/"+url.PathEscape(id)+"/cancel", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ProjectRunners(ctx context.Context, prefix string) ([]model.ProjectRunner, error) {
	var out []model.ProjectRunner
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects/"+url.PathEscape(prefix)+"/runners", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) SetProjectRunners(ctx context.Context, prefix string, in []model.ProjectRunnerInput) ([]model.ProjectRunner, error) {
	var out []model.ProjectRunner
	body := map[string]any{"runners": append([]model.ProjectRunnerInput{}, in...)}
	if err := c.do(ctx, http.MethodPut, "/api/v1/projects/"+url.PathEscape(prefix)+"/runners", nil, body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) DefaultRunners(ctx context.Context) ([]model.ProjectRunner, error) {
	var out []model.ProjectRunner
	if err := c.do(ctx, http.MethodGet, "/api/v1/runner-defaults", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) SetDefaultRunners(ctx context.Context, names []string) ([]model.ProjectRunner, error) {
	var out []model.ProjectRunner
	body := map[string]any{"runners": append([]string{}, names...)}
	if err := c.do(ctx, http.MethodPut, "/api/v1/runner-defaults", nil, body, &out); err != nil {
		return nil, err
	}
	return out, nil
}
