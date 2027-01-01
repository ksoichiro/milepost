// Package worker is the process that runs jobs for the server. It claims them,
// runs them through an Executor, and reports how they ended. `milepost runner
// run` uses it on another machine, and the server uses it for its own.
//
// The server decides who holds a job. A worker keeps to that with two rules: it
// stops a job once it could not extend the job's lease for the length of the
// lease, and it sends a result with the token of the claim until the server has
// answered.
package worker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// Executor does the work of a job.
type Executor interface {
	// Run runs a job. When ctx ends it stops the programs it started and
	// returns soon. log receives the run log, and image reads an image that the
	// job shows.
	Run(ctx context.Context, job model.RunnerClaimedJob, log io.Writer, image func(ctx context.Context, id string) (model.RefineImage, error)) (json.RawMessage, error)
	// Refresh looks again at what the machine has.
	Refresh(ctx context.Context)
	// Capabilities returns what the latest look found.
	Capabilities() model.RunnerCapabilities
}

// SessionLister is an Executor that starts agent sessions. Sessions returns
// those whose host runs, or false when it cannot say.
type SessionLister interface {
	Sessions() ([]string, bool)
}

// PreviewLister is an Executor on a machine that serves previews of worktrees.
// Previews returns those that run and can be opened from another machine.
type PreviewLister interface {
	Previews() []model.RunnerPreview
}

// FileKeeper is an Executor that leaves files of agent sessions on the machine.
// KeepFiles is called after every heartbeat with how long they stay, and does
// not wait for their removal.
type FileKeeper interface {
	KeepFiles(retention time.Duration)
}

// LoadReader is an Executor that knows how busy its machine is. Load returns
// nil when it cannot say, and does not wait for a reading.
type LoadReader interface {
	Load() *model.RunnerLoad
}

// Updater moves the runner to the version of the server. The server's own worker
// has none, since it is the server.
type Updater interface {
	// Report is what a heartbeat says about it.
	Report() model.RunnerUpdate
	// Answered gets the answer to every heartbeat the server accepted.
	Answered(model.RunnerHeartbeatReply)
	// Unreachable is called when the server did not answer the first requests, so
	// that nothing can be said about this version.
	Unreachable()
	// Refused is called when the server does not take this process.
	Refused(error)
	// Run works until ctx ends. It returns true when this process has to end and
	// start again from its binary.
	Run(ctx context.Context, h Host) bool
}

// Host is what an Updater can do with the worker.
type Host interface {
	// Tell sends a heartbeat now, so that the server knows the present Report.
	Tell(ctx context.Context)
	// Drain takes no new job, tells the server the present Report and waits until the running ones have ended and
	// their results are delivered, however long that takes. It returns early only
	// with the error of ctx.
	Drain(ctx context.Context) error
	// Resume takes jobs again after Drain.
	Resume()
}

// Options configure a Worker. The zero times take their defaults.
type Options struct {
	API  API
	Exec Executor
	// Updater, when set, follows the version of the server.
	Updater Updater
	// StateDir holds undelivered results and the lock of the process.
	StateDir string
	Version  string
	MaxAI    int
	MaxOps   int
	// StopGrace is how long a stop waits for jobs that must not be cut off.
	StopGrace time.Duration
	// PollWait is how long a claim waits, at most half of the lease.
	PollWait time.Duration
	// RefreshEvery is how often the capabilities are read again.
	RefreshEvery time.Duration
	// RetryMax bounds the pause between two tries to reach the server.
	RetryMax time.Duration
}

const (
	defaultStopGrace    = 30 * time.Second
	defaultPollWait     = 25 * time.Second
	defaultRefreshEvery = 10 * time.Minute
	defaultRetryMax     = 15 * time.Second
	firstRetry          = 200 * time.Millisecond
	// killGrace is how long a stopped job may take to end its programs, and
	// flushGrace how long the last results may take to reach the server.
	killGrace  = 10 * time.Second
	flushGrace = 5 * time.Second
	// tellWait bounds how long a change of the update waits for its heartbeat,
	// and drainTick is how often a drain looks whether the last job has ended.
	tellWait  = 10 * time.Second
	drainTick = 100 * time.Millisecond
	// canceledFor is how long a canceled job this process does not run is
	// remembered: its claim was lost on the way, and its lease soon ends.
	canceledFor = 5 * time.Minute
	maxErrorLen = 4000
)

// Why a job was stopped.
var (
	errCanceled  = errors.New("canceled")
	errStopping  = errors.New("the runner is stopping")
	errLeaseLost = errors.New("the lease could not be extended")
	errLost      = errors.New("the server gave the job up")
	errAbandoned = errors.New("the runner lost its access")
)

// job is a job this process holds, from the claim until its result has been
// answered.
type job struct {
	model.RunnerClaimedJob
	stop context.CancelCauseFunc
	// leaseUntil is a wall clock time: a monotonic clock stands still while the
	// machine sleeps and the server's does not.
	leaseUntil time.Time
	// running is false once the job has ended and only its report is left.
	running  bool
	canceled bool
	lost     bool
}

// Worker is one process of a runner.
type Worker struct {
	o        Options
	instance string
	spool    *spool

	mu       sync.Mutex
	jobs     map[string]*job
	canceled map[string]time.Time
	lease    time.Duration
	// freed is closed and replaced when a slot becomes free.
	freed chan struct{}
	// sendLoad is set while the server says that it knows the load of a
	// heartbeat. An older one refuses a heartbeat with a field it does not know.
	sendLoad bool
	// sendUpdate is the same for the report of the updater.
	sendUpdate bool
	// draining means that no claim may bring a job. asking counts the claims that
	// still can, which were sent before that.
	draining bool
	asking   int
	// stopping keeps a claim that is answered during a stop from starting.
	stopping bool

	// tell asks for a heartbeat now and is closed after it.
	tell chan chan struct{}

	// wg counts the goroutines that run and report jobs.
	wg    sync.WaitGroup
	fatal context.CancelCauseFunc
}

// New returns a worker. Call Run once.
func New(o Options) *Worker {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.StopGrace, defaultStopGrace)
	def(&o.PollWait, defaultPollWait)
	def(&o.RefreshEvery, defaultRefreshEvery)
	def(&o.RetryMax, defaultRetryMax)
	id := make([]byte, 16)
	_, _ = rand.Read(id) // never fails, see crypto/rand
	return &Worker{o: o, instance: hex.EncodeToString(id), jobs: map[string]*job{}, canceled: map[string]time.Time{}, freed: make(chan struct{}), tell: make(chan chan struct{})}
}

func wallNow() time.Time { return time.Now().Round(0) }

// isFatal reports whether the server will not talk to this process again.
func isFatal(err error) bool { return errors.Is(err, ErrRevoked) || errors.Is(err, ErrReplaced) }

// Run works until ctx ends, and then stops in order. It returns an error only
// when it cannot go on: the runner was revoked, another process took over, or
// the state directory cannot be used.
func (w *Worker) Run(ctx context.Context) error {
	sp, err := openSpool(w.o.StateDir)
	if err != nil {
		return err
	}
	defer sp.close()
	w.spool = sp

	// A result goes out before the first heartbeat, which ends the claims of the
	// earlier process.
	old, err := sp.list()
	if err != nil {
		return fmt.Errorf("read undelivered results: %w", err)
	}
	for _, r := range old {
		if err := w.deliver(ctx, r); err != nil {
			return w.notTaken(ctx, err)
		}
	}
	w.o.Exec.Refresh(ctx)
	first, err := w.firstHeartbeat(ctx)
	if err != nil {
		return w.notTaken(ctx, err)
	}

	// base outlives ctx: a stop still extends leases and reports results.
	base, fatal := context.WithCancelCause(context.WithoutCancel(ctx))
	defer fatal(nil)
	w.fatal = fatal
	loops, stopLoops := context.WithCancel(base)
	var bg sync.WaitGroup
	bg.Go(func() { w.heartbeats(loops, time.Duration(first.HeartbeatMS)*time.Millisecond) })
	bg.Go(func() { w.watchLeases(loops) })
	bg.Go(func() { w.refreshes(loops) })
	restart := make(chan struct{})
	if w.o.Updater != nil {
		bg.Go(func() {
			if w.o.Updater.Run(loops, w) {
				close(restart)
			}
		})
	}
	claims, stopClaims := context.WithCancel(base)
	defer context.AfterFunc(ctx, stopClaims)()
	var claiming sync.WaitGroup
	for class, limit := range map[string]int{model.RunnerClassAI: w.o.MaxAI, model.RunnerClassOps: w.o.MaxOps} {
		claiming.Go(func() { w.claims(claims, base, class, limit) })
	}

	select {
	case <-ctx.Done():
		w.beginStop()
		claiming.Wait() // no job starts after this
		w.stopJobs(base)
	case <-restart:
		// The drain has left no job, and no claim can have brought one since.
		slog.Info("runner: ending, to start again as another version")
		stopClaims()
		claiming.Wait()
	case <-base.Done():
		stopClaims()
		claiming.Wait()
	}
	stopLoops()
	cause := context.Cause(base)
	// What is left now is cut off. Its report stays in the spool.
	w.stopAll(errAbandoned)
	fatal(nil)
	bg.Wait()
	w.wait(killGrace)
	return cause
}

// ended turns the end of ctx into a normal end.
func ended(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// notTaken returns why the worker ends before it has begun.
func (w *Worker) notTaken(ctx context.Context, err error) error {
	if w.o.Updater != nil && (errors.Is(err, ErrRevoked) || errors.Is(err, ErrRefused)) {
		w.o.Updater.Refused(err)
	}
	return ended(ctx, err)
}

// retry calls fn until it succeeds, the server gives a final answer, or ctx
// ends.
func (w *Worker) retry(ctx context.Context, what string, fn func() error) error {
	pause := min(firstRetry, w.o.RetryMax)
	for n := 0; ; n++ {
		err := fn()
		if err == nil || isFatal(err) || errors.Is(err, ErrGone) || errors.Is(err, ErrRefused) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if n == 0 {
			slog.Warn("runner: cannot reach the server, trying again", "what", what, "err", err)
			if w.o.Updater != nil {
				w.o.Updater.Unreachable()
			}
		}
		if !sleep(ctx, pause) {
			return ctx.Err()
		}
		pause = min(pause*2, w.o.RetryMax)
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// deliver sends a result until the server has answered, and forgets it then.
func (w *Worker) deliver(ctx context.Context, r spooled) error {
	send := func() error {
		return w.retry(ctx, "report", func() error { return w.o.API.Report(ctx, r.JobID, r.Report) })
	}
	err := send()
	if errors.Is(err, ErrRefused) && r.Report.Outcome != model.RunnerOutcomeFailure {
		// The job must not wait for its lease and then run again to the same end.
		r.Report = model.RunnerJobReport{ClaimToken: r.Report.ClaimToken, Outcome: model.RunnerOutcomeFailure, Error: clip("The server did not accept the result: " + err.Error())}
		err = send()
	}
	switch {
	case errors.Is(err, ErrGone), errors.Is(err, ErrRefused):
		slog.Warn("runner: a result came too late", "job", r.JobID, "err", err)
	case err != nil:
		return err
	}
	if err := w.spool.remove(r.JobID); err != nil {
		slog.Error("runner: remove a delivered result", "job", r.JobID, "err", err)
	}
	return nil
}

func clip(s string) string { return s[:min(len(s), maxErrorLen)] }

// beat sends one heartbeat with the jobs held now.
func (w *Worker) beat(ctx context.Context, starting bool) (*model.RunnerHeartbeatReply, error) {
	in := model.RunnerHeartbeat{InstanceID: w.instance, Starting: starting, Protocol: model.RunnerProtocol, Version: w.o.Version,
		OS: runtime.GOOS, Arch: runtime.GOARCH, Capabilities: w.o.Exec.Capabilities()}
	w.mu.Lock()
	for _, j := range w.jobs {
		if !j.lost {
			in.Jobs = append(in.Jobs, model.RunnerHeldJob{ID: j.ID, ClaimToken: j.ClaimToken})
		}
	}
	w.mu.Unlock()
	if e, ok := w.o.Exec.(SessionLister); ok {
		if live, known := e.Sessions(); known {
			in.Sessions = &live
		}
	}
	if e, ok := w.o.Exec.(PreviewLister); ok {
		in.Previews = e.Previews()
	}
	if e, ok := w.o.Exec.(LoadReader); ok {
		// Asked each time, so that a value is there once the server takes it.
		if l := e.Load(); w.loadWanted() {
			in.Load = l
		}
	}
	if w.o.Updater != nil && w.updateWanted() {
		// Without a state there is nothing to say yet.
		if u := w.o.Updater.Report(); u.State != "" {
			in.Update = &u
		}
	}
	sent := wallNow()
	out, err := w.o.API.Heartbeat(ctx, in)
	if err != nil {
		// The next answer can come from an older server.
		w.wants(false, false)
		return nil, err
	}
	w.wants(out.AcceptsLoad, out.AcceptsUpdate)
	if w.o.Updater != nil {
		w.o.Updater.Answered(*out)
	}
	if e, ok := w.o.Exec.(FileKeeper); ok && out.SessionFilesMS > 0 {
		e.KeepFiles(time.Duration(out.SessionFilesMS) * time.Millisecond)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lease = time.Duration(out.LeaseMS) * time.Millisecond
	for _, h := range in.Jobs {
		j := w.jobs[h.ID]
		switch {
		case j == nil:
		case slices.Contains(out.Lost, h.ID):
			j.lost = true
			if j.Repeatable {
				j.stop(errLost)
			}
			// A one-shot job may have done part of its work, so it goes on until
			// its lease ends, and the server takes the late result.
		case slices.Contains(out.Canceled, h.ID):
			w.cancelLocked(h.ID)
		default:
			if until := sent.Add(w.lease); until.After(j.leaseUntil) {
				j.leaseUntil = until
			}
		}
	}
	return out, nil
}

func (w *Worker) loadWanted() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sendLoad
}

func (w *Worker) updateWanted() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sendUpdate
}

// wants keeps which optional fields the server takes.
func (w *Worker) wants(load, update bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sendLoad, w.sendUpdate = load, update
}

// Tell implements Host.
func (w *Worker) Tell(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, tellWait)
	defer cancel()
	told := make(chan struct{})
	select {
	case w.tell <- told:
	case <-ctx.Done():
		return
	}
	select {
	case <-told:
	case <-ctx.Done():
	}
}

// Drain implements Host.
func (w *Worker) Drain(ctx context.Context) error {
	w.mu.Lock()
	w.draining = true
	w.mu.Unlock()
	// After that, so that the claims the server ends now are not asked again.
	w.Tell(ctx)
	for {
		w.mu.Lock()
		// A claim that was sent before can still bring a job. It is not dropped,
		// since the server would think that the job runs here.
		idle := len(w.jobs) == 0 && w.asking == 0
		w.mu.Unlock()
		if idle {
			return nil
		}
		if !sleep(ctx, drainTick) {
			return ctx.Err()
		}
	}
}

// Resume implements Host.
func (w *Worker) Resume() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.draining {
		return
	}
	w.draining = false
	w.freeLocked()
}

func (w *Worker) firstHeartbeat(ctx context.Context) (*model.RunnerHeartbeatReply, error) {
	var out *model.RunnerHeartbeatReply
	err := w.retry(ctx, "heartbeat", func() (err error) {
		out, err = w.beat(ctx, true)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !out.Supported {
		slog.Warn("runner: the server gives this runner no jobs until one of them is updated", "protocol", model.RunnerProtocol, "server_protocol", out.ServerProtocol)
	}
	slog.Info("runner: connected")
	return out, nil
}

func (w *Worker) heartbeats(ctx context.Context, every time.Duration) {
	down := false
	next := every
	for {
		var told chan struct{}
		t := time.NewTimer(next)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case told = <-w.tell:
			t.Stop()
		case <-t.C:
		}
		out, err := w.beat(ctx, false)
		if told != nil {
			close(told)
		}
		switch {
		case isFatal(err):
			w.fatal(err)
			return
		case err != nil:
			if !down && ctx.Err() == nil {
				slog.Warn("runner: heartbeat failed", "err", err)
			}
			// Sooner than usual, since the leases run out meanwhile.
			down, next = true, every/3
		default:
			if down {
				slog.Info("runner: the server answers again")
			}
			down, next = false, time.Duration(out.HeartbeatMS)*time.Millisecond
		}
	}
}

// watchLeases stops every job whose lease this process could not extend.
func (w *Worker) watchLeases(ctx context.Context) {
	w.mu.Lock()
	tick := min(time.Second, max(w.lease/20, time.Millisecond))
	w.mu.Unlock()
	for sleep(ctx, tick) {
		now := wallNow()
		w.mu.Lock()
		for _, j := range w.jobs {
			if j.running && !now.Before(j.leaseUntil) {
				j.stop(errLeaseLost)
			}
		}
		w.mu.Unlock()
	}
}

func (w *Worker) refreshes(ctx context.Context) {
	for sleep(ctx, w.o.RefreshEvery) {
		w.o.Exec.Refresh(ctx)
	}
}

// cancelLocked stops a job on the owner's request.
func (w *Worker) cancelLocked(id string) {
	w.canceled[id] = wallNow()
	if j := w.jobs[id]; j != nil && !j.canceled {
		j.canceled = true
		j.stop(errCanceled)
	}
}

// freeLocked makes the claims that wait without a slot ask again.
func (w *Worker) freeLocked() {
	close(w.freed)
	w.freed = make(chan struct{})
}

// slots returns the free slots of a class, the cancellations already known and
// a channel that is closed when a slot becomes free. With a free slot the claim
// counts as asking until the caller ends it with asked.
func (w *Worker) slots(class string, limit int) (int, []string, <-chan struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	free := limit
	for _, j := range w.jobs {
		if j.running && j.Class == class {
			free--
		}
	}
	var known []string
	for id, at := range w.canceled {
		if w.jobs[id] == nil && wallNow().Sub(at) > canceledFor {
			delete(w.canceled, id)
			continue
		}
		known = append(known, id)
	}
	if w.draining {
		free = 0
	}
	if free > 0 {
		w.asking++
	}
	return max(free, 0), known, w.freed
}

// asked ends a claim that was sent with this many free slots. The jobs it
// brought are held by then, so a drain never sees a moment without either.
func (w *Worker) asked(free int) {
	if free <= 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asking--
}

// claims asks for jobs of one class. Even without a free slot it keeps a
// request open, since that is how a cancellation arrives at once.
func (w *Worker) claims(ctx, base context.Context, class string, limit int) {
	pause := min(firstRetry, w.o.RetryMax)
	for ctx.Err() == nil {
		free, known, freed := w.slots(class, limit)
		poll, cancel := context.WithCancel(ctx)
		if free == 0 {
			// This request can only bring cancellations, so nothing is lost when
			// it is dropped for one that can bring a job.
			go func() {
				select {
				case <-freed:
					cancel()
				case <-poll.Done():
				}
			}()
		}
		w.mu.Lock()
		wait, lease := min(w.o.PollWait, w.lease/2), w.lease
		w.mu.Unlock()
		sent := wallNow()
		out, err := w.o.API.Claim(poll, model.RunnerClaimRequest{InstanceID: w.instance, Class: class, Slots: free, KnownCanceled: known}, wait)
		dropped := poll.Err() != nil
		cancel()
		if err != nil {
			w.asked(free)
		}
		switch {
		case isFatal(err):
			w.fatal(err)
			return
		case err != nil && dropped:
			continue
		case err != nil:
			sleep(ctx, pause)
			pause = min(pause*2, w.o.RetryMax)
			continue
		}
		pause = min(firstRetry, w.o.RetryMax)
		w.mu.Lock()
		for _, id := range out.Canceled {
			w.cancelLocked(id)
		}
		w.mu.Unlock()
		for _, c := range out.Jobs {
			// The lease began when the server answered, which is not known here.
			// The time of the request is safe, and the next heartbeat extends it.
			w.start(base, c, sent.Add(lease))
		}
		w.asked(free)
	}
}

// start runs a claimed job in the background.
func (w *Worker) start(base context.Context, c model.RunnerClaimedJob, until time.Time) {
	ctx, stop := context.WithCancelCause(base)
	j := &job{RunnerClaimedJob: c, stop: stop, leaseUntil: until, running: true}
	w.mu.Lock()
	w.jobs[c.ID] = j
	_, canceled := w.canceled[c.ID]
	if canceled {
		w.cancelLocked(c.ID)
	}
	stopping := w.stopping
	w.wg.Add(1)
	w.mu.Unlock()
	go func() {
		defer w.wg.Done()
		defer stop(nil)
		var report *model.RunnerJobReport
		if stopping {
			// Claimed while the runner stops: nothing has run, whatever the kind.
			report = &model.RunnerJobReport{ClaimToken: c.ClaimToken, Outcome: model.RunnerOutcomeHandedBack}
		} else {
			report = w.runJob(ctx, base, j)
		}
		w.finish(base, j, report)
	}()
}

// runJob runs a job and returns its report, nil when there is nobody to tell.
func (w *Worker) runJob(ctx, base context.Context, j *job) *model.RunnerJobReport {
	log := &jobLog{api: w.o.API, jobID: j.ID, token: j.ClaimToken}
	logCtx, stopLog := context.WithCancel(base)
	go log.run(logCtx)
	result, err := w.exec(ctx, j, log)
	stopLog()
	flush, cancel := context.WithTimeout(base, flushGrace)
	log.flush(flush)
	cancel()

	r := &model.RunnerJobReport{ClaimToken: j.ClaimToken}
	cause := context.Cause(ctx)
	switch {
	case err == nil:
		// It got to its end, also when it was being stopped.
		r.Outcome, r.Result = model.RunnerOutcomeSuccess, result
	case cause == nil:
		r.Outcome, r.Error = model.RunnerOutcomeFailure, clip(err.Error())
	case errors.Is(cause, errCanceled):
		r.Outcome = model.RunnerOutcomeCanceled
	case errors.Is(cause, errLost):
		return nil
	case j.Repeatable:
		r.Outcome = model.RunnerOutcomeHandedBack
	case errors.Is(cause, errLeaseLost):
		r.Outcome, r.Error = model.RunnerOutcomeFailure, "The runner lost the server while this ran. It may have finished"
	default:
		r.Outcome, r.Error = model.RunnerOutcomeFailure, "The runner stopped while this ran. It may have finished"
	}
	return r
}

// exec keeps a panic in one job from ending the others, and the server.
func (w *Worker) exec(ctx context.Context, j *job, log io.Writer) (out json.RawMessage, err error) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("runner: a job panicked", "job", j.ID, "kind", j.Kind, "panic", p)
			out, err = nil, fmt.Errorf("the runner failed: %v", p)
		}
	}()
	return w.o.Exec.Run(ctx, j.RunnerClaimedJob, log, func(ctx context.Context, id string) (model.RefineImage, error) {
		return w.o.API.Image(ctx, j.ID, j.ClaimToken, id)
	})
}

// finish stores the report, frees the slot and sends the report. The job is
// held until the server has answered, so its lease does not end before that.
func (w *Worker) finish(base context.Context, j *job, report *model.RunnerJobReport) {
	r := spooled{JobID: j.ID}
	if report != nil {
		r.Report = *report
		if err := w.spool.put(r); err != nil {
			slog.Error("runner: store a result", "job", j.ID, "err", err)
		}
	}
	w.mu.Lock()
	j.running = false
	w.freeLocked()
	w.mu.Unlock()
	if report != nil {
		if err := w.deliver(base, r); isFatal(err) {
			w.fatal(err)
		}
	}
	w.mu.Lock()
	delete(w.jobs, j.ID)
	delete(w.canceled, j.ID)
	w.mu.Unlock()
}

// beginStop starts the orderly stop: jobs that only read are cut off and handed
// back.
func (w *Worker) beginStop() {
	slog.Info("runner: stopping")
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopping = true
	for _, j := range w.jobs {
		if j.Repeatable {
			j.stop(errStopping)
		}
	}
}

// stopJobs gives the other jobs, which change something, time to end.
func (w *Worker) stopJobs(base context.Context) {
	done := make(chan struct{})
	go func() { w.wg.Wait(); close(done) }()
	t := time.NewTimer(w.o.StopGrace)
	defer t.Stop()
	select {
	case <-done:
	case <-base.Done():
	case <-t.C:
		w.stopAll(errStopping)
		select {
		case <-done:
		case <-base.Done():
		case <-time.After(flushGrace):
		}
	}
}

func (w *Worker) stopAll(cause error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopping = true
	for _, j := range w.jobs {
		j.stop(cause)
	}
}

func (w *Worker) wait(d time.Duration) {
	done := make(chan struct{})
	go func() { w.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
		slog.Error("runner: a job did not stop in time")
	}
}
