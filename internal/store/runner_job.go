package store

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	// maxRunnerLosses is how often a repeatable job may lose its runner.
	maxRunnerLosses = 3
	// runnerJobRetention is how long the row of released work is kept.
	runnerJobRetention = 7 * 24 * time.Hour
	maxRunnerJobError  = 8000
	maxRunnerJobList   = 500

	// RunnerJobNotRun is the error of a one-shot job that was given up and
	// turned out not to have begun.
	RunnerJobNotRun = "The runner stopped before this ran"

	runnerLostThreeTimes = "The runner was lost three times"
	runnerLostOneShot    = "The runner was lost while this ran. It may have finished"
	runnerClaimPrefix    = "mpjc_"
)

var errStaleClaim = fmt.Errorf("%w: this claim is no longer current", ErrConflict)

// runnerJobRow is a job without its payload and result, which can be large and
// are read only where they are needed.
type runnerJobRow struct {
	id, key, kind, class, tool    string
	repeatable, needsPath         bool
	projectID, pinnedID, runnerID string
	state, claimHash, errMsg      string
	claims, losses                int
	lost, cancelRequested         bool
	createdAt                     string
	claimedAt, finishedAt         sql.NullString
}

const runnerJobCols = `id, key, kind, class, tool, repeatable, needs_path, COALESCE(project_id, ''), COALESCE(pinned_runner_id, ''), COALESCE(runner_id, ''),
	state, claim_hash, error, claims, losses, lost, cancel_requested_at IS NOT NULL, created_at, claimed_at, finished_at`

func scanRunnerJobRow(r rowScanner) (*runnerJobRow, error) {
	var j runnerJobRow
	return &j, r.Scan(&j.id, &j.key, &j.kind, &j.class, &j.tool, &j.repeatable, &j.needsPath, &j.projectID, &j.pinnedID, &j.runnerID,
		&j.state, &j.claimHash, &j.errMsg, &j.claims, &j.losses, &j.lost, &j.cancelRequested, &j.createdAt, &j.claimedAt, &j.finishedAt)
}

// minProtocol is the first protocol of a runner that knows the job's kind.
func (j *runnerJobRow) minProtocol() int { return model.RunnerJobKinds[j.kind].MinProtocol }

func runnerJobTx(tx *sql.Tx, id string) (*runnerJobRow, error) {
	j, err := scanRunnerJobRow(tx.QueryRow(`SELECT `+runnerJobCols+` FROM runner_jobs WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "runner job "+id)
	}
	return j, nil
}

// runnerJobViewTx turns a row into what the owner sees.
func (s *Store) runnerJobViewTx(tx *sql.Tx, j *runnerJobRow) (*model.RunnerJob, error) {
	out := &model.RunnerJob{ID: j.id, Key: j.key, Kind: j.kind, Class: j.class, Repeatable: j.repeatable,
		RunnerID: j.runnerID, State: j.state, Claims: j.claims, Error: j.errMsg, CancelRequested: j.cancelRequested, Lost: j.lost}
	if err := tx.QueryRow(`SELECT COALESCE((SELECT prefix FROM projects WHERE id = ?), ''),
		COALESCE((SELECT name FROM runners WHERE id = ?), ''), COALESCE((SELECT name FROM runners WHERE id = ?), '')`,
		j.projectID, j.pinnedID, j.runnerID).Scan(&out.ProjectPrefix, &out.PinnedRunner, &out.Runner); err != nil {
		return nil, fmt.Errorf("read names of runner job: %w", err)
	}
	var err error
	if out.CreatedAt, err = parseTime(j.createdAt); err != nil {
		return nil, err
	}
	if out.ClaimedAt, err = nullTime(j.claimedAt); err != nil {
		return nil, err
	}
	out.FinishedAt, err = nullTime(j.finishedAt)
	return out, err
}

// EnqueueRunnerJob puts a job in the queue. When the key exists it returns that
// job as it is, so an interrupted piece of work can be run again from its start.
func (s *Store) EnqueueRunnerJob(ctx context.Context, spec model.RunnerJobSpec) (job *model.RunnerJob, created bool, err error) {
	err = s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		row, isNew, err := s.enqueueRunnerJobTx(tx, spec)
		if err != nil {
			return err
		}
		created = isNew
		job, err = s.runnerJobViewTx(tx, row)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return job, created, nil
}

func (s *Store) enqueueRunnerJobTx(tx *sql.Tx, spec model.RunnerJobSpec) (*runnerJobRow, bool, error) {
	kind, ok := model.RunnerJobKinds[spec.Kind]
	if !ok || spec.Key == "" {
		return nil, false, fmt.Errorf("%w: a runner job needs a key and a known kind, got %q", ErrInvalid, spec.Kind)
	}
	j, err := scanRunnerJobRow(tx.QueryRow(`SELECT `+runnerJobCols+` FROM runner_jobs WHERE key = ?`, spec.Key))
	if err == nil {
		return j, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, fmt.Errorf("find runner job: %w", err)
	}
	if spec.PinnedRunnerID != "" {
		if _, err := s.activeRunnerTx(tx, spec.PinnedRunnerID); errors.Is(err, ErrRunnerRevoked) {
			return nil, false, fmt.Errorf("%w: %s", ErrConflict, runnerRevokedReason)
		} else if err != nil {
			return nil, false, err
		}
	}
	payload := ""
	if spec.Payload != nil {
		b, err := json.Marshal(spec.Payload)
		if err != nil {
			return nil, false, fmt.Errorf("encode runner job payload: %w", err)
		}
		payload = string(b)
	}
	tool := kind.Tool
	if spec.Tool != "" {
		tool = spec.Tool
	}
	id := ulid.Make().String()
	if _, err := tx.Exec(`INSERT INTO runner_jobs (id, key, kind, class, repeatable, tool, needs_path, project_id, pinned_runner_id, payload, state, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, 'waiting', ?)`,
		id, spec.Key, spec.Kind, kind.Class, kind.Repeatable, tool, kind.NeedsPath, spec.ProjectID, spec.PinnedRunnerID, payload,
		formatTime(s.runnerNow())); err != nil {
		return nil, false, fmt.Errorf("add runner job: %w", err)
	}
	j, err = runnerJobTx(tx, id)
	return j, true, err
}

// StartRunnerProbe asks a runner what it has. A probe of the same sort that has
// not ended is returned instead of a second one.
func (s *Store) StartRunnerProbe(ctx context.Context, name string, in model.RunnerProbeInput) (*model.RunnerJob, error) {
	if !model.ValidRunnerProbeKind(in.Kind) {
		return nil, fmt.Errorf("%w: unknown probe %q", ErrInvalid, in.Kind)
	}
	var out *model.RunnerJob
	err := s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		r, err := s.runnerByNameTx(tx, name)
		if err != nil {
			return err
		}
		spec := model.RunnerJobSpec{Kind: in.Kind, PinnedRunnerID: r.ID}
		prefix := in.Kind + "/" + r.ID + "/"
		if in.Kind == model.RunnerJobProbeUsage {
			backend := in.Backend
			if backend == "" {
				backend = model.AgentBackendClaude
			}
			if backend != model.AgentBackendClaude && backend != model.AgentBackendCodex {
				return fmt.Errorf("%w: unknown backend %q", ErrInvalid, backend)
			}
			spec.Tool, spec.Payload = backend, model.RunnerProbeUsagePayload{Backend: backend}
			prefix += backend + "/"
		}
		spec.Key = prefix + ulid.Make().String()
		row, err := scanRunnerJobRow(tx.QueryRow(`SELECT `+runnerJobCols+` FROM runner_jobs
			WHERE pinned_runner_id = ? AND substr(key, 1, ?) = ? AND state IN ('waiting', 'running') AND cancel_requested_at IS NULL`, r.ID, len(prefix), prefix))
		if errors.Is(err, sql.ErrNoRows) {
			row, _, err = s.enqueueRunnerJobTx(tx, spec)
		}
		if err != nil {
			return err
		}
		out, err = s.runnerJobViewTx(tx, row)
		return err
	})
	return out, err
}

// ListRunnerJobs returns jobs, newest first. Empty filters match everything.
func (s *Store) ListRunnerJobs(ctx context.Context, state, runner string) ([]model.RunnerJob, error) {
	if state != "" && !slices.Contains(model.RunnerJobStates, state) {
		return nil, fmt.Errorf("%w: unknown job state %q", ErrInvalid, state)
	}
	out := []model.RunnerJob{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		runnerID := ""
		if runner != "" {
			r, err := s.runnerByNameTx(tx, runner)
			if err != nil {
				return err
			}
			runnerID = r.ID
		}
		rows, err := queryAll(tx, `SELECT `+runnerJobCols+` FROM runner_jobs
			WHERE (? = '' OR state = ?) AND (? = '' OR runner_id = ? OR pinned_runner_id = ?) ORDER BY created_at DESC, id DESC LIMIT ?`,
			scanRunnerJobRow, state, state, runnerID, runnerID, runnerID, maxRunnerJobList)
		if err != nil {
			return fmt.Errorf("list runner jobs: %w", err)
		}
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		for i := range rows {
			v, err := s.runnerJobViewTx(tx, &rows[i])
			if err != nil {
				return err
			}
			if err := s.describeJobTx(tx, runners, &rows[i], v); err != nil {
				return err
			}
			out = append(out, *v)
		}
		return nil
	})
	return out, err
}

// GetRunnerJob returns one job with its result.
func (s *Store) GetRunnerJob(ctx context.Context, id string) (*model.RunnerJob, error) {
	var out *model.RunnerJob
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		j, err := runnerJobTx(tx, id)
		if err != nil {
			return err
		}
		if out, err = s.runnerJobViewTx(tx, j); err != nil {
			return err
		}
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		if err := s.describeJobTx(tx, runners, j, out); err != nil {
			return err
		}
		var result string
		if err := tx.QueryRow(`SELECT result FROM runner_jobs WHERE id = ?`, id).Scan(&result); err != nil {
			return fmt.Errorf("read runner job result: %w", err)
		}
		if result != "" {
			out.Result = json.RawMessage(result)
		}
		return nil
	})
	return out, err
}

// CancelRunnerJob cancels a waiting job at once and asks the runner to stop a
// running one. A one-shot job that has begun is not interrupted.
func (s *Store) CancelRunnerJob(ctx context.Context, id string) (*model.RunnerJob, error) {
	var out *model.RunnerJob
	err := s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		j, err := runnerJobTx(tx, id)
		if err != nil {
			return err
		}
		switch {
		case j.state == model.RunnerJobSucceeded, j.state == model.RunnerJobFailed:
			return fmt.Errorf("%w: the job has already ended", ErrConflict)
		case j.state == model.RunnerJobRunning && !j.repeatable:
			return fmt.Errorf("%w: the job has begun and changes something, so it is not interrupted", ErrConflict)
		}
		if err := s.cancelRunnerJobTx(tx, j); err != nil {
			return err
		}
		if j, err = runnerJobTx(tx, id); err != nil {
			return err
		}
		out, err = s.runnerJobViewTx(tx, j)
		return err
	})
	return out, err
}

// cancelRunnerJobTx does what can be done to cancel j and leaves alone what
// cannot be canceled.
func (s *Store) cancelRunnerJobTx(tx *sql.Tx, j *runnerJobRow) error {
	switch {
	case j.state == model.RunnerJobWaiting:
		return s.finishRunnerJobTx(tx, j, model.RunnerJobCanceled, nil, "")
	case j.state == model.RunnerJobRunning && j.repeatable && !j.cancelRequested:
		if _, err := tx.Exec(`UPDATE runner_jobs SET cancel_requested_at = ? WHERE id = ?`, formatTime(s.runnerNow()), j.id); err != nil {
			return fmt.Errorf("request cancel: %w", err)
		}
	}
	return nil
}

// CancelWaitingRunnerJobs cancels the jobs whose key starts with prefix and
// that no runner has taken. The others are left to end.
func (s *Store) CancelWaitingRunnerJobs(ctx context.Context, prefix string) error {
	if prefix == "" {
		return fmt.Errorf("%w: a key prefix is required", ErrInvalid)
	}
	return s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		jobs, err := queryAll(tx, `SELECT `+runnerJobCols+` FROM runner_jobs WHERE substr(key, 1, ?) = ? AND state = 'waiting'`,
			scanRunnerJobRow, len(prefix), prefix)
		if err != nil {
			return fmt.Errorf("list waiting jobs: %w", err)
		}
		for i := range jobs {
			if err := s.cancelRunnerJobTx(tx, &jobs[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReleaseRunnerJobs marks the jobs whose key starts with prefix as no longer
// needed: the work that owns them is final. Payloads and results are cleared,
// and the rows go after a week. Jobs that have not ended are canceled.
func (s *Store) ReleaseRunnerJobs(ctx context.Context, prefix string) error {
	if prefix == "" {
		return fmt.Errorf("%w: a key prefix is required", ErrInvalid)
	}
	return s.withRunnerTx(ctx, func(tx *sql.Tx) error { return s.releaseRunnerJobsTx(tx, prefix) })
}

func (s *Store) releaseRunnerJobsTx(tx *sql.Tx, prefix string) error {
	query, args := releasableRunnerJobsQuery(prefix)
	jobs, err := queryAll(tx, query, scanRunnerJobRow, args...)
	if err != nil {
		return fmt.Errorf("list jobs to release: %w", err)
	}
	for i := range jobs {
		if err := s.cancelRunnerJobTx(tx, &jobs[i]); err != nil {
			return err
		}
		if err := s.releaseRunnerJobTx(tx, jobs[i].id, true); err != nil {
			return err
		}
	}
	return nil
}

// releasableRunnerJobsQuery asks for the prefix as a range of keys because
// SQLite cannot search the key index for substr(). prefix must not be empty.
func releasableRunnerJobsQuery(prefix string) (string, []any) {
	// The first string after every string that starts with prefix.
	end := []byte(prefix)
	end[len(end)-1]++
	return `SELECT ` + runnerJobCols + ` FROM runner_jobs WHERE key >= ? AND key < ? AND released_at IS NULL`,
		[]any{prefix, string(end)}
}

func (s *Store) releaseRunnerJobTx(tx *sql.Tx, id string, clear bool) error {
	q := `UPDATE runner_jobs SET released_at = ? WHERE id = ?`
	if clear {
		q = `UPDATE runner_jobs SET released_at = ?, payload = '', result = '' WHERE id = ?`
	}
	if _, err := tx.Exec(q, formatTime(s.runnerNow()), id); err != nil {
		return fmt.Errorf("release runner job: %w", err)
	}
	return nil
}

// requeueRunnerJobTx gives a job back to the queue. It keeps its creation time
// and with it its place.
func requeueRunnerJobTx(tx *sql.Tx, j *runnerJobRow) error {
	if _, err := tx.Exec(`UPDATE runner_jobs SET state = 'waiting', runner_id = NULL, claim_hash = '', lease_until = NULL, claimed_at = NULL, losses = ? WHERE id = ?`,
		j.losses, j.id); err != nil {
		return fmt.Errorf("requeue runner job: %w", err)
	}
	return nil
}

// loseRunnerJobTx handles a running job whose runner is gone.
func (s *Store) loseRunnerJobTx(tx *sql.Tx, j *runnerJobRow) error {
	switch {
	case j.cancelRequested:
		return s.finishRunnerJobTx(tx, j, model.RunnerJobCanceled, nil, "")
	case !j.repeatable:
		if err := s.finishRunnerJobTx(tx, j, model.RunnerJobFailed, nil, runnerLostOneShot); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE runner_jobs SET lost = 1 WHERE id = ?`, j.id); err != nil {
			return fmt.Errorf("mark runner job lost: %w", err)
		}
		return nil
	}
	if j.losses++; j.losses >= maxRunnerLosses {
		return s.finishRunnerJobTx(tx, j, model.RunnerJobFailed, nil, runnerLostThreeTimes)
	}
	return requeueRunnerJobTx(tx, j)
}

// finishRunnerJobTx ends a job and applies what its kind records.
func (s *Store) finishRunnerJobTx(tx *sql.Tx, j *runnerJobRow, state string, result json.RawMessage, errMsg string) error {
	if len(errMsg) > maxRunnerJobError {
		errMsg = strings.ToValidUTF8(errMsg[:maxRunnerJobError], "")
	}
	if j.kind == model.RunnerJobRepoCreate && state == model.RunnerJobSucceeded {
		// In the transaction that ends the job, so that the project never misses a
		// repository that was made.
		reason, err := s.recordRunnerRepositoryTx(tx, j, result)
		if err != nil {
			return err
		}
		if reason != "" {
			state, result, errMsg = model.RunnerJobFailed, nil, reason
		}
	}
	// Nobody reads the result of a job that was released while it ran.
	if _, err := tx.Exec(`UPDATE runner_jobs SET state = ?, result = CASE WHEN released_at IS NULL THEN ? ELSE '' END, error = ?, lost = 0, lease_until = NULL, finished_at = ? WHERE id = ?`,
		state, string(result), errMsg, formatTime(s.runnerNow()), j.id); err != nil {
		return fmt.Errorf("finish runner job: %w", err)
	}
	switch j.kind {
	case model.RunnerJobRepoCheck:
		if state != model.RunnerJobCanceled {
			if err := s.recordPathCheckTx(tx, j, result, errMsg); err != nil {
				return err
			}
		}
		return s.releaseRunnerJobTx(tx, j.id, true)
	case model.RunnerJobRepoCreate:
		// The payload stays until the row goes: a runner that was lost can still
		// report that it made the repository.
		return s.releaseRunnerJobTx(tx, j.id, false)
	case model.RunnerJobProbeVersions:
		var caps model.RunnerCapabilities
		if state == model.RunnerJobSucceeded && json.Unmarshal(result, &caps) == nil {
			if err := saveCapabilitiesTx(tx, j.pinnedID, caps); err != nil {
				return err
			}
		}
	case model.RunnerJobProbeUsage:
		if state == model.RunnerJobSucceeded {
			if err := s.recordUsageTx(tx, j, result); err != nil {
				return err
			}
		}
	}
	// A probe belongs to no other work. Its result stays readable until the row
	// is deleted.
	if model.ValidRunnerProbeKind(j.kind) {
		return s.releaseRunnerJobTx(tx, j.id, false)
	}
	return nil
}

func saveCapabilitiesTx(tx *sql.Tx, runnerID string, caps model.RunnerCapabilities) error {
	b, err := json.Marshal(caps)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE runners SET capabilities = ? WHERE id = ?`, string(b), runnerID); err != nil {
		return fmt.Errorf("save runner capabilities: %w", err)
	}
	return nil
}

// recordPathCheckTx stores the result of repo.check on the list entry it was
// made for. The reader compares the path, so a late result does no harm.
func (s *Store) recordPathCheckTx(tx *sql.Tx, j *runnerJobRow, result json.RawMessage, errMsg string) error {
	var payload string
	if err := tx.QueryRow(`SELECT payload FROM runner_jobs WHERE id = ?`, j.id).Scan(&payload); err != nil {
		return fmt.Errorf("read path check: %w", err)
	}
	var p model.RunnerRepoCheckPayload
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return fmt.Errorf("read path check: %w", err)
	}
	c := model.RunnerPathCheck{Error: errMsg}
	if errMsg == "" {
		if err := json.Unmarshal(result, &c); err != nil {
			c = model.RunnerPathCheck{Error: "the runner sent a result that cannot be read"}
		}
	}
	// What was checked and when is the server's knowledge, not the runner's.
	c.Path, c.CheckedAt = p.Path, s.runnerNow()
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE project_runners SET path_check = ? WHERE project_id = ? AND runner_id = ?`, string(b), j.projectID, j.pinnedID); err != nil {
		return fmt.Errorf("save path check: %w", err)
	}
	return nil
}

// acceptedPreviews keeps the previews a browser on another machine can open
// safely. The rest is dropped instead of refused: a preview without a public
// address must not cost the runner its heartbeat.
func acceptedPreviews(in []model.RunnerPreview) []model.RunnerPreview {
	out := []model.RunnerPreview{}
	for _, p := range in {
		u, err := url.Parse(p.URL)
		if err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && p.Worktree != "" {
			out = append(out, p)
		}
	}
	return out
}

// maxUpdateMessage bounds the reason a runner gives. A longer one is cut and not
// refused, which would look like a broken update to the runner.
const maxUpdateMessage = 1000

// HeartbeatRunner records that a runner is alive and extends the leases of the
// jobs it still holds.
func (s *Store) HeartbeatRunner(ctx context.Context, runnerID string, in model.RunnerHeartbeat) (*model.RunnerHeartbeatReply, error) {
	out := &model.RunnerHeartbeatReply{Lost: []string{}, Canceled: []string{}, Supported: model.RunnerProtocolSupported(in.Protocol),
		ServerProtocol: model.RunnerProtocol, LeaseMS: s.runnerLease().Milliseconds(), HeartbeatMS: s.runnerHeartbeat().Milliseconds(), AcceptsLoad: true, AcceptsUpdate: true}
	caps, err := json.Marshal(in.Capabilities)
	if err != nil {
		return nil, err
	}
	previews, err := json.Marshal(acceptedPreviews(in.Previews))
	if err != nil {
		return nil, err
	}
	load := ""
	if in.Load != nil {
		raw, err := json.Marshal(in.Load)
		if err != nil {
			return nil, err
		}
		load = string(raw)
	}
	update := ""
	if in.Update != nil {
		u := *in.Update
		u.Message = u.Message[:min(len(u.Message), maxUpdateMessage)]
		raw, err := json.Marshal(u)
		if err != nil {
			return nil, err
		}
		update = string(raw)
	}
	changed := false
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		r, err := s.activeRunnerTx(tx, runnerID)
		if err != nil {
			return err
		}
		if r.instanceID != in.InstanceID {
			if !in.Starting {
				return ErrRunnerReplaced
			}
			changed = true
			jobs, err := queryAll(tx, `SELECT `+runnerJobCols+` FROM runner_jobs WHERE state = 'running' AND runner_id = ?`, scanRunnerJobRow, r.ID)
			if err != nil {
				return fmt.Errorf("list jobs of the earlier process: %w", err)
			}
			for i := range jobs {
				if err := s.loseRunnerJobTx(tx, &jobs[i]); err != nil {
					return err
				}
			}
		}
		was, err := json.Marshal(r.Capabilities)
		if err != nil {
			return err
		}
		changed = changed || string(was) != string(caps) || r.Protocol != in.Protocol
		if in.Update == nil && !in.Starting {
			// It has not yet heard again that this server takes the field. A new
			// process is another matter, since it ends a restart.
			raw, err := json.Marshal(r.Update)
			if err != nil {
				return err
			}
			if r.Update != nil {
				update = string(raw)
			}
		} else {
			changed = changed || r.Update.TakesNoJobs() != in.Update.TakesNoJobs()
		}
		out.Retry = r.updateRetry
		now := s.runnerNow()
		if _, err := tx.Exec(`UPDATE runners SET instance_id = ?, protocol = ?, version = ?, os = ?, arch = ?, capabilities = ?, previews = ?, last_seen_at = ?, load = ?, update_report = ? WHERE id = ?`,
			in.InstanceID, in.Protocol, in.Version, in.OS, in.Arch, string(caps), string(previews), formatTime(now), load, update, r.ID); err != nil {
			return fmt.Errorf("record heartbeat: %w", err)
		}
		if err := countMissedHostsTx(tx, r.ID, in.Sessions); err != nil {
			return err
		}
		until := formatTime(now.Add(s.runnerLease()))
		for _, h := range in.Jobs {
			j, err := runnerJobTx(tx, h.ID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			switch {
			case err != nil || j.state != model.RunnerJobRunning || !j.heldBy(r.ID, h.ClaimToken):
				out.Lost = append(out.Lost, h.ID)
			case j.cancelRequested:
				// The lease is not extended, so the job ends as canceled even when
				// the runner never confirms.
				out.Canceled = append(out.Canceled, h.ID)
			default:
				if _, err := tx.Exec(`UPDATE runner_jobs SET lease_until = ? WHERE id = ?`, until, j.id); err != nil {
					return fmt.Errorf("extend lease: %w", err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if changed {
		s.wakeRunners()
	}
	return out, nil
}

// countMissedHostsTx notes which sessions of a Remote Runner have no host
// according to its heartbeat. The server watches the hosts of its own machine
// itself.
func countMissedHostsTx(tx *sql.Tx, runnerID string, sessions *[]string) error {
	if sessions == nil || runnerID == model.LocalRunnerID {
		return nil
	}
	live, err := json.Marshal(append([]string{}, *sessions...))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE agent_sessions SET host_missed = CASE WHEN id IN (SELECT value FROM json_each(?)) THEN 0 ELSE host_missed + 1 END
		WHERE runner_id = ? AND state IN `+liveStates, string(live), runnerID); err != nil {
		return fmt.Errorf("count missed agent hosts: %w", err)
	}
	return nil
}

func (j *runnerJobRow) heldBy(runnerID, token string) bool {
	return j.runnerID == runnerID && j.claimHash != "" &&
		subtle.ConstantTimeCompare([]byte(j.claimHash), []byte(hashSecret(token))) == 1
}

// updatingClaimWait is how long a claim of a runner that already updates stays
// open. The update waits for it.
const updatingClaimWait = time.Second

// WaitRunnerJobs is ClaimRunnerJobs that waits up to wait for an answer that
// is not empty. A claim for jobs also ends when its runner begins to update: the
// update waits for the claims that could still bring one.
func (s *Store) WaitRunnerJobs(ctx context.Context, runnerID string, in model.RunnerClaimRequest, wait time.Duration) (*model.RunnerClaimReply, error) {
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for first := true; ; first = false {
		wake := s.runnerWake()
		out, updating, err := s.claimRunnerJobs(ctx, runnerID, in)
		if err != nil || len(out.Jobs) > 0 || len(out.Canceled) > 0 {
			return out, err
		}
		if updating && in.Slots > 0 {
			if !first {
				return out, nil
			}
			// It was sent just before the update began. Not answered at once, or a
			// runner that asks on without knowing better would do so in a tight loop.
			timeout.Reset(min(wait, updatingClaimWait))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timeout.C:
			return out, nil
		case <-wake:
		}
	}
}

// ClaimRunnerJobs gives a runner the oldest waiting jobs it may run, up to its
// free slots, and names the jobs it has to stop.
func (s *Store) ClaimRunnerJobs(ctx context.Context, runnerID string, in model.RunnerClaimRequest) (*model.RunnerClaimReply, error) {
	out, _, err := s.claimRunnerJobs(ctx, runnerID, in)
	return out, err
}

// claimRunnerJobs also returns whether the runner gets no jobs because it
// updates itself.
func (s *Store) claimRunnerJobs(ctx context.Context, runnerID string, in model.RunnerClaimRequest) (out *model.RunnerClaimReply, updating bool, err error) {
	out = &model.RunnerClaimReply{Jobs: []model.RunnerClaimedJob{}, Canceled: []string{}}
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if err := ctx.Err(); err != nil {
			// The runner has gone: a claim now would only lose the job.
			return err
		}
		r, err := s.activeRunnerTx(tx, runnerID)
		if err != nil {
			return err
		}
		if r.instanceID == "" || r.instanceID != in.InstanceID {
			return ErrRunnerReplaced
		}
		canceled, err := queryAll(tx, `SELECT id FROM runner_jobs WHERE state = 'running' AND runner_id = ? AND cancel_requested_at IS NOT NULL ORDER BY id`,
			func(r rowScanner) (*string, error) { var id string; return &id, r.Scan(&id) }, r.ID)
		if err != nil {
			return fmt.Errorf("list canceled jobs: %w", err)
		}
		for _, id := range canceled {
			if !slices.Contains(in.KnownCanceled, id) {
				out.Canceled = append(out.Canceled, id)
			}
		}
		updating = r.Update.TakesNoJobs()
		if in.Slots <= 0 || updating || !canTake(r, "") {
			return nil
		}
		waiting, err := queryAll(tx, `SELECT `+runnerJobCols+` FROM runner_jobs WHERE state = 'waiting' AND class = ? ORDER BY created_at, id`, scanRunnerJobRow, in.Class)
		if err != nil {
			return fmt.Errorf("list waiting jobs: %w", err)
		}
		if len(waiting) == 0 {
			return nil
		}
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		lists := map[string][]projectRunnerRow{}
		for i := range waiting {
			if len(out.Jobs) >= in.Slots {
				break
			}
			j := &waiting[i]
			key := j.projectID
			if j.kind == model.RunnerJobRepoCreate {
				key = j.kind
			}
			list, ok := lists[key]
			if !ok {
				if list, err = jobListTx(tx, j); err != nil {
					return err
				}
				lists[key] = list
			}
			if !mayClaim(j, r, list, runners) {
				continue
			}
			claimed, err := s.claimRunnerJobTx(tx, j, r.ID)
			if err != nil {
				return err
			}
			if claimed == nil {
				continue
			}
			for _, e := range list {
				if e.runnerID == r.ID {
					claimed.RepoPath = e.path
				}
			}
			out.Jobs = append(out.Jobs, *claimed)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if len(out.Jobs) > 0 {
		// Those who wait for a job's end also want to know that it has begun.
		s.wakeRunners()
	}
	return out, updating, nil
}

// jobListTx returns the runners j may use, in order. The project of a
// repository that is still to be made has no list yet.
func jobListTx(tx *sql.Tx, j *runnerJobRow) ([]projectRunnerRow, error) {
	if j.kind == model.RunnerJobRepoCreate {
		return repoCreateListTx(tx)
	}
	return runnerListTx(tx, j.projectID)
}

// runnerListTx returns the runners a job of the project may use, in order.
func runnerListTx(tx *sql.Tx, projectID string) ([]projectRunnerRow, error) {
	if projectID == "" {
		ids, err := defaultRunnerIDsTx(tx)
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			ids = []string{model.LocalRunnerID}
		}
		out := make([]projectRunnerRow, len(ids))
		for i, id := range ids {
			out[i].runnerID = id
		}
		return out, nil
	}
	list, err := projectRunnersTx(tx, projectID)
	if err != nil {
		return nil, fmt.Errorf("list project runners: %w", err)
	}
	if len(list) == 0 {
		var path string
		if err := tx.QueryRow(`SELECT COALESCE(repo_path, '') FROM projects WHERE id = ?`, projectID).Scan(&path); err != nil {
			return nil, fmt.Errorf("read project path: %w", err)
		}
		list = []projectRunnerRow{{runnerID: model.LocalRunnerID, path: path}}
	}
	return list, nil
}

// canTake reports whether the runner may get new work that needs the tool.
func canTake(r *runnerRow, tool string) bool {
	return r.Enabled && r.RevokedAt == nil && model.RunnerProtocolSupported(r.Protocol) && r.Capabilities.Has(tool)
}

// mayClaim decides whether r may run j. A runner before r in the list keeps the
// job to itself while it is online and able to run it, even when it is busy:
// the list is a fallback for a runner that is away, not a way to spread load.
// A runner without a path for a job that needs one never could run it.
func mayClaim(j *runnerJobRow, r *runnerRow, list []projectRunnerRow, runners map[string]*runnerRow) bool {
	if !canTake(r, j.tool) || r.Protocol < j.minProtocol() {
		return false
	}
	if j.pinnedID != "" {
		return j.pinnedID == r.ID
	}
	for _, e := range list {
		usable := !j.needsPath || e.path != ""
		if e.runnerID == r.ID {
			return usable
		}
		if o := runners[e.runnerID]; usable && readyRunner(o, j.tool, j.minProtocol()) {
			return false
		}
	}
	return false
}

// claimRunnerJobTx gives the job to the runner. It returns nil when the job
// ended instead, because what it is for is over.
func (s *Store) claimRunnerJobTx(tx *sql.Tx, j *runnerJobRow, runnerID string) (*model.RunnerClaimedJob, error) {
	token := newRunnerSecret(runnerClaimPrefix)
	now := s.runnerNow()
	var payload string
	if err := tx.QueryRow(`UPDATE runner_jobs SET state = 'running', runner_id = ?, claim_hash = ?, claims = claims + 1, claimed_at = ?, lease_until = ? WHERE id = ? RETURNING payload`,
		runnerID, hashSecret(token), formatTime(now), formatTime(now.Add(s.runnerLease())), j.id).Scan(&payload); err != nil {
		return nil, fmt.Errorf("claim runner job: %w", err)
	}
	out := &model.RunnerClaimedJob{ID: j.id, Kind: j.kind, Class: j.class, Repeatable: j.repeatable, ClaimToken: token}
	if payload != "" {
		out.Payload = json.RawMessage(payload)
	}
	if j.kind == model.RunnerJobSessionLaunch {
		ok, err := s.launchClaimedTx(tx, out, runnerID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, s.finishRunnerJobTx(tx, j, model.RunnerJobFailed, nil, "The agent session is over")
		}
	}
	if j.kind == model.RunnerJobTerminalOpen {
		ok, err := terminalClaimedTx(tx, out)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, s.finishRunnerJobTx(tx, j, model.RunnerJobFailed, nil, "The terminal is over")
		}
	}
	return out, nil
}

// ReportRunnerJob records how a job ended. At most one report of a job is
// accepted; any other one is a conflict and changes nothing.
func (s *Store) ReportRunnerJob(ctx context.Context, runnerID, jobID string, in model.RunnerJobReport) error {
	return s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.activeRunnerTx(tx, runnerID); err != nil {
			return err
		}
		j, err := runnerJobTx(tx, jobID)
		if err != nil {
			return err
		}
		late := j.state == model.RunnerJobFailed && j.lost
		if (j.state != model.RunnerJobRunning && !late) || !j.heldBy(runnerID, in.ClaimToken) {
			return errStaleClaim
		}
		if j.cancelRequested {
			// The owner no longer wants the result, whatever it is.
			return s.finishRunnerJobTx(tx, j, model.RunnerJobCanceled, nil, "")
		}
		errMsg := in.Error
		switch in.Outcome {
		case model.RunnerOutcomeSuccess:
			return s.finishRunnerJobTx(tx, j, model.RunnerJobSucceeded, in.Result, "")
		case model.RunnerOutcomeHandedBack:
			if !late {
				return requeueRunnerJobTx(tx, j)
			}
			// The owner has already been told that it failed and may have acted.
			errMsg = RunnerJobNotRun
		case model.RunnerOutcomeFailure:
			if errMsg == "" {
				errMsg = "The runner gave no reason"
			}
		default:
			return fmt.Errorf("%w: outcome %q does not fit a job that was not canceled", ErrInvalid, in.Outcome)
		}
		return s.finishRunnerJobTx(tx, j, model.RunnerJobFailed, nil, errMsg)
	})
}

// RunnerJobLogName returns the name of the log file of a runner's current
// claim. Each claim has its own, so a run that was given up cannot write into
// the log of the next one.
func (s *Store) RunnerJobLogName(ctx context.Context, runnerID, jobID, token string) (string, error) {
	var name string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		j, err := s.heldRunnerJobTx(tx, runnerID, jobID, token)
		if err != nil {
			return err
		}
		name = fmt.Sprintf("job-%s-%d", j.id, j.claims)
		return nil
	})
	return name, err
}

// RecoverRunnerJobs gives every lease and runner that was good when the server
// stopped one more full term, so that the server's own downtime does not count
// against a runner. The last heartbeat of local is the time the server was last
// known to run. Call it before the local worker starts.
func (s *Store) RecoverRunnerJobs(ctx context.Context) error {
	var seen sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT last_seen_at FROM runners WHERE id = 'local'`).Scan(&seen); err != nil {
		return fmt.Errorf("read the time the server stopped: %w", err)
	}
	stopped, err := nullTime(seen)
	if err != nil || stopped == nil {
		return err
	}
	return s.GraceRunners(ctx, *stopped)
}

// GraceRunners extends what was still valid at stopped. The server calls it
// after a time in which it could not hear any runner.
func (s *Store) GraceRunners(ctx context.Context, stopped time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		now := s.runnerNow()
		if _, err := tx.Exec(`UPDATE runner_jobs SET lease_until = ? WHERE state = 'running' AND lease_until > ?`,
			formatTime(now.Add(s.runnerLease())), formatTime(stopped)); err != nil {
			return fmt.Errorf("extend leases: %w", err)
		}
		if _, err := tx.Exec(`UPDATE runners SET last_seen_at = ? WHERE id <> 'local' AND revoked_at IS NULL AND last_seen_at > ?`,
			formatTime(now), formatTime(stopped.Add(-s.runnerOnlineLimit()))); err != nil {
			return fmt.Errorf("extend runners: %w", err)
		}
		return nil
	})
}

// SweepRunnerJobs handles expired leases, deletes old rows and wakes waiting
// claims when a runner came or went.
func (s *Store) SweepRunnerJobs(ctx context.Context) error {
	changed := false
	online := ""
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		now := s.runnerNow()
		jobs, err := queryAll(tx, `SELECT `+runnerJobCols+` FROM runner_jobs WHERE state = 'running' AND lease_until <= ?`, scanRunnerJobRow, formatTime(now))
		if err != nil {
			return fmt.Errorf("list expired jobs: %w", err)
		}
		for i := range jobs {
			if err := s.loseRunnerJobTx(tx, &jobs[i]); err != nil {
				return err
			}
			changed = true
		}
		if _, err := tx.Exec(`DELETE FROM runner_jobs WHERE released_at <= ? AND state NOT IN ('waiting', 'running')`, formatTime(now.Add(-runnerJobRetention))); err != nil {
			return fmt.Errorf("delete old runner jobs: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM runner_enrollments WHERE expires_at <= ?`, formatTime(now)); err != nil {
			return fmt.Errorf("delete old runner codes: %w", err)
		}
		runners, err := s.runnersTx(tx)
		if err != nil {
			return err
		}
		var ids []string
		for id, r := range runners {
			if r.Online {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		online = strings.Join(ids, " ")
		return nil
	})
	if err != nil {
		return err
	}
	s.runners.mu.Lock()
	changed = changed || online != s.runners.lastOnline
	s.runners.lastOnline = online
	s.runners.mu.Unlock()
	if changed {
		s.wakeRunners()
	}
	return nil
}
