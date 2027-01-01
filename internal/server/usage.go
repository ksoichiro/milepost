package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/usageprobe"
)

// runnerUsageWait bounds a usage read on a runner. Its claude run may take a
// minute, and the runner has to take the job and report it.
const runnerUsageWait = 90 * time.Second

// probeOwnUsage reads the plan usage of a backend on the server's own machine
// and stores it.
func (s *server) probeOwnUsage(ctx context.Context, backend string) error {
	if s.usageProbe == nil {
		return huma.Error503ServiceUnavailable("usage refresh is not configured")
	}
	s.usageProbeMu.Lock()
	defer s.usageProbeMu.Unlock()
	info, err := s.usageProbe(ctx, backend)
	if errors.Is(err, usageprobe.ErrUnavailable) {
		return huma.Error503ServiceUnavailable(err.Error())
	}
	if err != nil {
		return huma.Error502BadGateway("could not read usage from " + backend + ": " + err.Error())
	}
	return mapErr(s.st.StoreAgentRateLimitSnapshot(ctx, model.LocalRunnerID, backend, info))
}

// probeRunnerUsage has a runner read the plan usage of a backend, which the
// store keeps when the job ends. A runner that could not do it now is refused
// instead of leaving a job that runs when nobody looks any more.
func (s *server) probeRunnerUsage(ctx context.Context, runnerID, backend string) error {
	r, err := s.st.RunnerByID(ctx, runnerID)
	if err != nil {
		return mapErr(err)
	}
	if !r.Capabilities.Has(backend) {
		return huma.Error503ServiceUnavailable(backend + " was not found on runner " + r.Name)
	}
	reason, err := s.st.RunnerUnavailable(ctx, "", r.ID, model.RunnerJobProbeUsage)
	if err != nil {
		return mapErr(err)
	}
	if reason != "" {
		return huma.Error503ServiceUnavailable(reason)
	}
	job, err := s.st.StartRunnerProbe(ctx, r.Name, model.RunnerProbeInput{Kind: model.RunnerJobProbeUsage, Backend: backend})
	if err != nil {
		return mapErr(err)
	}
	wait, cancel := context.WithTimeout(ctx, runnerUsageWait)
	defer cancel()
	done, err := s.st.AwaitRunnerJob(wait, job.ID, nil)
	failed := fmt.Sprintf("could not read usage from %s on runner %s: ", backend, r.Name)
	switch {
	case err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded):
		// It may have ended in this moment, which is as good.
		_, _ = s.st.CancelRunnerJob(ctx, job.ID)
		return huma.Error502BadGateway(failed + "it did not answer in time")
	case err != nil:
		return mapErr(err)
	case done.State != model.RunnerJobSucceeded:
		return huma.Error502BadGateway(failed + done.Error)
	}
	return nil
}
