package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type createMilestoneInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Body   model.CreateMilestoneInput
}

type updateMilestoneInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
	Body  model.UpdateMilestoneInput
}

type deleteMilestoneInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
}

type moveMilestoneInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
	Body  model.MoveInput
}

type milestoneOutput struct{ Body *model.Milestone }
type milestonesOutput struct{ Body []model.MilestoneSummary }

func (s *server) registerMilestones(api huma.API) {
	tags := []string{"milestones"}
	huma.Register(api, huma.Operation{OperationID: "list-milestones", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/milestones", Summary: "List milestones", Tags: tags},
		func(ctx context.Context, in *prefixInput) (*milestonesOutput, error) {
			ms, err := s.st.ListMilestoneSummaries(ctx, upper(in.Prefix))
			if err != nil {
				return nil, mapErr(err)
			}
			if ms == nil {
				ms = []model.MilestoneSummary{}
			}
			return &milestonesOutput{Body: ms}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "get-milestone", Method: http.MethodGet,
		Path: "/api/v1/milestones/{id}", Summary: "Get a milestone", Tags: tags},
		func(ctx context.Context, in *deleteMilestoneInput) (*milestoneOutput, error) {
			m, err := s.st.GetMilestone(ctx, in.ID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &milestoneOutput{Body: m}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "create-milestone", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/milestones", Summary: "Create a milestone", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createMilestoneInput) (*milestoneOutput, error) {
			m, err := s.st.CreateMilestone(ctx, actorFrom(in.Actor), upper(in.Prefix), in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &milestoneOutput{Body: m}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-milestone", Method: http.MethodPatch,
		Path: "/api/v1/milestones/{id}", Summary: "Update a milestone", Tags: tags},
		func(ctx context.Context, in *updateMilestoneInput) (*milestoneOutput, error) {
			m, err := s.st.UpdateMilestone(ctx, actorFrom(in.Actor), in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &milestoneOutput{Body: m}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "delete-milestone", Method: http.MethodDelete,
		Path: "/api/v1/milestones/{id}", Summary: "Delete a milestone", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *deleteMilestoneInput) (*noContent, error) {
			if err := s.st.DeleteMilestone(ctx, actorFrom(in.Actor), in.ID); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "move-milestone", Method: http.MethodPost,
		Path: "/api/v1/milestones/{id}/move", Summary: "Reposition a milestone", Tags: tags},
		func(ctx context.Context, in *moveMilestoneInput) (*milestoneOutput, error) {
			m, err := s.st.MoveMilestone(ctx, actorFrom(in.Actor), in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &milestoneOutput{Body: m}, nil
		})
}
