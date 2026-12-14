package cli

import (
	"log/slog"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/client"
	milepostmcp "github.com/ksoichiro/milepost/internal/mcp"
)

func newMCPCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "mcp", Short: "Model Context Protocol server for AI agents"}
	cmd.AddCommand(newMCPStdioCmd(a))
	return cmd
}

// newMCPStdioCmd proxies MCP over stdio to the running HTTP server. The actor
// is per process, which is why stdio is the recommended transport for Claude Code.
func newMCPStdioCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "stdio",
		Short: "Serve MCP over stdio, proxying to the milepost server (--url, --actor)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Stdout carries the protocol, so logs go to stderr at warn level or above.
			slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
			return milepostmcp.NewServer(a.client, Version, milepostmcp.WithLocalPRContext(client.DefaultLocalPRContext())).Run(ctx(cmd), &mcp.StdioTransport{})
		},
	}
}
