package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secmcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

func newSecurityMCPCommand() *cobra.Command {
	var (
		allowWrite bool
		rootFlag   string
	)
	command := &cobra.Command{
		Use:   "mcp",
		Short: "Serve Atlas security operations to external MCP clients over stdio",
		Long: "Run a Model Context Protocol server on stdin/stdout that exposes the workspace's scope-gated security tools " +
			"(security_scope, security_run, security_plan, security_results, security_reference) to external agents " +
			"such as Claude Code, Codex and other MCP clients.\n\n" +
			"Runs always enforce the workspace scope, active-scan opt-in, redaction, output bounds and evidence hashing. " +
			"Scope mutations require --allow-write; runs are still gated by allow_active and active=true. " +
			"Stdout carries only MCP protocol messages; logs go to stderr.\n\n" +
			"Example client config:\n\n" +
			"  {\"mcpServers\":{\"atlas-security\":{\"command\":\"atlas\",\"args\":[\"security\",\"mcp\",\"--root\",\"D:/path/to/project\"]}}}",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := rootFlag
			if root == "" {
				root, _ = workflowRoot(cmd)
			}
			if root == "" {
				return fmt.Errorf("workspace root is required")
			}
			server := secmcp.New(secmcp.Options{Root: root, AllowWrite: allowWrite})
			base := cmd.Context()
			if base == nil {
				base = context.Background()
			}
			ctx, stop := signal.NotifyContext(base, os.Interrupt)
			defer stop()
			if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
				return fmt.Errorf("security MCP server stopped: %w", err)
			}
			return nil
		},
	}
	command.Flags().BoolVar(&allowWrite, "allow-write", false, "Allow security_scope mutations from MCP clients")
	command.Flags().StringVar(&rootFlag, "root", "", "Workspace root to operate on (defaults to the current workspace)")
	return command
}
