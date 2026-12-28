package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost/internal/mcpoauth"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/store"
)

// NewScopedServer deliberately registers no unscoped tool or resource. repos
// reads the origin of the granted projects' checkouts.
func NewScopedServer(version string, repos runner.RepoReader) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "milepost", Version: version}, nil)
	addScoped(s, "list_projects", "List granted Milepost projects. repo_url is the project's GitHub repository, empty when unknown.", func(ctx context.Context, t *store.MCPTasks, _ struct{}) ([]store.MCPProject, error) {
		return t.Projects(ctx, repos.OriginURL)
	})
	type listInput struct {
		Project string `json:"project,omitempty" jsonschema:"Project prefix; omit to search all granted projects"`
		Query   string `json:"query,omitempty" jsonschema:"Literal substring of title or body"`
		Limit   int    `json:"limit,omitempty" jsonschema:"Maximum results (default 50, maximum 100)"`
		Offset  int    `json:"offset,omitempty" jsonschema:"Zero-based pagination offset"`
	}
	addScoped(s, "list_tasks", "List or search tasks in granted projects.", func(ctx context.Context, t *store.MCPTasks, in listInput) ([]store.MCPTask, error) {
		return t.List(ctx, in.Project, in.Query, in.Limit, in.Offset)
	})
	type getInput struct {
		ID string `json:"id" jsonschema:"Task display ID, for example MOD-42"`
	}
	addScoped(s, "get_task", "Read a granted task and its comments.", func(ctx context.Context, t *store.MCPTasks, in getInput) (*store.MCPTaskDetail, error) {
		return t.Get(ctx, in.ID)
	})
	type createInput struct {
		Project string  `json:"project"`
		Title   string  `json:"title"`
		Body    string  `json:"body,omitempty"`
		Status  *string `json:"status,omitempty"`
	}
	addScoped(s, "create_task", "Create a task in a granted project (requires write).", func(ctx context.Context, t *store.MCPTasks, in createInput) (*store.MCPTask, error) {
		return t.Create(ctx, in.Project, in.Title, in.Body, in.Status)
	})
	type updateInput struct {
		ID     string  `json:"id"`
		Title  *string `json:"title,omitempty"`
		Body   *string `json:"body,omitempty"`
		Status *string `json:"status,omitempty"`
	}
	addScoped(s, "update_task", "Update the title, body or status of a granted task (requires write).", func(ctx context.Context, t *store.MCPTasks, in updateInput) (*store.MCPTask, error) {
		return t.Update(ctx, in.ID, in.Title, in.Body, in.Status)
	})
	type commentInput struct {
		ID   string `json:"id"`
		Body string `json:"body"`
	}
	addScoped(s, "add_comment", "Add a comment to a granted task (requires write).", func(ctx context.Context, t *store.MCPTasks, in commentInput) (*store.MCPComment, error) {
		return t.Comment(ctx, in.ID, in.Body)
	})

	addScoped(s, "get_usage_docs", "Read the available operations for remote OAuth grants.", func(_ context.Context, _ *store.MCPTasks, _ struct{}) (map[string]string, error) {
		return map[string]string{"usage": "Use list_projects, list_tasks or search_tasks to find a task, then get_task. The prefix of a task ID (MOD in MOD-42) names its project, and that project's repo_url in list_projects is the GitHub repository to work in; it grants no access to GitHub. A write-enabled grant can create or update tasks, edit its own comments, reorder tasks, link or unlink allowed tasks, and record pull requests and branches. No delete, project management, or agent operation is available."}, nil
	})
	addScoped(s, "search_tasks", "Search granted tasks by title, body or comment text.", func(ctx context.Context, t *store.MCPTasks, in listInput) ([]store.MCPTask, error) {
		return t.List(ctx, in.Project, in.Query, in.Limit, in.Offset)
	})
	type projectInput struct {
		Project string `json:"project"`
	}
	for _, kind := range []string{"milestones", "labels", "statuses", "task_types"} {
		addScoped(s, "list_"+kind, "List "+kind+" in a granted project.", func(ctx context.Context, t *store.MCPTasks, in projectInput) ([]string, error) {
			return t.Names(ctx, in.Project, kind)
		})
	}
	type editInput struct {
		CommentID string `json:"comment_id"`
		Body      string `json:"body"`
	}
	addScoped(s, "update_comment", "Edit a comment made by this OAuth client (requires write).", func(ctx context.Context, t *store.MCPTasks, in editInput) (*store.MCPComment, error) {
		return t.Edit(ctx, in.CommentID, in.Body)
	})
	type moveInput struct {
		ID       string  `json:"id"`
		After    *string `json:"after,omitempty"`
		Before   *string `json:"before,omitempty"`
		Position *string `json:"position,omitempty"`
	}
	addScoped(s, "move_task", "Reorder a task within its project (requires write).", func(ctx context.Context, t *store.MCPTasks, in moveInput) (*store.MCPTask, error) {
		return t.Move(ctx, in.ID, model.MoveInput{After: in.After, Before: in.Before, Position: in.Position})
	})
	type relationInput struct {
		A    string `json:"a"`
		B    string `json:"b"`
		Kind string `json:"kind"`
	}
	for _, name := range []string{"link_tasks", "unlink_tasks"} {
		addScoped(s, name, "Change a relationship between two granted tasks (requires write).", func(ctx context.Context, t *store.MCPTasks, in relationInput) (map[string]bool, error) {
			err := t.Link(ctx, in.A, in.B, in.Kind, name == "unlink_tasks")
			return map[string]bool{"ok": err == nil}, err
		})
	}
	type prInput struct {
		ID     string `json:"id"`
		URL    string `json:"url"`
		Branch string `json:"branch,omitempty"`
	}
	addScoped(s, "link_pull_request", "Record a GitHub pull request on a granted task (requires write).", func(ctx context.Context, t *store.MCPTasks, in prInput) (map[string]bool, error) {
		created, err := t.RecordPR(ctx, in.ID, in.URL, in.Branch)
		return map[string]bool{"created": created}, err
	})
	type branchInput struct {
		ID     string `json:"id"`
		Branch string `json:"branch"`
		Head   string `json:"head_sha,omitempty"`
	}
	addScoped(s, "record_branch", "Record a Git branch on a granted task (requires write).", func(ctx context.Context, t *store.MCPTasks, in branchInput) (map[string]bool, error) {
		created, err := t.RecordBranch(ctx, in.ID, in.Branch, in.Head)
		return map[string]bool{"created": created}, err
	})
	return s
}

func addScoped[In, Out any](s *mcp.Server, name, desc string, f func(context.Context, *store.MCPTasks, In) (Out, error)) {
	readOnly := strings.HasPrefix(name, "list_") || name == "get_task" || name == "get_usage_docs" || name == "search_tasks"
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: desc, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly}}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		t := mcpoauth.ScopedTasks(ctx)
		if t == nil {
			return nil, nil, store.ErrForbidden
		}
		value, err := f(ctx, t, in)
		if err != nil {
			msg := "Milepost operation failed."
			switch {
			case errors.Is(err, store.ErrNotFound):
				msg = "Task or project not found in this grant."
			case errors.Is(err, store.ErrForbidden):
				msg = "The grant does not permit this operation."
			case errors.Is(err, store.ErrInvalid), errors.Is(err, store.ErrConflict):
				msg = err.Error()
			}
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}, nil, nil
		}
		b, err := json.Marshal(value)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
	})
}
