package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/rank"
)

const (
	projectCols = `id, prefix, name, description, next_task_number, archived_at, created_at, updated_at, repo_path, refine_language, refine_auto_apply, refine_auto_start, refine_auto_backend, refine_instructions, refine_analysis_enabled, refine_review_to_todo, merged_review_enabled, agent_local_files, instruction_paths, integration, merge_method, launch_template, repo_managed, repo_clone_url, inbox, inbox_auto_move, inbox_auto_sort, agent_auto_start, work_kinds, auto_merge, auto_merge_check_command, auto_merge_check_source, agent_auto_start_unblocked, auto_close_merged`
	typeCols    = `id, project_id, name, rank, is_default, created_at, updated_at`
	statusCols  = `id, project_id, name, category, rank, is_default, created_at, updated_at`
)

var (
	defaultTypeNames = []string{"Goal", "Feature", "Task", "Step"}

	defaultStatusSpecs = []struct {
		name string
		cat  model.Category
	}{
		{"Backlog", model.CategoryBacklog},
		{"Todo", model.CategoryTodo},
		{"In Progress", model.CategoryInProgress},
		{"Waiting", model.CategoryWaiting},
		{"Done", model.CategoryDone},
		{"Canceled", model.CategoryCanceled},
	}
)

// timeLayout is a fixed-width RFC3339 layout. RFC3339Nano trims trailing zeros,
// which would make stored strings sort out of time order.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// formatTime formats t in UTC for storage.
func formatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func nowString() string { return formatTime(time.Now()) }

func parseTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse time %q: %w", s, err)
	}
	return t.UTC(), nil
}

// rowScanner is satisfied by *sql.Row and *sql.Rows.
type rowScanner interface{ Scan(dest ...any) error }

func scanProject(r rowScanner) (*model.Project, error) {
	var p model.Project
	var archived, repoPath, refineLang sql.NullString
	var autoApply, autoStart, analysisEnabled, reviewToTodo, mergedReview, managed, inbox, inboxAutoMove, inboxAutoSort, agentAutoStart, autoStartUnblocked, autoClose int
	var created, updated, localFiles, instructionPaths, workKinds string
	if err := r.Scan(&p.ID, &p.Prefix, &p.Name, &p.Description, &p.NextTaskNumber, &archived, &created, &updated, &repoPath, &refineLang, &autoApply, &autoStart, &p.RefineAutoBackend, &p.RefineInstructions, &analysisEnabled, &reviewToTodo, &mergedReview, &localFiles, &instructionPaths, &p.Integration, &p.MergeMethod, &p.LaunchTemplate, &managed, &p.RepoCloneURL, &inbox, &inboxAutoMove, &inboxAutoSort, &agentAutoStart, &workKinds, &p.AutoMerge, &p.AutoMergeCheckCommand, &p.AutoMergeCheckSource, &autoStartUnblocked, &autoClose); err != nil {
		return nil, err
	}
	var err error
	if p.WorkKinds, err = decodeWorkKinds(workKinds); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(localFiles), &p.AgentLocalFiles); err != nil {
		return nil, fmt.Errorf("decode agent_local_files of %s: %w", p.Prefix, err)
	}
	if p.AgentLocalFiles == nil {
		p.AgentLocalFiles = []string{}
	}
	if err := json.Unmarshal([]byte(instructionPaths), &p.InstructionPaths); err != nil {
		return nil, fmt.Errorf("decode instruction_paths of %s: %w", p.Prefix, err)
	}
	if p.InstructionPaths == nil {
		p.InstructionPaths = []string{}
	}
	p.RefineAutoApply = autoApply != 0
	p.RefineAutoStart = autoStart != 0
	p.RefineAnalysisEnabled = analysisEnabled != 0
	p.RefineReviewToTodo = reviewToTodo != 0
	p.MergedReviewEnabled = mergedReview != 0
	p.RepoManaged = managed != 0
	p.Inbox = inbox != 0
	p.InboxAutoMove = inboxAutoMove != 0
	p.InboxAutoSort = inboxAutoSort != 0
	p.AgentAutoStart = agentAutoStart != 0
	p.AgentAutoStartUnblocked = autoStartUnblocked != 0
	p.AutoCloseMerged = autoClose != 0
	if repoPath.Valid {
		p.RepoPath = &repoPath.String
	}
	if refineLang.Valid {
		p.RefineLanguage = &refineLang.String
	}
	if archived.Valid {
		t, err := parseTime(archived.String)
		if err != nil {
			return nil, err
		}
		p.ArchivedAt = &t
	}
	if p.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if p.UpdatedAt, err = parseTime(updated); err != nil {
		return nil, err
	}
	return &p, nil
}

// parseTimes parses a created_at/updated_at column pair.
func parseTimes(created, updated string) (c, u time.Time, err error) {
	if c, err = parseTime(created); err != nil {
		return
	}
	u, err = parseTime(updated)
	return
}

func scanType(r rowScanner) (*model.TaskType, error) {
	var t model.TaskType
	var isDefault int
	var created, updated string
	if err := r.Scan(&t.ID, &t.ProjectID, &t.Name, &t.Rank, &isDefault, &created, &updated); err != nil {
		return nil, err
	}
	t.IsDefault = isDefault != 0
	var err error
	if t.CreatedAt, t.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &t, nil
}

func scanStatus(r rowScanner) (*model.Status, error) {
	var st model.Status
	var cat string
	var isDefault int
	var created, updated string
	if err := r.Scan(&st.ID, &st.ProjectID, &st.Name, &cat, &st.Rank, &isDefault, &created, &updated); err != nil {
		return nil, err
	}
	st.Category = model.Category(cat)
	st.IsDefault = isDefault != 0
	var err error
	if st.CreatedAt, st.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &st, nil
}

// validateRepoPath requires an absolute path to an existing directory.
func validateRepoPath(p string) error {
	if !filepath.IsAbs(p) {
		return fmt.Errorf("%w: repo_path %q must be an absolute path", ErrInvalid, p)
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.IsDir() {
		return fmt.Errorf("%w: repo_path %q is not an existing directory", ErrInvalid, p)
	}
	return nil
}

// checkInbox refuses an inbox with a repository or archived (inbox design
// 3.1). A repository would invite agent sessions, which belong in the target
// project, and an archived inbox would leave tasks with nowhere to go.
func checkInbox(prefix string, wasInbox, hasRepo, archived bool) error {
	switch {
	case hasRepo:
		return errInboxRepo(prefix)
	case archived && wasInbox:
		return fmt.Errorf("%w: project %s is the inbox; clear the inbox flag before archiving it", ErrInvalid, prefix)
	case archived:
		return fmt.Errorf("%w: project %s is archived and cannot be the inbox", ErrInvalid, prefix)
	}
	return nil
}

func errInboxRepo(prefix string) error {
	return fmt.Errorf("%w: project %s is the inbox, which cannot have a repository", ErrInvalid, prefix)
}

// errAutoStartNeedsRepo rejects auto start on a project without a repository:
// the result is not accurate enough without one to read.
var errAutoStartNeedsRepo = fmt.Errorf("%w: refine_auto_start needs a repo_path or a runner with a path", ErrInvalid)

// errAgentAutoStartNeedsRepo is the same rule for agent_auto_start: a session
// needs a worktree of the repository.
var errAgentAutoStartNeedsRepo = fmt.Errorf("%w: agent_auto_start needs a repo_path or a runner with a path", ErrInvalid)

// normalizeLocalFiles maps a pattern list the model rejects to ErrInvalid.
func normalizeLocalFiles(in []string) ([]string, error) {
	out, err := model.NormalizeAgentLocalFiles(in)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	return out, nil
}

// normalizeInstructionPaths maps a pattern list the model rejects to ErrInvalid.
func normalizeInstructionPaths(in []string) ([]string, error) {
	out, err := model.NormalizeInstructionPaths(in)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	return out, nil
}

// normalizeIntegration maps an unknown integration mode to ErrInvalid.
func normalizeIntegration(s string) (string, error) {
	if !model.ValidIntegration(s) {
		return "", fmt.Errorf("%w: integration %q must be %q or %q", ErrInvalid, s, model.IntegrationPR, model.IntegrationLocalMerge)
	}
	return s, nil
}

// normalizeAutoMerge maps an unknown auto-merge mode to ErrInvalid. Empty means
// off.
func normalizeAutoMerge(s string) (string, error) {
	if s == "" {
		return model.AutoMergeOff, nil
	}
	if !model.ValidAutoMerge(s) {
		return "", fmt.Errorf("%w: auto_merge %q must be %q, %q or %q", ErrInvalid, s, model.AutoMergeOff, model.AutoMergeDocsTests, model.AutoMergeCode)
	}
	return s, nil
}

// normalizeCheckSource maps an unknown auto-merge check source to ErrInvalid.
// Empty means command.
func normalizeCheckSource(s string) (string, error) {
	if s == "" {
		return model.CheckSourceCommand, nil
	}
	if !model.ValidCheckSource(s) {
		return "", fmt.Errorf("%w: auto_merge_check_source %q must be %q or %q", ErrInvalid, s, model.CheckSourceCommand, model.CheckSourceGitHubCI)
	}
	return s, nil
}

// checkSourceFits refuses the pull request's CI as the check source of a
// project that merges locally: there is no pull request to read it from.
func checkSourceFits(source, integration string) error {
	if source == model.CheckSourceGitHubCI && integration != model.IntegrationPR {
		return fmt.Errorf("%w: auto_merge_check_source %q needs integration %q", ErrInvalid, source, model.IntegrationPR)
	}
	return nil
}

// normalizeMergeMethod maps an unknown merge method to ErrInvalid. Empty is
// valid and follows the server-wide setting.
func normalizeMergeMethod(s string) (string, error) {
	if s != "" && !model.ValidMergeMethod(s) {
		return "", fmt.Errorf("%w: merge_method %q must be %q, %q, %q or empty", ErrInvalid, s, model.MergeMethodMerge, model.MergeMethodSquash, model.MergeMethodRebase)
	}
	return s, nil
}

// normalizeAutoBackend maps an unknown automatic refine backend to ErrInvalid.
// Empty is valid and follows the server default.
// normalizeRefineInstructions trims the text and bounds it, because every
// refine run pays for each byte.
func normalizeRefineInstructions(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > model.MaxRefineInstructions {
		return "", fmt.Errorf("%w: refine_instructions is %d bytes, the limit is %d", ErrInvalid, len(s), model.MaxRefineInstructions)
	}
	return s, nil
}

// normalizeLaunchTemplate trims the text and bounds it.
func normalizeLaunchTemplate(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > model.MaxLaunchTemplate {
		return "", fmt.Errorf("%w: launch_template is %d bytes, the limit is %d", ErrInvalid, len(s), model.MaxLaunchTemplate)
	}
	return s, nil
}

func normalizeAutoBackend(s string) (string, error) {
	if s != "" && !model.ValidRefineBackend(s) {
		return "", fmt.Errorf("%w: refine_auto_backend %q must be %q, %q or empty", ErrInvalid, s, model.RefineBackendClaude, model.RefineBackendCodex)
	}
	return s, nil
}

// nullIfEmpty maps nil and "" to SQL NULL.
func nullIfEmpty(s *string) any {
	if s == nil || *s == "" {
		return nil
	}
	return *s
}

// notFoundIfNoRows maps sql.ErrNoRows to ErrNotFound with a description.
func notFoundIfNoRows(err error, what string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrNotFound, what)
	}
	return err
}

func invalidIfNoRows(err error, what string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrInvalid, what)
	}
	return err
}

// rankAfter returns the first rank when prev is empty, else a rank after prev.
func rankAfter(prev string) (string, error) {
	if prev == "" {
		return rank.Initial(), nil
	}
	return rank.Between(prev, "")
}

// nextRank returns a rank after the last row of table in the project.
// table is always a package constant, never caller input.
func nextRank(tx *sql.Tx, table, projectID string) (string, error) {
	var last sql.NullString
	if err := tx.QueryRow(`SELECT MAX(rank) FROM `+table+` WHERE project_id = ?`, projectID).Scan(&last); err != nil {
		return "", err
	}
	return rankAfter(last.String)
}

// --- resolvers (used by the task layer) ---

func projectByPrefix(tx *sql.Tx, prefix string) (*model.Project, error) {
	p, err := scanProject(tx.QueryRow(`SELECT `+projectCols+` FROM projects WHERE prefix = ?`, prefix))
	if err != nil {
		return nil, notFoundIfNoRows(err, "project "+prefix)
	}
	return p, nil
}

func resolveType(tx *sql.Tx, projectID, name string) (*model.TaskType, error) {
	t, err := scanType(tx.QueryRow(`SELECT `+typeCols+` FROM task_types WHERE project_id = ? AND lower(name) = lower(?)`, projectID, name))
	if err != nil {
		return nil, invalidIfNoRows(err, "unknown type "+name)
	}
	return t, nil
}

func resolveStatus(tx *sql.Tx, projectID, name string) (*model.Status, error) {
	st, err := scanStatus(tx.QueryRow(`SELECT `+statusCols+` FROM statuses WHERE project_id = ? AND lower(name) = lower(?)`, projectID, name))
	if err != nil {
		return nil, invalidIfNoRows(err, "unknown status "+name)
	}
	return st, nil
}

func resolveMilestone(tx *sql.Tx, projectID, name string) (*model.Milestone, error) {
	var m model.Milestone
	var target, completed sql.NullString
	var created, updated string
	err := tx.QueryRow(
		`SELECT id, project_id, name, description, rank, target_date, completed_at, created_at, updated_at
		 FROM milestones WHERE project_id = ? AND lower(name) = lower(?)`, projectID, name,
	).Scan(&m.ID, &m.ProjectID, &m.Name, &m.Description, &m.Rank, &target, &completed, &created, &updated)
	if err != nil {
		return nil, invalidIfNoRows(err, "unknown milestone "+name)
	}
	if target.Valid {
		m.TargetDate = &target.String
	}
	if completed.Valid {
		t, err := parseTime(completed.String)
		if err != nil {
			return nil, err
		}
		m.CompletedAt = &t
	}
	if m.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if m.UpdatedAt, err = parseTime(updated); err != nil {
		return nil, err
	}
	return &m, nil
}

func defaultType(tx *sql.Tx, projectID string) (*model.TaskType, error) {
	return scanType(tx.QueryRow(`SELECT `+typeCols+` FROM task_types WHERE project_id = ? AND is_default = 1`, projectID))
}

func defaultStatus(tx *sql.Tx, projectID string) (*model.Status, error) {
	return scanStatus(tx.QueryRow(`SELECT `+statusCols+` FROM statuses WHERE project_id = ? AND is_default = 1`, projectID))
}

// --- projects ---

// isUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// CreateProject creates a project with the default task types and statuses.
func (s *Store) CreateProject(ctx context.Context, actor string, in model.CreateProjectInput) (*model.Project, error) {
	if !model.ValidPrefix(in.Prefix) {
		return nil, fmt.Errorf("%w: prefix %q must match [A-Z][A-Z0-9]{1,9}", ErrInvalid, in.Prefix)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: project name is required", ErrInvalid)
	}
	if in.RepoPath != nil && *in.RepoPath != "" {
		if err := validateRepoPath(*in.RepoPath); err != nil {
			return nil, err
		}
	}
	// New projects start with auto-apply on.
	autoApply := in.RefineAutoApply == nil || *in.RefineAutoApply
	autoBackend := ""
	if in.RefineAutoBackend != nil {
		var err error
		if autoBackend, err = normalizeAutoBackend(*in.RefineAutoBackend); err != nil {
			return nil, err
		}
	}
	instructions := ""
	if in.RefineInstructions != nil {
		var err error
		if instructions, err = normalizeRefineInstructions(*in.RefineInstructions); err != nil {
			return nil, err
		}
	}
	analysisEnabled := in.RefineAnalysisEnabled == nil || *in.RefineAnalysisEnabled
	reviewToTodo := in.RefineReviewToTodo == nil || *in.RefineReviewToTodo
	mergedReview := in.MergedReviewEnabled == nil || *in.MergedReviewEnabled
	autoStart := in.RefineAutoStart != nil && *in.RefineAutoStart
	if autoStart && (in.RepoPath == nil || *in.RepoPath == "") {
		return nil, errAutoStartNeedsRepo
	}
	agentAutoStart := in.AgentAutoStart != nil && *in.AgentAutoStart
	if agentAutoStart && (in.RepoPath == nil || *in.RepoPath == "") {
		return nil, errAgentAutoStartNeedsRepo
	}
	autoStartUnblocked := in.AgentAutoStartUnblocked != nil && *in.AgentAutoStartUnblocked
	localFiles := slices.Clone(model.DefaultAgentLocalFiles)
	if in.AgentLocalFiles != nil {
		var err error
		if localFiles, err = normalizeLocalFiles(*in.AgentLocalFiles); err != nil {
			return nil, err
		}
	}
	localFilesJSON, err := json.Marshal(localFiles)
	if err != nil {
		return nil, fmt.Errorf("encode agent_local_files: %w", err)
	}
	instructionPaths := []string{}
	if in.InstructionPaths != nil {
		if instructionPaths, err = normalizeInstructionPaths(*in.InstructionPaths); err != nil {
			return nil, err
		}
	}
	instructionPathsJSON, err := json.Marshal(instructionPaths)
	if err != nil {
		return nil, fmt.Errorf("encode instruction_paths: %w", err)
	}
	integration := model.IntegrationPR
	if in.Integration != nil {
		if integration, err = normalizeIntegration(*in.Integration); err != nil {
			return nil, err
		}
	}
	mergeMethod := ""
	if in.MergeMethod != nil {
		if mergeMethod, err = normalizeMergeMethod(*in.MergeMethod); err != nil {
			return nil, err
		}
	}
	autoMerge := model.AutoMergeOff
	if in.AutoMerge != nil {
		if autoMerge, err = normalizeAutoMerge(*in.AutoMerge); err != nil {
			return nil, err
		}
	}
	autoMergeCheck := ""
	if in.AutoMergeCheckCommand != nil {
		autoMergeCheck = strings.TrimSpace(*in.AutoMergeCheckCommand)
	}
	autoMergeSource := model.CheckSourceCommand
	if in.AutoMergeCheckSource != nil {
		if autoMergeSource, err = normalizeCheckSource(*in.AutoMergeCheckSource); err != nil {
			return nil, err
		}
	}
	if err := checkSourceFits(autoMergeSource, integration); err != nil {
		return nil, err
	}
	launchTemplate := ""
	if in.LaunchTemplate != nil {
		if launchTemplate, err = normalizeLaunchTemplate(*in.LaunchTemplate); err != nil {
			return nil, err
		}
	}
	var out *model.Project
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		now := nowString()
		id := ulid.Make().String()
		_, err := tx.Exec(
			`INSERT INTO projects (id, prefix, name, description, next_task_number, created_at, updated_at, repo_path, refine_language, refine_auto_apply, refine_auto_start, refine_auto_backend, refine_instructions, refine_analysis_enabled, refine_review_to_todo, merged_review_enabled, agent_local_files, instruction_paths, integration, merge_method, launch_template, agent_auto_start, auto_merge, auto_merge_check_command, auto_merge_check_source, agent_auto_start_unblocked, auto_close_merged)
			 VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, in.Prefix, name, in.Description, now, now,
			nullIfEmpty(in.RepoPath), nullIfEmpty(in.RefineLanguage), autoApply, autoStart, autoBackend, instructions, analysisEnabled, reviewToTodo, mergedReview, string(localFilesJSON), string(instructionPathsJSON), integration, mergeMethod, launchTemplate, agentAutoStart, autoMerge, autoMergeCheck, autoMergeSource, autoStartUnblocked, in.AutoCloseMerged != nil && *in.AutoCloseMerged)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: project prefix %s already exists", ErrConflict, in.Prefix)
			}
			return fmt.Errorf("insert project: %w", err)
		}
		if in.WorkKinds != nil {
			if err := setProjectWorkKindsTx(tx, id, *in.WorkKinds); err != nil {
				return err
			}
		}
		prev := ""
		for _, n := range defaultTypeNames {
			r, err := rankAfter(prev)
			if err != nil {
				return err
			}
			prev = r
			if _, err := tx.Exec(
				`INSERT INTO task_types (id, project_id, name, rank, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				ulid.Make().String(), id, n, r, n == "Task", now, now); err != nil {
				return fmt.Errorf("insert default type: %w", err)
			}
		}
		prev = ""
		for _, spec := range defaultStatusSpecs {
			r, err := rankAfter(prev)
			if err != nil {
				return err
			}
			prev = r
			if _, err := tx.Exec(
				`INSERT INTO statuses (id, project_id, name, category, rank, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				ulid.Make().String(), id, spec.name, string(spec.cat), r, spec.name == "Backlog", now, now); err != nil {
				return fmt.Errorf("insert default status: %w", err)
			}
		}
		if err := appendEvent(tx, actor, "project.created", id, nil, map[string]any{"prefix": in.Prefix}); err != nil {
			return err
		}
		out, err = projectByPrefix(tx, in.Prefix)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetProject returns the project with the given prefix.
func (s *Store) GetProject(ctx context.Context, prefix string) (*model.Project, error) {
	var out *model.Project
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = projectByPrefix(tx, prefix)
		return err
	})
	return out, err
}

// projectOrder lists the inbox first, so every client shows it above the
// other projects, then the rest by prefix. alias is "" or a table alias with
// its dot.
func projectOrder(alias string) string {
	return alias + "inbox DESC, " + alias + "prefix"
}

// ListProjects lists projects ordered by prefix (the inbox first), hiding archived ones unless includeArchived.
func (s *Store) ListProjects(ctx context.Context, includeArchived bool) ([]model.Project, error) {
	q := `SELECT ` + projectCols + ` FROM projects`
	if !includeArchived {
		q += ` WHERE archived_at IS NULL`
	}
	q += ` ORDER BY ` + projectOrder("")
	out := []model.Project{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(q)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			p, err := scanProject(rows)
			if err != nil {
				return err
			}
			out = append(out, *p)
		}
		return rows.Err()
	})
	return out, err
}

// extraScanner lets the plain scan helpers read rows that carry extra
// trailing columns (aggregates) without duplicating their field lists.
type extraScanner struct {
	rowScanner
	extra []any
}

func (e extraScanner) Scan(dest ...any) error {
	return e.rowScanner.Scan(append(dest, e.extra...)...)
}

// aliasCols prefixes each column of a comma-separated list with alias.
func aliasCols(alias, cols string) string {
	parts := strings.Split(cols, ", ")
	for i, c := range parts {
		parts[i] = alias + "." + c
	}
	return strings.Join(parts, ", ")
}

// Task counts in summaries follow status categories, never status names.
const (
	openCountExpr = `COALESCE(SUM(CASE WHEN s.category NOT IN ('done', 'canceled') THEN 1 ELSE 0 END), 0)`
	doneCountExpr = `COALESCE(SUM(CASE WHEN s.category = 'done' THEN 1 ELSE 0 END), 0)`
)

// ListProjectSummaries is ListProjects plus each project's open task count.
func (s *Store) ListProjectSummaries(ctx context.Context, includeArchived bool) ([]model.ProjectSummary, error) {
	q := `SELECT ` + aliasCols("p", projectCols) + `, ` + openCountExpr + `,
  (SELECT COUNT(*) FROM refine_suggestions rs WHERE rs.project_id = p.id AND rs.status = 'pending')
FROM projects p
LEFT JOIN tasks t ON t.project_id = p.id AND ` + scheduleTemplateCond + `
LEFT JOIN statuses s ON s.id = t.status_id`
	if !includeArchived {
		q += ` WHERE p.archived_at IS NULL`
	}
	q += ` GROUP BY p.id ORDER BY ` + projectOrder("p.")
	out := []model.ProjectSummary{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(q)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var open, pending int64
			p, err := scanProject(extraScanner{rows, []any{&open, &pending}})
			if err != nil {
				return err
			}
			out = append(out, model.ProjectSummary{Project: *p, OpenTaskCount: open, PendingSuggestionCount: pending})
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	s.fillUnreviewedMerged(ctx, out)
	return out, nil
}

// UnreviewedMergedDays is how many days back, today included, the unreviewed
// merge count looks.
const UnreviewedMergedDays = 7

// fillUnreviewedMerged sets UnreviewedMergedCount of every project with a
// repository. Git runs outside any transaction and in parallel, and a git
// problem leaves the count at 0, because the list must not fail for it.
func (s *Store) fillUnreviewedMerged(ctx context.Context, out []model.ProjectSummary) {
	now := time.Now().In(time.Local)
	start := time.Date(now.Year(), now.Month(), now.Day()-(UnreviewedMergedDays-1), 0, 0, 0, 0, time.Local)
	end := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.Local).Add(-time.Second)
	shas := make([][]string, len(out))
	var wg sync.WaitGroup
	for i := range out {
		if !out[i].MergedReviewEnabled || (out[i].RepoPath == nil && s.gitSource == nil) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			repo, err := s.repositoryOf(ctx, out[i].ID, out[i].RepoPath)
			l, ok := repo.git.(gitstate.MergedSHALister)
			if err != nil || !ok || (repo.path == "" && !repo.remote) {
				return
			}
			c, cancel := context.WithTimeout(ctx, gitstate.ListDeadline)
			defer cancel()
			c, cancelSoon := repo.incidental(c)
			defer cancelSoon()
			if got, err := l.MergedSHAs(c, repo.path, start, end); err == nil {
				shas[i] = got
			}
		}()
	}
	wg.Wait()
	for i := range out {
		if len(shas[i]) == 0 {
			continue
		}
		var reviews map[string]*model.MergedReview
		var owner map[string]bool
		if err := s.readTx(ctx, func(tx *sql.Tx) error {
			var err error
			if reviews, err = mergeReviews(tx, out[i].ID, shas[i]); err != nil {
				return err
			}
			owner, err = ownerMerges(tx, out[i].ID, shas[i])
			return err
		}); err != nil {
			continue
		}
		// A merge the owner made themselves needs no review, marked or not.
		var n int64
		for _, sha := range shas[i] {
			if reviews[sha] == nil && !owner[sha] {
				n++
			}
		}
		out[i].UnreviewedMergedCount = n
	}
}

// UpdateProject changes a project's prefix, name, description or archived state.
func (s *Store) UpdateProject(ctx context.Context, actor, prefix string, in model.UpdateProjectInput) (*model.Project, error) {
	if in.Prefix != nil && !model.ValidPrefix(*in.Prefix) {
		return nil, fmt.Errorf("%w: prefix %q must match [A-Z][A-Z0-9]{1,9}", ErrInvalid, *in.Prefix)
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return nil, fmt.Errorf("%w: project name is required", ErrInvalid)
	}
	if in.RepoPath != nil && *in.RepoPath != "" {
		if err := validateRepoPath(*in.RepoPath); err != nil {
			return nil, err
		}
	}
	if in.Integration != nil {
		if _, err := normalizeIntegration(*in.Integration); err != nil {
			return nil, err
		}
	}
	if in.MergeMethod != nil {
		if _, err := normalizeMergeMethod(*in.MergeMethod); err != nil {
			return nil, err
		}
	}
	if in.AutoMerge != nil {
		if _, err := normalizeAutoMerge(*in.AutoMerge); err != nil {
			return nil, err
		}
	}
	if in.AutoMergeCheckSource != nil {
		if _, err := normalizeCheckSource(*in.AutoMergeCheckSource); err != nil {
			return nil, err
		}
	}
	var out *model.Project
	err := s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		newPrefix, name, desc := p.Prefix, p.Name, p.Description
		if in.Prefix != nil {
			newPrefix = *in.Prefix
		}
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		if in.Description != nil {
			desc = *in.Description
		}
		var repoPath, refineLang any
		if p.RepoPath != nil {
			repoPath = *p.RepoPath
		}
		if p.RefineLanguage != nil {
			refineLang = *p.RefineLanguage
		}
		managed, cloneURL := p.RepoManaged, p.RepoCloneURL
		if in.RepoPath != nil {
			repoPath = nullIfEmpty(in.RepoPath)
			// A hand-set path is no longer the directory milepost made or cloned.
			if p.RepoPath == nil || *in.RepoPath != *p.RepoPath {
				managed, cloneURL = false, ""
			}
		}
		if in.RefineLanguage != nil {
			refineLang = nullIfEmpty(in.RefineLanguage)
		}
		autoApply := p.RefineAutoApply
		patch(&autoApply, in.RefineAutoApply)
		autoStart := p.RefineAutoStart
		patch(&autoStart, in.RefineAutoStart)
		// Only a change of these is refused: a project can lose its last path
		// otherwise, and that must not block a rename.
		if autoStart && (in.RefineAutoStart != nil || in.RepoPath != nil) {
			ok, err := refineRepoTx(tx, p.ID, repoPath != nil)
			if err != nil {
				return err
			}
			if !ok {
				return errAutoStartNeedsRepo
			}
		}
		autoBackend := p.RefineAutoBackend
		if err := patchNormalized(&autoBackend, in.RefineAutoBackend, normalizeAutoBackend); err != nil {
			return err
		}
		instructions := p.RefineInstructions
		if err := patchNormalized(&instructions, in.RefineInstructions, normalizeRefineInstructions); err != nil {
			return err
		}
		analysisEnabled := p.RefineAnalysisEnabled
		patch(&analysisEnabled, in.RefineAnalysisEnabled)
		reviewToTodo := p.RefineReviewToTodo
		patch(&reviewToTodo, in.RefineReviewToTodo)
		mergedReview := p.MergedReviewEnabled
		patch(&mergedReview, in.MergedReviewEnabled)
		localFiles := p.AgentLocalFiles
		if err := patchNormalized(&localFiles, in.AgentLocalFiles, normalizeLocalFiles); err != nil {
			return err
		}
		localFilesJSON, err := json.Marshal(localFiles)
		if err != nil {
			return fmt.Errorf("encode agent_local_files: %w", err)
		}
		instructionPaths := p.InstructionPaths
		if err := patchNormalized(&instructionPaths, in.InstructionPaths, normalizeInstructionPaths); err != nil {
			return err
		}
		instructionPathsJSON, err := json.Marshal(instructionPaths)
		if err != nil {
			return fmt.Errorf("encode instruction_paths: %w", err)
		}
		// Integration and merge method were validated above and their normalizers
		// return the value unchanged, so a plain patch is enough.
		integration := p.Integration
		patch(&integration, in.Integration)
		mergeMethod := p.MergeMethod
		patch(&mergeMethod, in.MergeMethod)
		// Validated above, so these cannot fail here. They still map the empty
		// string to its default.
		autoMerge := p.AutoMerge
		if err := patchNormalized(&autoMerge, in.AutoMerge, normalizeAutoMerge); err != nil {
			return err
		}
		autoMergeCheck := p.AutoMergeCheckCommand
		_ = patchNormalized(&autoMergeCheck, in.AutoMergeCheckCommand, func(s string) (string, error) {
			return strings.TrimSpace(s), nil
		})
		autoMergeSource := p.AutoMergeCheckSource
		if err := patchNormalized(&autoMergeSource, in.AutoMergeCheckSource, normalizeCheckSource); err != nil {
			return err
		}
		// Checked on the final pair, so a project that uses the pull request's
		// CI cannot be switched to local-merge by a later update.
		if err := checkSourceFits(autoMergeSource, integration); err != nil {
			return err
		}
		launchTemplate := p.LaunchTemplate
		if err := patchNormalized(&launchTemplate, in.LaunchTemplate, normalizeLaunchTemplate); err != nil {
			return err
		}
		var archived any
		if p.ArchivedAt != nil {
			archived = formatTime(*p.ArchivedAt)
		}
		if in.Archived != nil {
			switch {
			case !*in.Archived:
				archived = nil
			case p.ArchivedAt == nil:
				archived = nowString()
			}
		}
		inbox := p.Inbox
		patch(&inbox, in.Inbox)
		if inbox {
			if err := checkInbox(p.Prefix, p.Inbox, repoPath != nil, archived != nil); err != nil {
				return err
			}
			if !p.Inbox {
				// Cleared first: the partial unique index never sees two.
				if _, err := tx.Exec(`UPDATE projects SET inbox = 0, updated_at = ? WHERE inbox = 1`, nowString()); err != nil {
					return fmt.Errorf("clear previous inbox: %w", err)
				}
			}
		}
		agentAutoStart := p.AgentAutoStart
		patch(&agentAutoStart, in.AgentAutoStart)
		if agentAutoStart && (in.AgentAutoStart != nil || in.RepoPath != nil) {
			ok, err := refineRepoTx(tx, p.ID, repoPath != nil)
			if err != nil {
				return err
			}
			if !ok {
				return errAgentAutoStartNeedsRepo
			}
		}
		autoStartUnblocked := p.AgentAutoStartUnblocked
		patch(&autoStartUnblocked, in.AgentAutoStartUnblocked)
		autoClose := p.AutoCloseMerged
		patch(&autoClose, in.AutoCloseMerged)
		inboxAutoMove := p.InboxAutoMove
		patch(&inboxAutoMove, in.InboxAutoMove)
		inboxAutoSort := p.InboxAutoSort
		patch(&inboxAutoSort, in.InboxAutoSort)
		if err := checkLocalMergeRunnersTx(tx, p.ID, integration); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE projects SET prefix = ?, name = ?, description = ?, archived_at = ?, repo_path = ?, refine_language = ?, refine_auto_apply = ?, refine_auto_start = ?, refine_auto_backend = ?, refine_instructions = ?, refine_analysis_enabled = ?, refine_review_to_todo = ?, merged_review_enabled = ?, agent_local_files = ?, instruction_paths = ?, integration = ?, merge_method = ?, launch_template = ?, repo_managed = ?, repo_clone_url = ?, inbox = ?, inbox_auto_move = ?, inbox_auto_sort = ?, agent_auto_start = ?, auto_merge = ?, auto_merge_check_command = ?, auto_merge_check_source = ?, agent_auto_start_unblocked = ?, auto_close_merged = ?, updated_at = ? WHERE id = ?`,
			newPrefix, name, desc, archived, repoPath, refineLang, autoApply, autoStart, autoBackend, instructions, analysisEnabled, reviewToTodo, mergedReview, string(localFilesJSON), string(instructionPathsJSON), integration, mergeMethod, launchTemplate, managed, cloneURL, inbox, inboxAutoMove, inboxAutoSort, agentAutoStart, autoMerge, autoMergeCheck, autoMergeSource, autoStartUnblocked, autoClose, nowString(), p.ID)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: project prefix %s already exists", ErrConflict, newPrefix)
			}
			return fmt.Errorf("update project: %w", err)
		}
		if in.RepoPath != nil {
			if err := s.localPathChangedTx(tx, p.ID); err != nil {
				return err
			}
		}
		if !agentAutoStart || !autoStartUnblocked {
			if _, err := tx.Exec(`DELETE FROM auto_start_releases WHERE task_id IN (SELECT id FROM tasks WHERE project_id = ?)`, p.ID); err != nil {
				return fmt.Errorf("drop auto start releases: %w", err)
			}
		}
		if in.WorkKinds != nil {
			if err := setProjectWorkKindsTx(tx, p.ID, *in.WorkKinds); err != nil {
				return err
			}
		}
		payload := map[string]any{"prefix": newPrefix}
		if newPrefix != p.Prefix {
			payload["old_prefix"] = p.Prefix
		}
		if err := appendEvent(tx, actor, "project.updated", p.ID, nil, payload); err != nil {
			return err
		}
		out, err = projectByPrefix(tx, newPrefix)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetProjectRepository records a repository milepost created (cloneURL empty) or
// cloned at path for the project. A project that already has a repo_path is
// refused with ErrConflict: Create repository is only for projects without
// one. A repository without a remote has nowhere to open pull requests, so it
// switches the project to local-merge.
func (s *Store) SetProjectRepository(ctx context.Context, actor, prefix, path, cloneURL string) (*model.Project, error) {
	if err := validateRepoPath(path); err != nil {
		return nil, err
	}
	var out *model.Project
	err := s.withRunnerTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		if p.RepoPath != nil {
			return fmt.Errorf("%w: project %s already has a repository at %s", ErrConflict, p.Prefix, *p.RepoPath)
		}
		if p.Inbox {
			return errInboxRepo(p.Prefix)
		}
		integration := p.Integration
		if cloneURL == "" {
			integration = model.IntegrationLocalMerge
		}
		if _, err := tx.Exec(`UPDATE projects SET repo_path = ?, repo_managed = 1, repo_clone_url = ?, integration = ?, updated_at = ? WHERE id = ?`,
			path, cloneURL, integration, nowString(), p.ID); err != nil {
			return fmt.Errorf("set project repository: %w", err)
		}
		if err := checkLocalMergeRunnersTx(tx, p.ID, integration); err != nil {
			return err
		}
		if err := s.localPathChangedTx(tx, p.ID); err != nil {
			return err
		}
		if err := appendEvent(tx, actor, "project.updated", p.ID, nil, map[string]any{"prefix": p.Prefix}); err != nil {
			return err
		}
		out, err = projectByPrefix(tx, p.Prefix)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// --- shared mechanics for task types and statuses ---

// The helpers below take the table name (and task column) as package
// constants, never caller input, so concatenating them into SQL is safe.

// listByRank lists the rows of table for the project with prefix in rank order.
func listByRank[T any](ctx context.Context, s *Store, table, cols, prefix string, scan func(rowScanner) (*T, error)) ([]T, error) {
	out := []T{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT `+cols+` FROM `+table+` WHERE project_id = ? ORDER BY rank`, p.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			v, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, *v)
		}
		return rows.Err()
	})
	return out, err
}

// prepareCreate resolves the project, checks the name is free, picks the
// appended rank and clears the project's default when the new row takes it.
func prepareCreate(tx *sql.Tx, table, prefix, name string, isDefault bool) (projectID, rnk string, err error) {
	p, err := projectByPrefix(tx, prefix)
	if err != nil {
		return "", "", err
	}
	if err := ensureNameFree(tx, table, p.ID, "", name); err != nil {
		return "", "", err
	}
	if rnk, err = nextRank(tx, table, p.ID); err != nil {
		return "", "", err
	}
	if isDefault {
		if _, err := tx.Exec(`UPDATE `+table+` SET is_default = 0 WHERE project_id = ?`, p.ID); err != nil {
			return "", "", err
		}
	}
	return p.ID, rnk, nil
}

// applyRename renames and moves the default flag for a row of table. A nil
// name or isDefault leaves that attribute alone. Unsetting the current
// default is ErrInvalid because exactly one default must exist.
func applyRename(tx *sql.Tx, table, id, projectID, curName string, curDefault bool, name *string, isDefault *bool) error {
	if isDefault != nil && !*isDefault && curDefault {
		return fmt.Errorf("%w: choose another default instead of unsetting %s", ErrInvalid, curName)
	}
	if name != nil {
		n := strings.TrimSpace(*name)
		if err := ensureNameFree(tx, table, projectID, id, n); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE `+table+` SET name = ?, updated_at = ? WHERE id = ?`, n, nowString(), id); err != nil {
			return err
		}
	}
	if isDefault != nil && *isDefault && !curDefault {
		now := nowString()
		if _, err := tx.Exec(`UPDATE `+table+` SET is_default = 0, updated_at = ? WHERE project_id = ? AND is_default = 1`, now, projectID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE `+table+` SET is_default = 1, updated_at = ? WHERE id = ?`, now, id); err != nil {
			return err
		}
	}
	return nil
}

// deleteChecked deletes a row of table. The default row cannot be deleted.
// Tasks referencing it (taskCol) move to replaceWith, which must be another
// row of the same project (lookup returns the project and name of a row ID,
// or ErrNotFound); without replaceWith, referenced rows yield ErrConflict.
// Each moved task gets a field activity row (old name to new name) by actor
// and a task.updated event, as if the task had been edited.
func deleteChecked(tx *sql.Tx, actor, table, taskCol, field, id, projectID, name string, isDefault bool, replaceWith *string, lookup func(id string) (projectID, name string, err error)) error {
	if isDefault {
		return fmt.Errorf("%w: cannot delete the default %s", ErrConflict, name)
	}
	var replName string
	if replaceWith != nil {
		if *replaceWith == id {
			return fmt.Errorf("%w: replace_with must differ from the deleted row", ErrInvalid)
		}
		pid, rn, err := lookup(*replaceWith)
		if errors.Is(err, ErrNotFound) {
			return fmt.Errorf("%w: replace_with %s does not exist", ErrInvalid, *replaceWith)
		}
		if err != nil {
			return err
		}
		if pid != projectID {
			return fmt.Errorf("%w: replace_with belongs to another project", ErrInvalid)
		}
		replName = rn
	}
	moved, err := tasksReferencing(tx, taskCol, id)
	if err != nil {
		return err
	}
	if len(moved) > 0 {
		if replaceWith == nil {
			return fmt.Errorf("%w: %s is used by %d task(s), pass replace_with", ErrConflict, name, len(moved))
		}
		for _, t := range moved {
			if err := appendActivity(tx, t.id, actor, field, &name, &replName); err != nil {
				return err
			}
			if err := appendEvent(tx, actor, "task.updated", projectID, &t.id,
				map[string]any{"display_id": t.displayID, "fields": []string{field}}); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE tasks SET `+taskCol+` = ?, updated_at = ? WHERE `+taskCol+` = ?`, *replaceWith, nowString(), id); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`DELETE FROM `+table+` WHERE id = ?`, id)
	return err
}

type taskRef struct{ id, displayID string }

// tasksReferencing lists the tasks whose taskCol equals id.
func tasksReferencing(tx *sql.Tx, taskCol, id string) ([]taskRef, error) {
	rows, err := tx.Query(`SELECT t.id, p.prefix, t.number FROM tasks t JOIN projects p ON p.id = t.project_id
		WHERE t.`+taskCol+` = ? ORDER BY t.number`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []taskRef
	for rows.Next() {
		var r taskRef
		var prefix string
		var number int64
		if err := rows.Scan(&r.id, &prefix, &number); err != nil {
			return nil, err
		}
		r.displayID = model.DisplayID{Prefix: prefix, Number: number}.String()
		out = append(out, r)
	}
	return out, rows.Err()
}

// namedEvent writes an event about a project-level row (milestone, task type,
// status) whose payload is its id and name.
func namedEvent(tx *sql.Tx, actor, eventType, projectID, id, name string) error {
	return appendEvent(tx, actor, eventType, projectID, nil, map[string]any{"id": id, "name": name})
}

// ensureNameFree returns ErrConflict when another row of table in the project
// already uses name (case-insensitive).
func ensureNameFree(tx *sql.Tx, table, projectID, selfID, name string) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE project_id = ? AND lower(name) = lower(?) AND id <> ?`,
		projectID, name, selfID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: name %q already exists", ErrConflict, name)
	}
	return nil
}

// --- task types ---

func typeByID(tx *sql.Tx, id string) (*model.TaskType, error) {
	t, err := scanType(tx.QueryRow(`SELECT `+typeCols+` FROM task_types WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "task type "+id)
	}
	return t, nil
}

// ListTaskTypes lists a project's task types in rank order.
func (s *Store) ListTaskTypes(ctx context.Context, prefix string) ([]model.TaskType, error) {
	return listByRank(ctx, s, "task_types", typeCols, prefix, scanType)
}

// CreateTaskType appends a task type to a project.
func (s *Store) CreateTaskType(ctx context.Context, actor, prefix string, in model.CreateTypeInput) (*model.TaskType, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: type name is required", ErrInvalid)
	}
	var out *model.TaskType
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		pid, r, err := prepareCreate(tx, "task_types", prefix, name, in.IsDefault)
		if err != nil {
			return err
		}
		now := nowString()
		id := ulid.Make().String()
		if _, err := tx.Exec(
			`INSERT INTO task_types (id, project_id, name, rank, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, pid, name, r, in.IsDefault, now, now); err != nil {
			return fmt.Errorf("insert type: %w", err)
		}
		if out, err = typeByID(tx, id); err != nil {
			return err
		}
		return namedEvent(tx, actor, "task_type.created", out.ProjectID, out.ID, out.Name)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateTaskType renames a type or makes it the project default.
func (s *Store) UpdateTaskType(ctx context.Context, actor, id string, in model.UpdateTypeInput) (*model.TaskType, error) {
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return nil, fmt.Errorf("%w: type name is required", ErrInvalid)
	}
	var out *model.TaskType
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := typeByID(tx, id)
		if err != nil {
			return err
		}
		if err := applyRename(tx, "task_types", id, t.ProjectID, t.Name, t.IsDefault, in.Name, in.IsDefault); err != nil {
			return err
		}
		if out, err = typeByID(tx, id); err != nil {
			return err
		}
		if out.Name == t.Name && out.IsDefault == t.IsDefault {
			return nil
		}
		return namedEvent(tx, actor, "task_type.updated", out.ProjectID, out.ID, out.Name)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteTaskType removes a type. Tasks using it are moved to replaceWith, or
// the delete is rejected when replaceWith is nil.
func (s *Store) DeleteTaskType(ctx context.Context, actor, id string, replaceWith *string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := typeByID(tx, id)
		if err != nil {
			return err
		}
		err = deleteChecked(tx, actor, "task_types", "type_id", "type", id, t.ProjectID, t.Name, t.IsDefault, replaceWith,
			func(rid string) (string, string, error) {
				r, err := typeByID(tx, rid)
				if err != nil {
					return "", "", err
				}
				return r.ProjectID, r.Name, nil
			})
		if err != nil {
			return err
		}
		return namedEvent(tx, actor, "task_type.deleted", t.ProjectID, t.ID, t.Name)
	})
}

// --- statuses ---

func statusByID(tx *sql.Tx, id string) (*model.Status, error) {
	st, err := scanStatus(tx.QueryRow(`SELECT `+statusCols+` FROM statuses WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "status "+id)
	}
	return st, nil
}

// ListStatuses lists a project's statuses in rank order.
func (s *Store) ListStatuses(ctx context.Context, prefix string) ([]model.Status, error) {
	return listByRank(ctx, s, "statuses", statusCols, prefix, scanStatus)
}

// CreateStatus appends a status to a project.
func (s *Store) CreateStatus(ctx context.Context, actor, prefix string, in model.CreateStatusInput) (*model.Status, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: status name is required", ErrInvalid)
	}
	cat, err := model.ParseCategory(string(in.Category))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var out *model.Status
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		pid, r, err := prepareCreate(tx, "statuses", prefix, name, in.IsDefault)
		if err != nil {
			return err
		}
		now := nowString()
		id := ulid.Make().String()
		if _, err := tx.Exec(
			`INSERT INTO statuses (id, project_id, name, category, rank, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			id, pid, name, string(cat), r, in.IsDefault, now, now); err != nil {
			return fmt.Errorf("insert status: %w", err)
		}
		if out, err = statusByID(tx, id); err != nil {
			return err
		}
		return namedEvent(tx, actor, "status.created", out.ProjectID, out.ID, out.Name)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateStatus renames a status, changes its category or makes it the default.
func (s *Store) UpdateStatus(ctx context.Context, actor, id string, in model.UpdateStatusInput) (*model.Status, error) {
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return nil, fmt.Errorf("%w: status name is required", ErrInvalid)
	}
	if in.Category != nil {
		if _, err := model.ParseCategory(string(*in.Category)); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	var out *model.Status
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		st, err := statusByID(tx, id)
		if err != nil {
			return err
		}
		if in.Category != nil && *in.Category != st.Category {
			if err := ensureCategoryRemains(tx, st); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE statuses SET category = ?, updated_at = ? WHERE id = ?`, string(*in.Category), nowString(), id); err != nil {
				return err
			}
			if in.Category.IsFinished() != st.Category.IsFinished() {
				if err := syncCompletedAt(tx, id, in.Category.IsFinished()); err != nil {
					return err
				}
			}
		}
		if err := applyRename(tx, "statuses", id, st.ProjectID, st.Name, st.IsDefault, in.Name, in.IsDefault); err != nil {
			return err
		}
		if out, err = statusByID(tx, id); err != nil {
			return err
		}
		if out.Name == st.Name && out.IsDefault == st.IsDefault && out.Category == st.Category {
			return nil
		}
		return namedEvent(tx, actor, "status.updated", out.ProjectID, out.ID, out.Name)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteStatus removes a status. Tasks using it are moved to replaceWith, or
// the delete is rejected when replaceWith is nil.
func (s *Store) DeleteStatus(ctx context.Context, actor, id string, replaceWith *string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		st, err := statusByID(tx, id)
		if err != nil {
			return err
		}
		if err := ensureCategoryRemains(tx, st); err != nil {
			return err
		}
		err = deleteChecked(tx, actor, "statuses", "status_id", "status", id, st.ProjectID, st.Name, st.IsDefault, replaceWith,
			func(rid string) (string, string, error) {
				r, err := statusByID(tx, rid)
				if err != nil {
					return "", "", err
				}
				return r.ProjectID, r.Name, nil
			})
		if err != nil {
			return err
		}
		if replaceWith != nil {
			// Reassigned tasks must match the replacement's category: completed_at
			// is set when it is finished and cleared when it is not.
			repl, err := statusByID(tx, *replaceWith)
			if err != nil {
				return err
			}
			if err := syncCompletedAt(tx, repl.ID, repl.Category.IsFinished()); err != nil {
				return err
			}
		}
		return namedEvent(tx, actor, "status.deleted", st.ProjectID, st.ID, st.Name)
	})
}

// syncCompletedAt makes completed_at of every task in the status agree with
// its category: set to now where finished and unset, cleared where unfinished.
func syncCompletedAt(tx *sql.Tx, statusID string, finished bool) error {
	var err error
	if finished {
		_, err = tx.Exec(`UPDATE tasks SET completed_at = ? WHERE status_id = ? AND completed_at IS NULL`, nowString(), statusID)
	} else {
		_, err = tx.Exec(`UPDATE tasks SET completed_at = NULL WHERE status_id = ? AND completed_at IS NOT NULL`, statusID)
	}
	return err
}

// ensureCategoryRemains rejects removing st's category from its project when
// st is the last status that is done or canceled.
func ensureCategoryRemains(tx *sql.Tx, st *model.Status) error {
	if st.Category != model.CategoryDone && st.Category != model.CategoryCanceled {
		return nil
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM statuses WHERE project_id = ? AND category = ? AND id <> ?`,
		st.ProjectID, string(st.Category), st.ID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: project needs at least one %s status", ErrConflict, st.Category)
	}
	return nil
}
