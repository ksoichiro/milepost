package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	defaultRunnerOnline    = 60 * time.Second
	defaultRunnerLease     = 60 * time.Second
	defaultRunnerHeartbeat = 15 * time.Second
	// runnerCodeTTL is how long a one-time code can be exchanged.
	runnerCodeTTL = 10 * time.Minute

	runnerCodePrefix  = "mprc_"
	runnerTokenPrefix = "mprt_"

	settingDefaultRunners = "default_runners"

	runnerRevokedReason = "Runner revoked"
)

// ErrRunnerRevoked answers a runner whose registration has ended.
var ErrRunnerRevoked = errors.New("this runner is not registered or was revoked")

// ErrRunnerReplaced answers a runner process that is not the one of the last
// first heartbeat.
var ErrRunnerReplaced = fmt.Errorf("%w: another process of this runner has taken over", ErrConflict)

var runnerNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

// runnerState is the part of the queue that lives in memory.
type runnerState struct {
	// now, online, lease and heartbeat replace the defaults when set.
	now                      func() time.Time
	online, lease, heartbeat time.Duration

	mu sync.Mutex
	// wake is closed when something changed that can answer a claim.
	wake chan struct{}
	// lastOnline names the runners online at the last sweep.
	lastOnline string
}

// SetRunnerTiming replaces the online limit and lease length, and the heartbeat
// interval runners are told. Tests shorten them. Set it before serving requests.
func (s *Store) SetRunnerTiming(lease, heartbeat time.Duration) {
	s.runners.online, s.runners.lease, s.runners.heartbeat = lease, lease, heartbeat
}

func (s *Store) runnerNow() time.Time {
	if s.runners.now != nil {
		return s.runners.now().UTC()
	}
	return time.Now().UTC()
}

func orDuration(d, fallback time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return fallback
}

func (s *Store) runnerOnlineLimit() time.Duration {
	return orDuration(s.runners.online, defaultRunnerOnline)
}
func (s *Store) runnerLease() time.Duration { return orDuration(s.runners.lease, defaultRunnerLease) }
func (s *Store) runnerHeartbeat() time.Duration {
	return orDuration(s.runners.heartbeat, defaultRunnerHeartbeat)
}

// runnerWake returns a channel that is closed at the next change a waiting
// claim has to look at. Take it before the claim, so no change is missed.
func (s *Store) runnerWake() <-chan struct{} {
	s.runners.mu.Lock()
	defer s.runners.mu.Unlock()
	if s.runners.wake == nil {
		s.runners.wake = make(chan struct{})
	}
	return s.runners.wake
}

func (s *Store) wakeRunners() {
	s.runners.mu.Lock()
	defer s.runners.mu.Unlock()
	if s.runners.wake != nil {
		close(s.runners.wake)
		s.runners.wake = nil
	}
}

// withRunnerTx is withTx for a change that can answer a waiting claim.
func (s *Store) withRunnerTx(ctx context.Context, fn func(*sql.Tx) error) error {
	if err := s.withTx(ctx, fn); err != nil {
		return err
	}
	s.wakeRunners()
	return nil
}

func hashSecret(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	// crypto/rand.Read never returns an error, it ends the process instead.
	_, _ = rand.Read(b)
	return b
}

func newRunnerCode() string {
	return runnerCodePrefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(randomBytes(20)))
}

func newRunnerSecret(prefix string) string {
	return prefix + base64.RawURLEncoding.EncodeToString(randomBytes(32))
}

// runnerRow is a runner with the columns that never leave the store.
type runnerRow struct {
	model.Runner
	instanceID  string
	updateRetry int
}

const runnerCols = `id, name, enabled, protocol, version, os, arch, instance_id, capabilities, previews, last_seen_at, created_at, revoked_at, max_sessions, load, update_report, update_retry`

func scanRunner(r rowScanner) (*runnerRow, error) {
	var v runnerRow
	var caps, previews, created, load, update string
	var seen, revoked sql.NullString
	if err := r.Scan(&v.ID, &v.Name, &v.Enabled, &v.Protocol, &v.Version, &v.OS, &v.Arch, &v.instanceID, &caps, &previews, &seen, &created, &revoked, &v.MaxSessions, &load, &update, &v.updateRetry); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(caps), &v.Capabilities); err != nil {
		return nil, fmt.Errorf("runner %s capabilities: %w", v.Name, err)
	}
	if err := json.Unmarshal([]byte(previews), &v.Previews); err != nil {
		return nil, fmt.Errorf("runner %s previews: %w", v.Name, err)
	}
	if load != "" {
		if err := json.Unmarshal([]byte(load), &v.Load); err != nil {
			return nil, fmt.Errorf("runner %s load: %w", v.Name, err)
		}
	}
	if update != "" {
		if err := json.Unmarshal([]byte(update), &v.Update); err != nil {
			return nil, fmt.Errorf("runner %s update: %w", v.Name, err)
		}
	}
	var err error
	if v.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if v.LastSeenAt, err = nullTime(seen); err != nil {
		return nil, err
	}
	v.RevokedAt, err = nullTime(revoked)
	return &v, err
}

func nullTime(v sql.NullString) (*time.Time, error) {
	if !v.Valid {
		return nil, nil
	}
	t, err := parseTime(v.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// fillStatus computes the fields that depend on the present time.
func (s *Store) fillStatus(r *runnerRow) {
	r.Online = r.RevokedAt == nil && r.LastSeenAt != nil && s.runnerNow().Sub(*r.LastSeenAt) < s.runnerOnlineLimit()
	if !r.Online {
		r.Load = nil
	}
	switch {
	case r.RevokedAt != nil:
		r.Status = model.RunnerRevoked
	case !r.Enabled:
		r.Status = model.RunnerDisabled
	case r.LastSeenAt == nil:
		r.Status = model.RunnerNotConnected
	case !r.Online:
		r.Status = model.RunnerOffline
	case model.RunnerProtocolSupported(r.Protocol):
		r.Status = model.RunnerOnline
	case r.Protocol > model.RunnerProtocol:
		r.Status = model.RunnerServerOlder
	default:
		r.Status = model.RunnerNeedsUpdate
	}
}

// runnersTx returns every runner, revoked ones included, by ID.
func (s *Store) runnersTx(tx *sql.Tx) (map[string]*runnerRow, error) {
	rows, err := queryAll(tx, `SELECT `+runnerCols+` FROM runners`, scanRunner)
	if err != nil {
		return nil, fmt.Errorf("list runners: %w", err)
	}
	out := make(map[string]*runnerRow, len(rows))
	for i := range rows {
		s.fillStatus(&rows[i])
		out[rows[i].ID] = &rows[i]
	}
	return out, nil
}

func (s *Store) runnerByNameTx(tx *sql.Tx, name string) (*runnerRow, error) {
	r, err := scanRunner(tx.QueryRow(`SELECT `+runnerCols+` FROM runners WHERE name = ? COLLATE NOCASE AND revoked_at IS NULL`, name))
	if err != nil {
		return nil, notFoundIfNoRows(err, "runner "+name)
	}
	s.fillStatus(r)
	return r, nil
}

// activeRunnerTx reads the runner a runner request came from. The request was
// authenticated before the transaction, so a revocation in between shows here.
func (s *Store) activeRunnerTx(tx *sql.Tx, id string) (*runnerRow, error) {
	r, err := scanRunner(tx.QueryRow(`SELECT `+runnerCols+` FROM runners WHERE id = ? AND revoked_at IS NULL`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRunnerRevoked
	}
	if err != nil {
		return nil, err
	}
	s.fillStatus(r)
	return r, nil
}

// ListRunners returns the server's own machine first, then the other runners
// that are not revoked by name.
func (s *Store) ListRunners(ctx context.Context) ([]model.Runner, error) {
	out := []model.Runner{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := queryAll(tx, `SELECT `+runnerCols+` FROM runners WHERE revoked_at IS NULL ORDER BY id <> 'local', lower(name)`, scanRunner)
		if err != nil {
			return fmt.Errorf("list runners: %w", err)
		}
		sessions, err := runnerSessionsTx(tx)
		if err != nil {
			return err
		}
		working, err := workingByRunnerTx(tx)
		if err != nil {
			return err
		}
		for i := range rows {
			s.fillStatus(&rows[i])
			rows[i].WorkingSessions = working[rows[i].ID]
			rows[i].Sessions = sessions[rows[i].ID]
			out = append(out, rows[i].Runner)
		}
		return nil
	})
	return out, err
}

func validateRunnerName(name string) error {
	if !runnerNameRE.MatchString(name) {
		return fmt.Errorf("%w: a runner name has 1 to 40 letters, digits, dots, dashes and underscores and starts with a letter or digit", ErrInvalid)
	}
	return nil
}

// AddRunner creates a runner and the one-time code that registers it.
func (s *Store) AddRunner(ctx context.Context, name string) (*model.RunnerEnrollment, error) {
	if err := validateRunnerName(name); err != nil {
		return nil, err
	}
	var out *model.RunnerEnrollment
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO runners (id, name, created_at) VALUES (?, ?, ?)`, ulid.Make().String(), name, formatTime(s.runnerNow()))
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: a runner named %s already exists", ErrConflict, name)
		}
		if err != nil {
			return fmt.Errorf("add runner: %w", err)
		}
		out, err = s.newRunnerCodeTx(tx, name)
		return err
	})
	return out, err
}

// NewRunnerCode makes another one-time code for a runner. The runner's present
// token works until the code is used.
func (s *Store) NewRunnerCode(ctx context.Context, name string) (*model.RunnerEnrollment, error) {
	var out *model.RunnerEnrollment
	err := s.withTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = s.newRunnerCodeTx(tx, name)
		return err
	})
	return out, err
}

func (s *Store) newRunnerCodeTx(tx *sql.Tx, name string) (*model.RunnerEnrollment, error) {
	r, err := s.runnerByNameTx(tx, name)
	if err != nil {
		return nil, err
	}
	if r.ID == model.LocalRunnerID {
		return nil, fmt.Errorf("%w: local is the server's own machine and is not registered", ErrInvalid)
	}
	if _, err := tx.Exec(`DELETE FROM runner_enrollments WHERE runner_id = ?`, r.ID); err != nil {
		return nil, fmt.Errorf("drop earlier runner codes: %w", err)
	}
	now := s.runnerNow()
	out := &model.RunnerEnrollment{Runner: r.Runner, Code: newRunnerCode(), ExpiresAt: now.Add(runnerCodeTTL)}
	if _, err := tx.Exec(`INSERT INTO runner_enrollments (code_hash, runner_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		hashSecret(out.Code), r.ID, formatTime(out.ExpiresAt), formatTime(now)); err != nil {
		return nil, fmt.Errorf("add runner code: %w", err)
	}
	return out, nil
}

// RegisterRunner exchanges a one-time code for the runner's token.
func (s *Store) RegisterRunner(ctx context.Context, code string) (*model.RunnerRegistration, error) {
	var out *model.RunnerRegistration
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		now := formatTime(s.runnerNow())
		reg := &model.RunnerRegistration{Token: newRunnerSecret(runnerTokenPrefix)}
		err := tx.QueryRow(`UPDATE runner_enrollments SET used_at = ? WHERE code_hash = ? AND used_at IS NULL AND expires_at > ?
			AND runner_id IN (SELECT id FROM runners WHERE revoked_at IS NULL) RETURNING runner_id`,
			now, hashSecret(strings.TrimSpace(code)), now).Scan(&reg.RunnerID)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: the code is wrong, was used or has expired; make a new one", ErrInvalid)
		}
		if err != nil {
			return fmt.Errorf("use runner code: %w", err)
		}
		if err := tx.QueryRow(`UPDATE runners SET token_hash = ? WHERE id = ? RETURNING name`, hashSecret(reg.Token), reg.RunnerID).Scan(&reg.Name); err != nil {
			return fmt.Errorf("register runner: %w", err)
		}
		out = reg
		return nil
	})
	return out, err
}

// RunnerIDByToken returns the runner a token belongs to, or ErrRunnerRevoked.
func (s *Store) RunnerIDByToken(ctx context.Context, token string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM runners WHERE token_hash = ? AND revoked_at IS NULL`, hashSecret(token)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrRunnerRevoked
	}
	return id, err
}

// UpdateRunner renames, enables, disables or limits a runner.
func (s *Store) UpdateRunner(ctx context.Context, name string, in model.UpdateRunnerInput) (*model.Runner, error) {
	var out *model.Runner
	err := s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		r, err := s.runnerByNameTx(tx, name)
		if err != nil {
			return err
		}
		if in.Name != nil && *in.Name != r.Name {
			if r.ID == model.LocalRunnerID {
				return fmt.Errorf("%w: local cannot be renamed", ErrInvalid)
			}
			if err := validateRunnerName(*in.Name); err != nil {
				return err
			}
			r.Name = *in.Name
		}
		patch(&r.Enabled, in.Enabled)
		if n := in.MaxSessions; n != nil && (*n < 0 || *n > model.MaxRunnerSessions) {
			return fmt.Errorf("%w: max_sessions must be between 0 and %d", ErrInvalid, model.MaxRunnerSessions)
		}
		patch(&r.MaxSessions, in.MaxSessions)
		if _, err := tx.Exec(`UPDATE runners SET name = ?, enabled = ?, max_sessions = ? WHERE id = ?`, r.Name, r.Enabled, r.MaxSessions, r.ID); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: a runner named %s already exists", ErrConflict, r.Name)
			}
			return fmt.Errorf("update runner: %w", err)
		}
		working, err := workingByRunnerTx(tx)
		if err != nil {
			return err
		}
		r.WorkingSessions = working[r.ID]
		s.fillStatus(r)
		out = &r.Runner
		return nil
	})
	return out, err
}

// RetryRunnerUpdate tells a runner to try its failed update again. It learns it
// from the answer to its next heartbeat.
func (s *Store) RetryRunnerUpdate(ctx context.Context, name string) (*model.Runner, error) {
	var out *model.Runner
	err := s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		r, err := s.runnerByNameTx(tx, name)
		if err != nil {
			return err
		}
		if r.Update == nil || r.Update.State != model.RunnerUpdateFailed {
			return fmt.Errorf("%w: the last update of %s did not fail", ErrConflict, r.Name)
		}
		if _, err := tx.Exec(`UPDATE runners SET update_retry = update_retry + 1 WHERE id = ?`, r.ID); err != nil {
			return fmt.Errorf("retry update: %w", err)
		}
		working, err := workingByRunnerTx(tx)
		if err != nil {
			return err
		}
		r.WorkingSessions = working[r.ID]
		s.fillStatus(r)
		out = &r.Runner
		return nil
	})
	return out, err
}

// RevokeRunner ends a runner's access. Jobs that another runner may run go back
// to the queue, the others fail.
func (s *Store) RevokeRunner(ctx context.Context, name string) (*model.Runner, error) {
	var out *model.Runner
	err := s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		r, err := s.runnerByNameTx(tx, name)
		if err != nil {
			return err
		}
		if r.ID == model.LocalRunnerID {
			return fmt.Errorf("%w: local is the server's own machine and cannot be revoked, only disabled", ErrInvalid)
		}
		now := s.runnerNow()
		if _, err := tx.Exec(`UPDATE runners SET revoked_at = ?, token_hash = NULL, instance_id = '' WHERE id = ?`, formatTime(now), r.ID); err != nil {
			return fmt.Errorf("revoke runner: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM runner_enrollments WHERE runner_id = ?`, r.ID); err != nil {
			return fmt.Errorf("drop runner codes: %w", err)
		}
		if err := s.endSessionTokensTx(tx, `runner_id = ?`, r.ID); err != nil {
			return err
		}
		if err := s.endRunnerTerminalsTx(tx, r.ID, runnerRevokedReason); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE runner_cleanups SET closed_at = ?, note = ? WHERE runner_id = ? AND closed_at IS NULL`,
			formatTime(now), runnerRevokedReason, r.ID); err != nil {
			return fmt.Errorf("close runner cleanups: %w", err)
		}
		if err := stopRevokedSessionsTx(tx, r.ID); err != nil {
			return err
		}
		// A lost one-shot job waits for a late result that can no longer come.
		if _, err := tx.Exec(`UPDATE runner_jobs SET lost = 0 WHERE runner_id = ? AND lost = 1`, r.ID); err != nil {
			return fmt.Errorf("close lost jobs: %w", err)
		}
		jobs, err := queryAll(tx, `SELECT `+runnerJobCols+` FROM runner_jobs WHERE (state = 'running' AND runner_id = ?) OR (state = 'waiting' AND pinned_runner_id = ?)`,
			scanRunnerJobRow, r.ID, r.ID)
		if err != nil {
			return fmt.Errorf("list the runner's jobs: %w", err)
		}
		for i := range jobs {
			j := &jobs[i]
			switch {
			case j.cancelRequested:
				err = s.finishRunnerJobTx(tx, j, model.RunnerJobCanceled, nil, "")
			case j.repeatable && j.pinnedID == "":
				err = requeueRunnerJobTx(tx, j)
			default:
				err = s.finishRunnerJobTx(tx, j, model.RunnerJobFailed, nil, runnerRevokedReason)
			}
			if err != nil {
				return err
			}
		}
		r.RevokedAt = &now
		s.fillStatus(r)
		out = &r.Runner
		return nil
	})
	return out, err
}

// stopRevokedSessionsTx ends what the sessions of a revoked runner still wait
// for. Their hosts are refused from now on, so nothing else would say that they
// are over.
func stopRevokedSessionsTx(tx *sql.Tx, runnerID string) error {
	ids, err := queryAll(tx, `SELECT id FROM agent_sessions WHERE runner_id = ? AND state <> 'finished'`,
		func(r rowScanner) (*string, error) { var id string; return &id, r.Scan(&id) }, runnerID)
	if err != nil {
		return fmt.Errorf("list the runner's sessions: %w", err)
	}
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE agent_sessions SET state = 'stopped', state_detail = ?, resume_at = '', resume_count = 0,
			sign_in_since = '', updated_at = ? WHERE id = ?`, runnerRevokedReason, nowString(), id); err != nil {
			return fmt.Errorf("stop the runner's session: %w", err)
		}
		if err := withdrawMessagesTx(tx, id, runnerRevokedReason); err != nil {
			return err
		}
	}
	return nil
}

// RevokedRunner returns the name of a runner that was revoked, "" for any other.
func (s *Store) RevokedRunner(ctx context.Context, id string) (string, error) {
	var name string
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		name, err = revokedRunnerTx(tx, id)
		return err
	})
	return name, err
}

func revokedRunnerTx(tx *sql.Tx, id string) (string, error) {
	var name string
	err := tx.QueryRow(`SELECT name FROM runners WHERE id = ? AND revoked_at IS NOT NULL`, id).Scan(&name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("look for a revoked runner: %w", err)
	}
	return name, nil
}

// CheckRunnerNotRevoked refuses to go on with a session of a revoked runner.
func (s *Store) CheckRunnerNotRevoked(ctx context.Context, id string) error {
	return s.readTx(ctx, func(tx *sql.Tx) error { return refuseRevokedTx(tx, id) })
}

// refuseRevokedTx refuses to go on with a session of a revoked runner.
func refuseRevokedTx(tx *sql.Tx, id string) error {
	name, err := revokedRunnerTx(tx, id)
	if err == nil && name != "" {
		err = fmt.Errorf("%w: runner %s was revoked, so its sessions cannot be continued", ErrConflict, name)
	}
	return err
}

// projectRunnerRow is an entry of a runner list with the path that applies.
type projectRunnerRow struct {
	runnerID, path, check string
}

// projectRunnersTx returns a project's list in priority order. The path of
// local is the project's repo_path.
func projectRunnersTx(tx *sql.Tx, projectID string) ([]projectRunnerRow, error) {
	return queryAll(tx, `SELECT pr.runner_id, CASE WHEN pr.runner_id = 'local' THEN COALESCE(p.repo_path, '') ELSE pr.repo_path END, pr.path_check
		FROM project_runners pr JOIN projects p ON p.id = pr.project_id WHERE pr.project_id = ? ORDER BY pr.position`,
		func(r rowScanner) (*projectRunnerRow, error) {
			var v projectRunnerRow
			return &v, r.Scan(&v.runnerID, &v.path, &v.check)
		}, projectID)
}

func (s *Store) projectRunnerViewTx(tx *sql.Tx, projectID string) ([]model.ProjectRunner, error) {
	runners, err := s.runnersTx(tx)
	if err != nil {
		return nil, err
	}
	rows, err := projectRunnersTx(tx, projectID)
	if err != nil {
		return nil, fmt.Errorf("list project runners: %w", err)
	}
	out := make([]model.ProjectRunner, 0, len(rows))
	for _, row := range rows {
		r := runners[row.runnerID]
		v := model.ProjectRunner{RunnerID: r.ID, Name: r.Name, Status: r.Status, LastSeenAt: r.LastSeenAt, RepoPath: row.path}
		if row.check != "" {
			var c model.RunnerPathCheck
			if err := json.Unmarshal([]byte(row.check), &c); err != nil {
				return nil, fmt.Errorf("path check of runner %s: %w", r.Name, err)
			}
			// The path of local changes outside this list.
			if c.Path == row.path {
				v.Check = &c
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// ProjectRunners returns a project's runner list in priority order. An empty
// list means the server's own machine.
func (s *Store) ProjectRunners(ctx context.Context, prefix string) ([]model.ProjectRunner, error) {
	var out []model.ProjectRunner
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		out, err = s.projectRunnerViewTx(tx, p.ID)
		return err
	})
	return out, err
}

// SetProjectRunners replaces a project's runner list and asks each runner to
// check its path. Runners that are offline check it when they are back.
func (s *Store) SetProjectRunners(ctx context.Context, actor, prefix string, in []model.ProjectRunnerInput) ([]model.ProjectRunner, error) {
	var out []model.ProjectRunner
	err := s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		old, err := projectRunnersTx(tx, p.ID)
		if err != nil {
			return fmt.Errorf("list project runners: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM project_runners WHERE project_id = ?`, p.ID); err != nil {
			return fmt.Errorf("clear project runners: %w", err)
		}
		seen := map[string]bool{}
		for i, e := range in {
			r, err := s.runnerByNameTx(tx, e.Runner)
			if err != nil {
				return err
			}
			if seen[r.ID] {
				return fmt.Errorf("%w: runner %s is listed twice", ErrInvalid, r.Name)
			}
			seen[r.ID] = true
			path := strings.TrimSpace(e.RepoPath)
			local := ""
			if p.RepoPath != nil {
				local = *p.RepoPath
			}
			switch {
			case r.ID != model.LocalRunnerID && !strings.HasPrefix(path, "/"):
				return fmt.Errorf("%w: runner %s needs the absolute path of the repository on that machine", ErrInvalid, r.Name)
			case r.ID == model.LocalRunnerID && path != "" && path != local:
				return fmt.Errorf("%w: the path of local is the project's repo_path, change it there", ErrInvalid)
			}
			check, effective := "", path
			if r.ID == model.LocalRunnerID {
				path, effective = "", local
			}
			for _, o := range old {
				if o.runnerID == r.ID && o.path == effective {
					check = o.check
				}
			}
			if _, err := tx.Exec(`INSERT INTO project_runners (project_id, runner_id, position, repo_path, path_check) VALUES (?, ?, ?, ?, ?)`,
				p.ID, r.ID, i, path, check); err != nil {
				return fmt.Errorf("add project runner: %w", err)
			}
		}
		if err := checkLocalMergeRunnersTx(tx, p.ID, p.Integration); err != nil {
			return err
		}
		if p.RefineAutoStart {
			ok, err := refineRepoTx(tx, p.ID, p.RepoPath != nil)
			if err != nil {
				return err
			}
			if !ok {
				return errAutoStartNeedsRepo
			}
		}
		if err := s.enqueueRepoChecksTx(tx, p.ID); err != nil {
			return err
		}
		if err := appendEvent(tx, actor, "project.updated", p.ID, nil, map[string]any{"prefix": p.Prefix}); err != nil {
			return err
		}
		out, err = s.projectRunnerViewTx(tx, p.ID)
		return err
	})
	return out, err
}

// checkLocalMergeRunnersTx refuses several runners for a project that merges
// locally: each one would merge into its own copy of the main branch.
func checkLocalMergeRunnersTx(tx *sql.Tx, projectID, integration string) error {
	if integration != model.IntegrationLocalMerge {
		return nil
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM project_runners WHERE project_id = ?`, projectID).Scan(&n); err != nil {
		return fmt.Errorf("count project runners: %w", err)
	}
	if n > 1 {
		return fmt.Errorf("%w: a project that merges locally can list only one runner, because each runner has its own main branch", ErrInvalid)
	}
	return nil
}

func repoCheckKeyPrefix(projectID string) string {
	return model.RunnerJobRepoCheck + "/" + projectID + "/"
}

// enqueueRepoChecksTx replaces the unfinished path checks of a project by one
// for each listed runner that has a path.
func (s *Store) enqueueRepoChecksTx(tx *sql.Tx, projectID string) error {
	prefix := repoCheckKeyPrefix(projectID)
	jobs, err := queryAll(tx, `SELECT `+runnerJobCols+` FROM runner_jobs WHERE project_id = ? AND kind = ? AND state IN ('waiting', 'running')`,
		scanRunnerJobRow, projectID, model.RunnerJobRepoCheck)
	if err != nil {
		return fmt.Errorf("list path checks: %w", err)
	}
	for i := range jobs {
		if err := s.cancelRunnerJobTx(tx, &jobs[i]); err != nil {
			return err
		}
	}
	runners, err := s.runnersTx(tx)
	if err != nil {
		return err
	}
	list, err := projectRunnersTx(tx, projectID)
	if err != nil {
		return fmt.Errorf("list project runners: %w", err)
	}
	for _, e := range list {
		if e.path == "" || runners[e.runnerID].RevokedAt != nil {
			continue
		}
		if _, _, err := s.enqueueRunnerJobTx(tx, model.RunnerJobSpec{
			Key: prefix + e.runnerID + "/" + ulid.Make().String(), Kind: model.RunnerJobRepoCheck,
			ProjectID: projectID, PinnedRunnerID: e.runnerID, Payload: model.RunnerRepoCheckPayload{Path: e.path},
		}); err != nil {
			return err
		}
	}
	return nil
}

// localPathChangedTx asks local to check a changed repo_path when the project
// lists it. A project without a list writes no job.
func (s *Store) localPathChangedTx(tx *sql.Tx, projectID string) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM project_runners WHERE project_id = ? AND runner_id = 'local'`, projectID).Scan(&n); err != nil {
		return fmt.Errorf("find local in project runners: %w", err)
	}
	if n == 0 {
		return nil
	}
	return s.enqueueRepoChecksTx(tx, projectID)
}

func defaultRunnerIDsTx(tx *sql.Tx) ([]string, error) {
	var v string
	err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, settingDefaultRunners).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read default runners: %w", err)
	}
	var ids []string
	if err := json.Unmarshal([]byte(v), &ids); err != nil {
		return nil, fmt.Errorf("read default runners: %w", err)
	}
	return ids, nil
}

// DefaultRunners returns the runner list of work that belongs to no project.
// An empty list means the server's own machine.
func (s *Store) DefaultRunners(ctx context.Context) ([]model.ProjectRunner, error) {
	var out []model.ProjectRunner
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = s.defaultRunnerViewTx(tx)
		return err
	})
	return out, err
}

func (s *Store) defaultRunnerViewTx(tx *sql.Tx) ([]model.ProjectRunner, error) {
	ids, err := defaultRunnerIDsTx(tx)
	if err != nil {
		return nil, err
	}
	runners, err := s.runnersTx(tx)
	if err != nil {
		return nil, err
	}
	out := []model.ProjectRunner{}
	for _, id := range ids {
		if r := runners[id]; r != nil {
			out = append(out, model.ProjectRunner{RunnerID: r.ID, Name: r.Name, Status: r.Status})
		}
	}
	return out, nil
}

// SetDefaultRunners replaces the runner list of work that belongs to no project.
func (s *Store) SetDefaultRunners(ctx context.Context, actor string, names []string) ([]model.ProjectRunner, error) {
	var out []model.ProjectRunner
	err := s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		ids := []string{}
		for _, n := range names {
			r, err := s.runnerByNameTx(tx, n)
			if err != nil {
				return err
			}
			if slices.Contains(ids, r.ID) {
				return fmt.Errorf("%w: runner %s is listed twice", ErrInvalid, r.Name)
			}
			ids = append(ids, r.ID)
		}
		var err error
		if len(ids) == 0 {
			_, err = tx.Exec(`DELETE FROM settings WHERE key = ?`, settingDefaultRunners)
		} else {
			b, _ := json.Marshal(ids)
			_, err = tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
				settingDefaultRunners, string(b), actor, nowString())
		}
		if err != nil {
			return fmt.Errorf("save default runners: %w", err)
		}
		out, err = s.defaultRunnerViewTx(tx)
		return err
	})
	return out, err
}
