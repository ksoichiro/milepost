package agent

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// This file is how a call of the manager becomes a job for a Remote Runner.
// remote.go is the runner's side.

// remoteWait bounds the wait for a runner by a call outside of a work, which
// somebody waits for on a screen.
const remoteWait = 20 * time.Second

// remoteTries is how often a job that changes something is offered when its
// runner is lost while it runs.
const remoteTries = 3

// Prefixes of the keys of the jobs. Only this process waits for the first two.
const (
	remoteReadPrefix = "read/"
	remoteOncePrefix = "once/"
	remoteWorkPrefix = "agent/"
)

// remoteWork is a start, a finish or a merge: a piece of work that outlives the
// server's process. Its calls wait for the runner as long as it takes, and a
// call that changed something answers from its job when the work runs again
// from its beginning.
type remoteWork struct {
	name string
	mu   sync.Mutex
	// calls counts the calls with the same content, which are told apart by
	// their order.
	calls map[string]int
}

type remoteWorkKey struct{}

// withWork makes the remote calls under ctx part of the work with this name.
func withWork(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, remoteWorkKey{}, &remoteWork{name: name, calls: map[string]int{}})
}

func workOf(ctx context.Context) *remoteWork {
	w, _ := ctx.Value(remoteWorkKey{}).(*remoteWork)
	return w
}

// nextKey returns the start of the job keys of the next call with this content.
func (w *remoteWork) nextKey(kind string, payload []byte) string {
	sum := sha256.Sum256(payload)
	k := kind + "/" + hex.EncodeToString(sum[:8])
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls[k]++
	return remoteWorkPrefix + w.name + "/" + k + "/" + strconv.Itoa(w.calls[k])
}

// ReleaseRemoteCalls cancels the jobs an earlier process of the server waited
// for. Nobody reads their answers any more.
func ReleaseRemoteCalls(ctx context.Context, st *store.Store) error {
	return errors.Join(st.ReleaseRunnerJobs(ctx, remoteReadPrefix), st.ReleaseRunnerJobs(ctx, remoteOncePrefix))
}

// remoteCalls makes jobs for one project or session.
type remoteCalls struct {
	st        *store.Store
	projectID string
	// saw is told about each change of a job, for example that a runner has
	// taken it.
	saw func(*model.RunnerJob)
	// wait replaces remoteWait in tests.
	wait time.Duration

	mu sync.Mutex
	// runnerID is the machine the worktree is on. It is empty until a runner
	// has taken the first job of a start.
	runnerID string
}

func (q *remoteCalls) runner() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.runnerID
}

func (q *remoteCalls) pin(runnerID string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.runnerID == "" {
		q.runnerID = runnerID
	}
}

// remoteCall is one operation.
type remoteCall[Out any] struct {
	kind string
	// in is encoded again for each try, so confirm may narrow it.
	in any
	// tool replaces the tool of the kind.
	tool string
	// anywhere lets any runner of the project do it, wherever the session is.
	anywhere bool
	// confirm looks at what a lost try left behind. True means that the
	// operation is done, with out as its answer. Without it the operation is
	// one that can be repeated, and is offered again once the runner is back.
	confirm func(ctx context.Context) (out Out, done bool, err error)
}

func callRemote[Out any](ctx context.Context, q *remoteCalls, c remoteCall[Out]) (Out, error) {
	var zero Out
	payload, err := json.Marshal(c.in)
	if err != nil {
		return zero, err
	}
	reads, work := model.RunnerJobKinds[c.kind].Repeatable, workOf(ctx)
	prefix := remoteOncePrefix + ulid.Make().String()
	switch {
	case reads:
		prefix = remoteReadPrefix + ulid.Make().String()
	case work != nil:
		prefix = work.nextKey(c.kind, payload)
	}
	if reads || work == nil {
		defer func() {
			// It matters most when the caller has gone away.
			if err := q.st.ReleaseRunnerJobs(context.WithoutCancel(ctx), prefix+"/"); err != nil {
				slog.Warn("could not release a runner job", "kind", c.kind, "err", err)
			}
		}()
	}
	lostOn := ""
	for try := 1; ; try++ {
		spec := model.RunnerJobSpec{Key: prefix + "/" + strconv.Itoa(try), Kind: c.kind, Tool: c.tool, ProjectID: q.projectID, Payload: c.in}
		if !c.anywhere {
			spec.PinnedRunnerID = cmp.Or(q.runner(), lostOn)
		}
		j, err := q.run(ctx, spec, work != nil)
		if err != nil {
			return zero, err
		}
		if j.Lost {
			if work == nil {
				return zero, fmt.Errorf("%w: %s", store.ErrUnavailable, j.Error)
			}
			lostOn = j.RunnerID
			out, done := zero, false
			if c.confirm == nil {
				err = q.ping(ctx, lostOn)
			} else {
				out, done, err = c.confirm(ctx)
			}
			if err != nil {
				return zero, err
			}
			// The runner sends what it still had to say before it takes work, so
			// a late result is here by now. It knows best.
			if j, err = q.st.GetRunnerJob(ctx, j.ID); err != nil {
				return zero, err
			}
			if done && j.State != model.RunnerJobSucceeded {
				return out, nil
			}
		}
		if j.State == model.RunnerJobSucceeded {
			if c.kind == model.RunnerJobWorktreeCreate {
				q.pin(j.RunnerID)
			}
			return decodeReply[Out](j.Result)
		}
		if (j.Lost || j.Error == store.RunnerJobNotRun) && try < remoteTries {
			continue
		}
		return zero, jobError(j)
	}
}

// ping waits until the runner is back.
func (q *remoteCalls) ping(ctx context.Context, runnerID string) error {
	at := &remoteCalls{st: q.st, projectID: q.projectID, runnerID: runnerID}
	_, err := callRemote(ctx, at, remoteCall[json.RawMessage]{kind: model.RunnerJobSessionHosts, in: none{}})
	if err != nil && ctx.Err() == nil && !errors.Is(err, store.ErrUnavailable) {
		// It answered, which is all that is asked.
		return nil
	}
	return err
}

func jobError(j *model.RunnerJob) error {
	switch {
	case j.State == model.RunnerJobCanceled:
		return fmt.Errorf("%w: the work was canceled before a runner did it", store.ErrUnavailable)
	case j.Claims == 0 || j.Repeatable:
		return fmt.Errorf("%w: %s", store.ErrUnavailable, cmp.Or(j.Error, "no runner took the work"))
	}
	return errors.New(cmp.Or(j.Error, "the runner could not do the work"))
}

func decodeReply[Out any](result json.RawMessage) (Out, error) {
	var r remoteReply
	var out Out
	err := json.Unmarshal(result, &r)
	if err == nil && r.Error != nil {
		return out, r.Error.decode()
	}
	if err == nil {
		err = json.Unmarshal(r.Output, &out)
	}
	if err != nil {
		return out, fmt.Errorf("read the runner's answer: %w", err)
	}
	return out, nil
}

var errSlowRunner = errors.New("the runner did not answer in time")

// run makes a job and waits for its end. Without patience it fails with
// store.ErrUnavailable when no runner can take it now.
func (q *remoteCalls) run(ctx context.Context, spec model.RunnerJobSpec, patient bool) (*model.RunnerJob, error) {
	if !patient {
		why, err := q.st.RunnerUnavailable(ctx, spec.ProjectID, spec.PinnedRunnerID, spec.Kind)
		if err != nil {
			return nil, err
		}
		if why != "" {
			return nil, fmt.Errorf("%w: %s", store.ErrUnavailable, why)
		}
	}
	j, _, err := q.st.EnqueueRunnerJob(ctx, spec)
	if err != nil {
		return nil, err
	}
	if patient {
		return q.st.AwaitRunnerJob(ctx, j.ID, q.saw)
	}
	wait, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(cmp.Or(q.wait, remoteWait), func() { cancel(errSlowRunner) })
	defer timer.Stop()
	screen := strings.HasPrefix(spec.Kind, "git.read.") || strings.HasPrefix(spec.Kind, "gh.read.")
	out, err := q.st.AwaitRunnerJob(wait, j.ID, func(j *model.RunnerJob) {
		if j.State == model.RunnerJobRunning && !screen {
			// It has begun. How long it takes is up to the operation.
			timer.Stop()
		}
		if q.saw != nil {
			q.saw(j)
		}
	})
	if err != nil && errors.Is(context.Cause(wait), errSlowRunner) {
		return nil, fmt.Errorf("%w: %w", store.ErrUnavailable, errSlowRunner)
	}
	return out, err
}
