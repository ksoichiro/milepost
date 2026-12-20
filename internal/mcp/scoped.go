package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost/internal/mcpoauth"
	"github.com/ksoichiro/milepost/internal/store"
)

// NewScopedServer deliberately registers no unscoped tool or resource.
func NewScopedServer(version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "milepost", Version: version}, nil)
	addScoped(s, "list_projects", "List granted Milepost projects.", func(ctx context.Context, t *store.MCPTasks, _ struct{}) ([]store.MCPProject, error) {
		return t.Projects(ctx)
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
	return s
}

func addScoped[In, Out any](s *mcp.Server, name, desc string, f func(context.Context, *store.MCPTasks, In) (Out, error)) {
	readOnly := name == "list_projects" || name == "list_tasks" || name == "get_task"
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
