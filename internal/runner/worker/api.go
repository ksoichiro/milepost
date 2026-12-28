package worker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// What the server can answer besides success. Any other error is a failure to
// reach it, which is tried again.
var (
	// ErrRevoked means the runner has no access any more.
	ErrRevoked = errors.New("the server does not accept this runner's token")
	// ErrReplaced means another process of the same runner has taken over.
	ErrReplaced = errors.New("another process of this runner has taken over")
	// ErrGone means the runner does not hold the job any more.
	ErrGone = errors.New("the job is not held any more")
	// ErrRefused means the server will not accept the request as it is.
	ErrRefused = errors.New("the server refused the request")
)

// API is what a worker needs from the server.
type API interface {
	Heartbeat(ctx context.Context, in model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error)
	Claim(ctx context.Context, in model.RunnerClaimRequest, wait time.Duration) (*model.RunnerClaimReply, error)
	AppendLog(ctx context.Context, jobID string, in model.RunnerJobLog) (*model.RunnerJobLogSize, error)
	Report(ctx context.Context, jobID string, in model.RunnerJobReport) error
	// Image reads an image that the claimed job shows.
	Image(ctx context.Context, jobID, claimToken, imageID string) (model.RefineImage, error)
}

// Remote is the API of a server on another machine.
type Remote struct{ Client *client.Runner }

// remoteErr names the answers of the server. conflict is what 409 means for
// the call.
func remoteErr(err, conflict error) error {
	var ae *client.APIError
	if !errors.As(err, &ae) {
		return err
	}
	switch s := ae.Status; {
	case s == http.StatusUnauthorized:
		return fmt.Errorf("%w: %w", ErrRevoked, err)
	case s == http.StatusConflict:
		return fmt.Errorf("%w: %w", conflict, err)
	case s == http.StatusNotFound && ae.Detail != "":
		// A proxy in front of a stopped server may answer 404 too, but without
		// the problem details of the API.
		return fmt.Errorf("%w: %w", ErrGone, err)
	case s == http.StatusUnprocessableEntity || s == http.StatusRequestEntityTooLarge || s == http.StatusBadRequest:
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	return err
}

func (r Remote) Heartbeat(ctx context.Context, in model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error) {
	out, err := r.Client.Heartbeat(ctx, in)
	return out, remoteErr(err, ErrReplaced)
}

func (r Remote) Claim(ctx context.Context, in model.RunnerClaimRequest, wait time.Duration) (*model.RunnerClaimReply, error) {
	out, err := r.Client.Claim(ctx, in, wait)
	return out, remoteErr(err, ErrReplaced)
}

func (r Remote) AppendLog(ctx context.Context, jobID string, in model.RunnerJobLog) (*model.RunnerJobLogSize, error) {
	out, err := r.Client.AppendLog(ctx, jobID, in)
	return out, remoteErr(err, ErrGone)
}

func (r Remote) Report(ctx context.Context, jobID string, in model.RunnerJobReport) error {
	return remoteErr(r.Client.Report(ctx, jobID, in), ErrGone)
}

// Image implements API.
func (r Remote) Image(ctx context.Context, jobID, claimToken, imageID string) (model.RefineImage, error) {
	data, mediaType, err := r.Client.Image(ctx, jobID, claimToken, imageID)
	return model.RefineImage{MediaType: mediaType, Data: data}, remoteErr(err, ErrGone)
}

// Local is the API for the server's own machine. It calls the store, under the
// same rules as every other runner.
type Local struct {
	Store *store.Store
	// Log appends to the run log of a claim; nil keeps no logs.
	Log func(name string, offset int64, data []byte) (int64, error)
	// Images reads the image of a task; nil has none.
	Images func(taskID, imageID string) (data []byte, mediaType string, err error)
}

func localErr(err, conflict error) error {
	switch {
	case errors.Is(err, store.ErrRunnerRevoked):
		return fmt.Errorf("%w: %w", ErrRevoked, err)
	case errors.Is(err, store.ErrConflict):
		return fmt.Errorf("%w: %w", conflict, err)
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrGone, err)
	case errors.Is(err, store.ErrInvalid):
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	return err
}

func (l Local) Heartbeat(ctx context.Context, in model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error) {
	out, err := l.Store.HeartbeatRunner(ctx, model.LocalRunnerID, in)
	return out, localErr(err, ErrReplaced)
}

func (l Local) Claim(ctx context.Context, in model.RunnerClaimRequest, wait time.Duration) (*model.RunnerClaimReply, error) {
	out, err := l.Store.WaitRunnerJobs(ctx, model.LocalRunnerID, in, wait)
	return out, localErr(err, ErrReplaced)
}

func (l Local) AppendLog(ctx context.Context, jobID string, in model.RunnerJobLog) (*model.RunnerJobLogSize, error) {
	if l.Log == nil {
		return nil, ErrRefused
	}
	name, err := l.Store.RunnerJobLogName(ctx, model.LocalRunnerID, jobID, in.ClaimToken)
	if err != nil {
		return nil, localErr(err, ErrGone)
	}
	size, err := l.Log(name, in.Offset, in.Data)
	return &model.RunnerJobLogSize{Size: size}, err
}

func (l Local) Report(ctx context.Context, jobID string, in model.RunnerJobReport) error {
	return localErr(l.Store.ReportRunnerJob(ctx, model.LocalRunnerID, jobID, in), ErrGone)
}

// Image implements API.
func (l Local) Image(ctx context.Context, jobID, claimToken, imageID string) (model.RefineImage, error) {
	if l.Images == nil {
		return model.RefineImage{}, ErrRefused
	}
	taskID, err := l.Store.RunnerJobImageTask(ctx, model.LocalRunnerID, jobID, claimToken, imageID)
	if err != nil {
		return model.RefineImage{}, localErr(err, ErrGone)
	}
	data, mediaType, err := l.Images(taskID, imageID)
	return model.RefineImage{MediaType: mediaType, Data: data}, err
}
