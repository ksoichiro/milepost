// Package mcp exposes fuda to AI agents as a Model Context Protocol server.
package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/fuda/internal/client"
)

const taskURIPrefix = "fuda://tasks/"

// NewServer returns an MCP server whose tools and resources call the fuda API through c.
func NewServer(c *client.Client, version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "fuda", Version: version}, &mcp.ServerOptions{Instructions: Instructions})
	registerTools(s, c)
	s.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: taskURIPrefix + "{id}",
		Name:        "task",
		Description: "A fuda task as Markdown. IDs look like MOD-42.",
		MIMEType:    "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		uri := req.Params.URI
		id, ok := strings.CutPrefix(uri, taskURIPrefix)
		if !ok || id == "" {
			return nil, mcp.ResourceNotFoundError(uri)
		}
		d, err := c.GetTask(ctx, id)
		if err != nil {
			var ae *client.APIError
			if errors.As(err, &ae) && ae.Status == 404 {
				return nil, mcp.ResourceNotFoundError(uri)
			}
			return nil, err
		}
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
			{URI: uri, MIMEType: "text/markdown", Text: renderTask(d)},
		}}, nil
	})
	return s
}
