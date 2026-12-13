package server

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/cron"
	"github.com/ksoichiro/milepost/internal/model"
)

type createScheduleInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Body   model.CreateScheduleInput
}

type updateScheduleInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
	Body  model.UpdateScheduleInput
}

type deleteScheduleInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
}

type cronPreviewInput struct {
	Expr string `query:"expr" doc:"Five-field cron expression: minute, hour, day of month, month, day of week"`
}

type scheduleOutput struct{ Body *model.ScheduleSummary }
type schedulesOutput struct{ Body []model.ScheduleSummary }

type cronPreviewOutput struct {
	Body struct {
		Next []time.Time `json:"next" doc:"The next five slots in the server's local time zone"`
	}
}

// cronPreviewCount is how many upcoming slots the editor shows.
const cronPreviewCount = 5

func (s *server) registerSchedules(api huma.API) {
	tags := []string{"schedules"}
	huma.Register(api, huma.Operation{OperationID: "list-schedules", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/schedules", Summary: "List schedules", Tags: tags},
		func(ctx context.Context, in *prefixInput) (*schedulesOutput, error) {
			ls, err := s.st.ListSchedules(ctx, upper(in.Prefix), time.Now())
			if err != nil {
				return nil, mapErr(err)
			}
			return &schedulesOutput{Body: ls}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "create-schedule", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/schedules", Summary: "Create a schedule and its template task", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createScheduleInput) (*scheduleOutput, error) {
			sc, err := s.st.CreateSchedule(ctx, actorFrom(in.Actor), upper(in.Prefix), in.Body, time.Now())
			if err != nil {
				return nil, mapErr(err)
			}
			return &scheduleOutput{Body: sc}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-schedule", Method: http.MethodPatch,
		Path: "/api/v1/schedules/{id}", Summary: "Update a schedule", Tags: tags},
		func(ctx context.Context, in *updateScheduleInput) (*scheduleOutput, error) {
			sc, err := s.st.UpdateSchedule(ctx, actorFrom(in.Actor), in.ID, in.Body, time.Now())
			if err != nil {
				return nil, mapErr(err)
			}
			return &scheduleOutput{Body: sc}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "delete-schedule", Method: http.MethodDelete,
		Path: "/api/v1/schedules/{id}", Summary: "Delete a schedule; its template task and generated tasks stay", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *deleteScheduleInput) (*noContent, error) {
			if err := s.st.DeleteSchedule(ctx, actorFrom(in.Actor), in.ID); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "preview-cron", Method: http.MethodGet,
		Path: "/api/v1/cron/preview", Summary: "Preview the next slots of a cron expression", Tags: tags},
		func(_ context.Context, in *cronPreviewInput) (*cronPreviewOutput, error) {
			cs, err := cron.Parse(in.Expr)
			if err != nil {
				return nil, huma.Error422UnprocessableEntity(err.Error())
			}
			out := &cronPreviewOutput{}
			out.Body.Next = cs.NextN(time.Now(), cronPreviewCount)
			return out, nil
		})
}
