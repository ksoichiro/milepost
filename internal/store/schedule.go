package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/cron"
	"github.com/ksoichiro/milepost/internal/model"
)

// scheduleTemplateCond leaves out the template tasks of schedules. A template
// is a pattern, not work: it must not show in lists, search or counts, and no
// automation may pick it up. It is written over the alias "t" of taskFrom and
// of the summary queries, so use it in a WHERE, or in the ON clause of a LEFT
// JOIN that has to keep the row on its left.
const scheduleTemplateCond = "t.id NOT IN (SELECT template_task_id FROM schedules)"

// scheduleDateToken in a template's title or body stands for the date of the
// slot a generated task is created for.
const scheduleDateToken = "{date}"

const scheduleCols = `id, project_id, template_task_id, cron, status_id, enabled, skip_if_open, handled_until, created_at, updated_at`

func scanSchedule(r rowScanner) (*model.Schedule, error) {
	var sc model.Schedule
	var statusID sql.NullString
	var enabled, skip int
	var handled, created, updated string
	if err := r.Scan(&sc.ID, &sc.ProjectID, &sc.TemplateTaskID, &sc.Cron, &statusID, &enabled, &skip, &handled, &created, &updated); err != nil {
		return nil, err
	}
	sc.StatusID = nullStr(statusID)
	sc.Enabled, sc.SkipIfOpen = enabled != 0, skip != 0
	var err error
	if sc.HandledUntil, err = parseTime(handled); err != nil {
		return nil, err
	}
	if sc.CreatedAt, sc.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &sc, nil
}

func scheduleByID(tx *sql.Tx, id string) (*model.Schedule, error) {
	sc, err := scanSchedule(tx.QueryRow(`SELECT `+scheduleCols+` FROM schedules WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "schedule "+id)
	}
	return sc, nil
}

func scanScheduleRun(r rowScanner) (*model.ScheduleRun, error) {
	var x model.ScheduleRun
	var slot, created string
	if err := r.Scan(&x.TaskID, &x.ScheduleID, &slot, &created); err != nil {
		return nil, err
	}
	var err error
	if x.SlotAt, err = parseTime(slot); err != nil {
		return nil, err
	}
	if x.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	return &x, nil
}

func parseCron(expr string) (*cron.Schedule, error) {
	c, err := cron.Parse(expr)
	if err != nil {
		return nil, fmt.Errorf("%w: cron: %v", ErrInvalid, err)
	}
	return c, nil
}

// scheduleSummary builds the list view of sc. NextRuns are computed in the
// location of now, so the caller's time zone decides what "9:00" means.
func scheduleSummary(tx *sql.Tx, sc *model.Schedule, now time.Time) (*model.ScheduleSummary, error) {
	tpl, err := taskByID(tx, sc.TemplateTaskID)
	if err != nil {
		return nil, err
	}
	out := &model.ScheduleSummary{
		ID:         sc.ID,
		Template:   model.ScheduleTemplateRef{ID: tpl.ID, DisplayID: tpl.DisplayID, Title: tpl.Title},
		Cron:       sc.Cron,
		Enabled:    sc.Enabled,
		SkipIfOpen: sc.SkipIfOpen,
		NextRuns:   []time.Time{},
		CreatedAt:  sc.CreatedAt,
		UpdatedAt:  sc.UpdatedAt,
	}
	if sc.StatusID != nil {
		var name string
		if err := tx.QueryRow(`SELECT name FROM statuses WHERE id = ?`, *sc.StatusID).Scan(&name); err != nil {
			return nil, notFoundIfNoRows(err, "status "+*sc.StatusID)
		}
		out.Status = &name
	}
	if sc.Enabled {
		if c, err := cron.Parse(sc.Cron); err == nil {
			out.NextRuns = c.NextN(now, 3)
		}
	}
	var last model.ScheduleLastTask
	var prefix, cat, slot string
	var number int64
	err = tx.QueryRow(`SELECT t.id, p.prefix, t.number, t.title, st.category, r.slot_at
		FROM schedule_runs r
		JOIN tasks t ON t.id = r.task_id
		JOIN projects p ON p.id = t.project_id
		JOIN statuses st ON st.id = t.status_id
		WHERE r.schedule_id = ?
		ORDER BY r.slot_at DESC, r.created_at DESC, r.task_id DESC LIMIT 1`, sc.ID).
		Scan(&last.ID, &prefix, &number, &last.Title, &cat, &slot)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("load last schedule task: %w", err)
	default:
		last.DisplayID = model.DisplayID{Prefix: prefix, Number: number}.String()
		last.StatusCategory = model.Category(cat)
		if last.SlotAt, err = parseTime(slot); err != nil {
			return nil, err
		}
		out.LastTask = &last
	}
	return out, nil
}

// ListSchedules lists the schedules of a project by template title.
func (s *Store) ListSchedules(ctx context.Context, prefix string, now time.Time) ([]model.ScheduleSummary, error) {
	out := []model.ScheduleSummary{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		list, err := queryAllArgs(tx, `SELECT `+aliasCols("sc", scheduleCols)+` FROM schedules sc
			JOIN tasks t ON t.id = sc.template_task_id
			WHERE sc.project_id = ? ORDER BY lower(t.title), sc.id`, scanSchedule, p.ID)
		if err != nil {
			return err
		}
		for i := range list {
			sum, err := scheduleSummary(tx, &list[i], now)
			if err != nil {
				return err
			}
			out = append(out, *sum)
		}
		return nil
	})
	return out, err
}

// queryAllArgs is queryAll with query arguments.
func queryAllArgs[T any](tx *sql.Tx, q string, scan func(rowScanner) (*T, error), args ...any) ([]T, error) {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

func scheduleEvent(tx *sql.Tx, typ, actor string, sc *model.Schedule, templateDisplayID string) error {
	return appendEvent(tx, actor, typ, sc.ProjectID, &sc.TemplateTaskID,
		map[string]any{"id": sc.ID, "template_display_id": templateDisplayID})
}

// CreateSchedule creates the template task and the schedule in one
// transaction. The schedule starts at now, so slots before it never fire.
func (s *Store) CreateSchedule(ctx context.Context, actor, prefix string, in model.CreateScheduleInput, now time.Time) (*model.ScheduleSummary, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	if _, err := parseCron(in.Cron); err != nil {
		return nil, err
	}
	var out *model.ScheduleSummary
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		if p.Inbox {
			return fmt.Errorf("%w: the inbox project cannot have schedules", ErrInvalid)
		}
		var statusID *string
		if in.Status != nil {
			st, err := resolveStatus(tx, p.ID, *in.Status)
			if err != nil {
				return err
			}
			statusID = &st.ID
		}
		tpl, err := createTaskTx(tx, actor, prefix, model.CreateTaskInput{Title: in.Title, Body: in.Body})
		if err != nil {
			return err
		}
		stamp := nowString()
		sc := &model.Schedule{ID: ulid.Make().String(), ProjectID: p.ID, TemplateTaskID: tpl.ID}
		if _, err := tx.Exec(`INSERT INTO schedules (`+scheduleCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sc.ID, p.ID, tpl.ID, strings.TrimSpace(in.Cron), statusID,
			boolOr(in.Enabled, true), boolOr(in.SkipIfOpen, false), formatTime(now), stamp, stamp); err != nil {
			return fmt.Errorf("insert schedule: %w", err)
		}
		if sc, err = scheduleByID(tx, sc.ID); err != nil {
			return err
		}
		if err := scheduleEvent(tx, "schedule.created", actor, sc, tpl.DisplayID); err != nil {
			return err
		}
		out, err = scheduleSummary(tx, sc, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// UpdateSchedule changes a schedule. A new expression or enabling a disabled
// schedule restarts it from now, so slots passed while it was off or with the
// old expression do not fire.
func (s *Store) UpdateSchedule(ctx context.Context, actor, id string, in model.UpdateScheduleInput, now time.Time) (*model.ScheduleSummary, error) {
	if in.Cron != nil {
		if _, err := parseCron(*in.Cron); err != nil {
			return nil, err
		}
	}
	if in.Status != nil && in.ClearStatus {
		return nil, fmt.Errorf("%w: status and clear_status cannot be combined", ErrInvalid)
	}
	var out *model.ScheduleSummary
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		sc, err := scheduleByID(tx, id)
		if err != nil {
			return err
		}
		expr, statusID := sc.Cron, sc.StatusID
		enabled, skip := sc.Enabled, sc.SkipIfOpen
		handled := sc.HandledUntil
		if in.Cron != nil && strings.TrimSpace(*in.Cron) != expr {
			expr = strings.TrimSpace(*in.Cron)
			handled = now
		}
		if in.Enabled != nil {
			if *in.Enabled && !enabled {
				handled = now
			}
			enabled = *in.Enabled
		}
		if in.SkipIfOpen != nil {
			skip = *in.SkipIfOpen
		}
		switch {
		case in.ClearStatus:
			statusID = nil
		case in.Status != nil:
			st, err := resolveStatus(tx, sc.ProjectID, *in.Status)
			if err != nil {
				return err
			}
			statusID = &st.ID
		}
		if _, err := tx.Exec(`UPDATE schedules SET cron = ?, status_id = ?, enabled = ?, skip_if_open = ?,
			handled_until = ?, updated_at = ? WHERE id = ?`,
			expr, statusID, enabled, skip, formatTime(handled), nowString(), id); err != nil {
			return fmt.Errorf("update schedule: %w", err)
		}
		if sc, err = scheduleByID(tx, id); err != nil {
			return err
		}
		tpl, err := taskByID(tx, sc.TemplateTaskID)
		if err != nil {
			return err
		}
		if err := scheduleEvent(tx, "schedule.updated", actor, sc, tpl.DisplayID); err != nil {
			return err
		}
		out, err = scheduleSummary(tx, sc, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteSchedule deletes the schedule together with its template task. The
// tasks it created stay, without the link to the schedule.
func (s *Store) DeleteSchedule(ctx context.Context, actor, id string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		sc, err := scheduleByID(tx, id)
		if err != nil {
			return err
		}
		tpl, err := taskByID(tx, sc.TemplateTaskID)
		if err != nil {
			return err
		}
		// The schedule row goes with the template through ON DELETE CASCADE.
		if err := deleteTaskTx(tx, actor, tpl); err != nil {
			return err
		}
		return scheduleEvent(tx, "schedule.deleted", actor, sc, tpl.DisplayID)
	})
}

// ListEnabledSchedules returns the schedules the scheduler has to look at.
func (s *Store) ListEnabledSchedules(ctx context.Context) ([]model.Schedule, error) {
	var out []model.Schedule
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = queryAll(tx, `SELECT `+aliasCols("sc", scheduleCols)+` FROM schedules sc
			JOIN projects p ON p.id = sc.project_id
			WHERE sc.enabled = 1 AND p.archived_at IS NULL ORDER BY sc.id`, scanSchedule)
		return err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []model.Schedule{}
	}
	return out, nil
}

// FireSchedule creates the task of one slot and moves handled_until to the
// slot, in one transaction. handledUntil is the value the caller read: when it
// no longer matches, or the schedule was disabled, another tick or an edit got
// there first and ErrConflict is returned so the slot is not fired twice.
// With skip_if_open and an unfinished previous task nothing is created and
// the task is nil, but the slot still counts as handled.
func (s *Store) FireSchedule(ctx context.Context, id string, slot, handledUntil time.Time) (*model.Task, error) {
	var out *model.Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		out = nil
		sc, err := scheduleByID(tx, id)
		if err != nil {
			return err
		}
		if !sc.Enabled || !sc.HandledUntil.Equal(handledUntil) {
			return fmt.Errorf("%w: schedule %s changed since it was read", ErrConflict, id)
		}
		advance := func() error {
			if _, err := tx.Exec(`UPDATE schedules SET handled_until = ?, updated_at = ? WHERE id = ?`,
				formatTime(slot), nowString(), id); err != nil {
				return fmt.Errorf("advance schedule: %w", err)
			}
			return nil
		}
		if sc.SkipIfOpen {
			var open bool
			err := tx.QueryRow(`SELECT st.category NOT IN ('done', 'canceled')
				FROM schedule_runs r JOIN tasks t ON t.id = r.task_id JOIN statuses st ON st.id = t.status_id
				WHERE r.schedule_id = ? ORDER BY r.slot_at DESC, r.created_at DESC, r.task_id DESC LIMIT 1`, id).Scan(&open)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("check last schedule task: %w", err)
			}
			if open {
				return advance()
			}
		}
		tpl, err := taskByID(tx, sc.TemplateTaskID)
		if err != nil {
			return err
		}
		date := slot.Format("2006-01-02")
		in := model.CreateTaskInput{
			Title:     strings.ReplaceAll(tpl.Title, scheduleDateToken, date),
			Type:      &tpl.TypeName,
			Milestone: tpl.MilestoneName,
			Position:  "bottom",
		}
		if tpl.Body != nil {
			b := strings.ReplaceAll(*tpl.Body, scheduleDateToken, date)
			in.Body = &b
		}
		if tpl.Priority != nil {
			pr := string(*tpl.Priority)
			in.Priority = &pr
		}
		if sc.StatusID != nil {
			var name string
			if err := tx.QueryRow(`SELECT name FROM statuses WHERE id = ?`, *sc.StatusID).Scan(&name); err != nil {
				return notFoundIfNoRows(err, "status "+*sc.StatusID)
			}
			in.Status = &name
		}
		t, err := createTaskTx(tx, model.ScheduleActor, tpl.Prefix, in)
		if err != nil {
			return err
		}
		// Copied straight from the template's rows: a new task needs no
		// "labels changed" activity for labels it was created with.
		if _, err := tx.Exec(`INSERT INTO task_labels (task_id, label_id)
			SELECT ?, label_id FROM task_labels WHERE task_id = ?`, t.ID, tpl.ID); err != nil {
			return fmt.Errorf("copy template labels: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schedule_runs (task_id, schedule_id, slot_at, created_at) VALUES (?, ?, ?, ?)`,
			t.ID, id, formatTime(slot), nowString()); err != nil {
			return fmt.Errorf("record schedule run: %w", err)
		}
		if err := advance(); err != nil {
			return err
		}
		out, err = taskWithLabels(tx, t.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// loadScheduleLinks fills the schedule fields of a task detail.
func loadScheduleLinks(tx *sql.Tx, d *model.TaskDetail) error {
	var scheduleID string
	err := tx.QueryRow(`SELECT id FROM schedules WHERE template_task_id = ?`, d.ID).Scan(&scheduleID)
	switch {
	case err == nil:
		d.ScheduleTemplate = &model.TaskScheduleTemplate{ScheduleID: scheduleID}
	case !errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("load schedule template: %w", err)
	}
	var run model.TaskScheduleRun
	var prefix, slot string
	var number int64
	err = tx.QueryRow(`SELECT r.schedule_id, p.prefix, t.number, t.title, r.slot_at
		FROM schedule_runs r
		JOIN schedules sc ON sc.id = r.schedule_id
		JOIN tasks t ON t.id = sc.template_task_id
		JOIN projects p ON p.id = t.project_id
		WHERE r.task_id = ?`, d.ID).Scan(&run.ScheduleID, &prefix, &number, &run.TemplateTitle, &slot)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("load schedule run: %w", err)
	}
	run.TemplateDisplayID = model.DisplayID{Prefix: prefix, Number: number}.String()
	if run.SlotAt, err = parseTime(slot); err != nil {
		return err
	}
	d.ScheduleRun = &run
	return nil
}
