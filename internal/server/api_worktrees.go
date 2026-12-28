package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type worktreesOutput struct{ Body *model.DiskReport }

type worktreePathInput struct {
	Body struct {
		Path     string `json:"path" minLength:"1" doc:"The worktree path, as GET /api/v1/worktrees lists it"`
		RunnerID string `json:"runner_id,omitempty" required:"false" doc:"The machine it is on, as GET /api/v1/worktrees lists it; the server's own when left out"`
	}
}

type cleanWorktreeOutput struct {
	Body struct {
		FreedBytes int64 `json:"freed_bytes"`
	}
}

func (s *server) registerWorktrees(api huma.API) {
	tags := []string{"worktrees"}

	huma.Register(api, huma.Operation{OperationID: "list-worktrees", Method: http.MethodGet,
		Path: "/api/v1/worktrees", Summary: "List the worktrees of every project by size", Tags: tags,
		Errors: []int{http.StatusServiceUnavailable},
		Description: "Every linked worktree git lists for the repositories of the projects, plus directories under the " +
			"worktree root that git does not list, largest first, with the free space of the volume. It reads the " +
			"disk, so it can take a few seconds. The Remote Runners that projects have a checkout on are asked too. " +
			"One that is offline is listed under runners with the reason."},
		func(ctx context.Context, _ *struct{}) (*worktreesOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			r, err := m.WorktreeDisk(ctx)
			if err != nil {
				return nil, mapErr(err)
			}
			return &worktreesOutput{Body: r}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "clean-worktree", Method: http.MethodPost,
		Path: "/api/v1/worktrees/clean", Summary: "Delete the ignored files of a worktree", Tags: tags,
		Errors: []int{http.StatusNotFound, http.StatusConflict, http.StatusServiceUnavailable},
		Description: "Removes the files git ignores (caches, build output) and keeps the worktree, its branch and every " +
			"other file. The idle session that owns the worktree is stopped first. Answers 409 while its agent works."},
		func(ctx context.Context, in *worktreePathInput) (*cleanWorktreeOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			freed, err := m.CleanWorktreeNow(ctx, in.Body.RunnerID, in.Body.Path)
			if err != nil {
				return nil, mapAgentErr(err)
			}
			out := &cleanWorktreeOutput{}
			out.Body.FreedBytes = freed
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "remove-worktree", Method: http.MethodPost,
		Path: "/api/v1/worktrees/remove", Summary: "Remove a worktree that no agent session owns", Tags: tags,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound, http.StatusConflict, http.StatusServiceUnavailable},
		Description: "Removes a worktree without uncommitted changes (its branch stays), or an empty directory that git " +
			"does not list. Answers 409 for a worktree with changes and for one a session owns: finish its task instead."},
		func(ctx context.Context, in *worktreePathInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.RemoveWorktreeNow(ctx, in.Body.RunnerID, in.Body.Path); err != nil {
				return nil, mapAgentErr(err)
			}
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "stop-agent-session", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/stop", Summary: "Stop the agent's host and keep the worktree", Tags: []string{"agent-sessions"},
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusConflict, http.StatusServiceUnavailable},
		Description: "Ends the host of an idle session. The session is stopped afterwards and Continue resumes it. " +
			"A start that still waits for a Remote Runner is canceled instead: the session is removed and the task gets its earlier status back. " +
			"Answers 409 unless the session is idle."},
		func(ctx context.Context, in *agentSessionInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.StopHost(ctx, in.SID); err != nil {
				return nil, mapAgentErr(err)
			}
			return &noContent{}, nil
		})
}
