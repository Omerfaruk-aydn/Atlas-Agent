package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugmcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

func newDebugMCPCommand() *cobra.Command {
	var (
		allowWrite bool
		rootFlag   string
	)
	command := &cobra.Command{
		Use:   "mcp",
		Short: "Serve Atlas debug workbench to external MCP clients over stdio",
		Long: "Run a Model Context Protocol server on stdin/stdout exposing the workspace debug lab " +
			"(debug_case and debug_run): bug cases, hypotheses, hashed evidence, diagnostic runs, " +
			"git bisect, source bug-pattern scan, environment snapshots, DAP import, reports and " +
			"debugging playbooks.\n\n" +
			"Read-only inspection works by default; case mutations and diagnostic runs require --allow-write. " +
			"Stdout carries only MCP protocol messages; logs go to stderr.\n\n" +
			"Example client config:\n\n" +
			"  {\"mcpServers\":{\"atlas-debug\":{\"command\":\"atlas\",\"args\":[\"debug\",\"mcp\",\"--allow-write\",\"--root\",\"D:/path/to/project\"]}}}",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := rootFlag
			if root == "" {
				root, _ = workflowRoot(cmd)
			}
			if root == "" {
				return fmt.Errorf("workspace root is required")
			}
			server := debugmcp.New(debugmcp.Options{Root: root, AllowWrite: allowWrite})
			base := cmd.Context()
			if base == nil {
				base = context.Background()
			}
			ctx, stop := signal.NotifyContext(base, os.Interrupt)
			defer stop()
			if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
				return fmt.Errorf("debug MCP server stopped: %w", err)
			}
			return nil
		},
	}
	command.Flags().BoolVar(&allowWrite, "allow-write", false, "Allow debug_case mutations and debug_run diagnostics from MCP clients")
	command.Flags().StringVar(&rootFlag, "root", "", "Workspace root to operate on (defaults to the current workspace)")
	return command
}
