// Package mcp exposes milepost to AI agents as a Model Context Protocol server.
package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost/internal/client"
)

const taskURIPrefix = "milepost://tasks/"

// Option configures NewServer.
type Option func(*options)

type options struct {
	local client.LocalPRContext
}

// WithLocalPRContext fills pull request links with the caller's git branch and
// agent ID. Only the stdio server uses it: the HTTP endpoint runs in the
// server process, where those would describe the wrong machine state.
func WithLocalPRContext(l client.LocalPRContext) Option {
	return func(o *options) { o.local = l }
}

// NewServer returns an MCP server whose tools and resources call the milepost API through c.
func NewServer(c *client.Client, version string, opts ...Option) *mcp.Server {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "milepost", Version: version}, &mcp.ServerOptions{Instructions: Instructions})
	registerTools(s, c, o.local)
	s.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: taskURIPrefix + "{id}",
		Name:        "task",
		Description: "A milepost task as Markdown. IDs look like MOD-42.",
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
