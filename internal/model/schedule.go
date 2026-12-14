package model

import (
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// ScheduleActor is the actor of the tasks a schedule creates.
const ScheduleActor = "milepost-schedule"

// Schedule is a cron expression that creates a task from a template task.
// It is the stored row, used in snapshots.
type Schedule struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	// TemplateTaskID is the task whose title, body, type, priority, milestone
	// and labels every generated task copies.
	TemplateTaskID string `json:"template_task_id"`
	// Cron is five fields: minute, hour, day of month, month, day of week.
	Cron string `json:"cron"`
	// StatusID is the status of generated tasks; null means the project default.
	StatusID   *string `json:"status_id"`
	Enabled    bool    `json:"enabled"`
	SkipIfOpen bool    `json:"skip_if_open"`
	// HandledUntil is the last slot already dealt with.
	HandledUntil time.Time `json:"handled_until"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ScheduleRun records a task a schedule created for a slot.
type ScheduleRun struct {
	TaskID     string    `json:"task_id"`
	ScheduleID string    `json:"schedule_id"`
	SlotAt     time.Time `json:"slot_at"`
	CreatedAt  time.Time `json:"created_at"`
}

// ScheduleTemplateRef names the template task of a schedule.
type ScheduleTemplateRef struct {
	ID        string `json:"id"`
	DisplayID string `json:"display_id"`
	Title     string `json:"title"`
}

// ScheduleLastTask is the task a schedule created most recently.
type ScheduleLastTask struct {
	ID             string    `json:"id"`
	DisplayID      string    `json:"display_id"`
	Title          string    `json:"title"`
	StatusCategory Category  `json:"status_category"`
	SlotAt         time.Time `json:"slot_at"`
}

// ScheduleSummary is a schedule with its template, next slots and last task,
// for list and write responses.
type ScheduleSummary struct {
	ID       string              `json:"id"`
	Template ScheduleTemplateRef `json:"template"`
	Cron     string              `json:"cron"`
	// Status is the name of the status of generated tasks; null means the
	// project default.
	Status     *string `json:"status"`
	Enabled    bool    `json:"enabled"`
	SkipIfOpen bool    `json:"skip_if_open"`
	// NextRuns are the next three slots, empty while the schedule is disabled.
	NextRuns []time.Time `json:"next_runs"`
	// LastTask is the task of the latest slot that created one, or null.
	LastTask  *ScheduleLastTask `json:"last_task"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// CreateScheduleInput is the request body for creating a schedule. Title and
// Body fill the template task, in which {date} stands for the slot's date.
type CreateScheduleInput struct {
	Title string  `json:"title"`
	Body  *string `json:"body,omitempty" required:"false"`
	// Cron is five fields: minute, hour, day of month, month, day of week.
	Cron string `json:"cron"`
	// Status is the status name of generated tasks; omit it for the project default.
	Status     *string `json:"status,omitempty" required:"false"`
	Enabled    *bool   `json:"enabled,omitempty" required:"false"`
	SkipIfOpen *bool   `json:"skip_if_open,omitempty" required:"false"`
}

// UpdateScheduleInput is the request body for updating a schedule. Changing
// the expression or enabling the schedule restarts it from now.
type UpdateScheduleInput struct {
	Cron   *string `json:"cron,omitempty" required:"false"`
	Status *string `json:"status,omitempty" required:"false"`
	// ClearStatus makes generated tasks use the project default status.
	ClearStatus bool  `json:"clear_status,omitempty" required:"false"`
	Enabled     *bool `json:"enabled,omitempty" required:"false"`
	SkipIfOpen  *bool `json:"skip_if_open,omitempty" required:"false"`
}

// TaskScheduleTemplate marks a task as the template of a schedule.
type TaskScheduleTemplate struct {
	ScheduleID string `json:"schedule_id"`
}

// TaskScheduleRun says which schedule created a task and for which slot.
type TaskScheduleRun struct {
	ScheduleID        string    `json:"schedule_id"`
	TemplateDisplayID string    `json:"template_display_id"`
	TemplateTitle     string    `json:"template_title"`
	SlotAt            time.Time `json:"slot_at"`
}

// TransformSchema declares last_task nullable. Huma leaves a pointer to a
// struct as a bare $ref, so the generated TypeScript would not allow the null
// the API returns.
func (ScheduleSummary) TransformSchema(r huma.Registry, s *huma.Schema) *huma.Schema {
	target := s
	if s.Ref != "" {
		target = r.SchemaFromRef(s.Ref)
	}
	if p := target.Properties["last_task"]; p != nil && p.Ref != "" {
		target.Properties["last_task"] = &huma.Schema{OneOf: []*huma.Schema{p, {Type: "null"}}}
	}
	return s
}
