package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
)

type refinementOutput struct{ Body *model.Refinement }
type refineStatusInput struct {
	Project string `query:"project" doc:"Project prefix. With it, available and backends say whether a refine of this project can start (it may wait for a runner that is offline). Without it, whether the refine models in Preferences can be checked now"`
}
type refineStatusOutput struct{ Body *model.RefineStatus }

type startRefinementInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	// Body is optional. Without it the run uses the server's default backend.
	Body *startRefinementBody
}

type startRefinementBody struct {
	Backend string `json:"backend,omitempty" required:"false" enum:"claude,codex" doc:"CLI that runs the refinement; omitted uses the server default (refine.backend)"`
}

type applyRefinementInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	RID   string `path:"rid" doc:"Refinement ID"`
}

// errRefineNotConfigured is returned when the server was built without a
// refine manager (tests and the OpenAPI generator).
func errRefineNotConfigured() error {
	return huma.Error503ServiceUnavailable("refine is not configured")
}

// mapRefineErr maps ErrUnavailable to 503 with its reason, and everything else
// through mapErr.
func mapRefineErr(err error) error {
	if errors.Is(err, refine.ErrUnavailable) {
		return huma.Error503ServiceUnavailable(err.Error())
	}
	return mapErr(err)
}

func (s *server) registerRefine(api huma.API) {
	tags := []string{"refine"}
	huma.Register(api, huma.Operation{OperationID: "start-refinement", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/refinements", Summary: "Start refining a task with claude or codex", Tags: tags,
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *startRefinementInput) (*refinementOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			backend := ""
			if in.Body != nil {
				backend = in.Body.Backend
			}
			r, err := s.refine.StartOn(ctx, actorFrom(in.Actor), id, backend)
			if err != nil {
				return nil, mapRefineErr(err)
			}
			return &refinementOutput{Body: r}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "apply-refinement", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/refinements/{rid}/apply", Summary: "Apply a refine proposal to the task", Tags: tags},
		func(ctx context.Context, in *applyRefinementInput) (*taskOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			t, err := s.st.ApplyRefinement(ctx, actorFrom(in.Actor), id, in.RID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &taskOutput{Body: t}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "dismiss-refinement", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/refinements/{rid}/dismiss", Summary: "Dismiss a refine proposal without applying it", Tags: tags},
		func(ctx context.Context, in *applyRefinementInput) (*taskOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			t, err := s.st.DismissRefinement(ctx, actorFrom(in.Actor), id, in.RID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &taskOutput{Body: t}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "review-refinement", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/refinements/{rid}/review", Summary: "Mark an auto-applied refine proposal reviewed", Tags: tags},
		func(ctx context.Context, in *applyRefinementInput) (*taskOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			t, err := s.st.ReviewRefinement(ctx, actorFrom(in.Actor), id, in.RID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &taskOutput{Body: t}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "stop-refinement", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/refinements/{rid}/stop", Summary: "Stop a running refinement", Tags: tags,
		Description: "Cancels the run, whether its process runs or it waits for a free slot, and returns the " +
			"refinement once it recorded the end: failed with error_kind cancelled. 409 when it is not running."},
		func(ctx context.Context, in *applyRefinementInput) (*refinementOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			r, err := s.refine.Stop(ctx, id, in.RID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &refinementOutput{Body: r}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "get-refine-status", Method: http.MethodGet,
		Path: "/api/v1/refine/status", Summary: "Report whether refine is available and what is running", Tags: tags},
		func(ctx context.Context, in *refineStatusInput) (*refineStatusOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			st, err := s.refine.StatusOf(ctx, in.Project)
			if err != nil {
				return nil, mapErr(err)
			}
			return &refineStatusOutput{Body: st}, nil
		})
}
