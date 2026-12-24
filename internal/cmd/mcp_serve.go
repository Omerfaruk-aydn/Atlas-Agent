package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/annotate"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

var (
	mcpServeAllowInput bool
	mcpServeTimeout    time.Duration
)

var mcpServeCmd = &cobra.Command{
	Use:   "serve",
	Short: "Serve desktop computer-use to external MCP clients over stdio",
	Long: "Run a Model Context Protocol server on stdin/stdout that exposes this computer's desktop to external agents " +
		"(Claude Code, Codex and other MCP clients) over the stdio transport.\n\n" +
		"By default the server is in read-only guide mode: screenshot, screen_size, cursor_position, monitors, windows, inspect " +
		"and annotate are available, while mouse and keyboard input tools (move, click, double_click, right_click, drag, scroll, type, key, hotkey) " +
		"are not registered. Pass --allow-input to expose them; every input tool can move the pointer and type into applications.\n\n" +
		"Stdout carries only MCP protocol messages; logs and errors go to stderr. Stop the server with Ctrl+C or by closing the client's stdin.\n\n" +
		"Example client config:\n\n" +
		"  {\"mcpServers\":{\"atlas-desktop\":{\"command\":\"atlas\",\"args\":[\"mcp\",\"serve\"]}}}\n\n" +
		"Add \"--allow-input\" to args to let the external agent click and type. Coordinates are virtual-screen physical pixels " +
		"matching screenshots; the annotate tool draws a click-through, non-focusing guide overlay that the server shares with the ATLAS agent.",
	Args: cobra.NoArgs,
	RunE: runMCPServe,
}

func init() {
	mcpServeCmd.Flags().BoolVar(&mcpServeAllowInput, "allow-input", false, "Expose mouse and keyboard input tools; without it the server is read-only plus the guide overlay")
	mcpServeCmd.Flags().DurationVar(&mcpServeTimeout, "timeout", mcpserver.DefaultCallTimeout, "Per-tool call timeout")
	mcpCmd.AddCommand(mcpServeCmd)
}

func runMCPServe(cmd *cobra.Command, _ []string) error {
	if mcpServeTimeout <= 0 {
		return fmt.Errorf("--timeout must be positive, got %s", mcpServeTimeout)
	}
	backend, err := computer.Open()
	if err != nil {
		return fmt.Errorf("desktop backend unavailable: %w", err)
	}
	logger := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{Level: slog.LevelWarn}))
	server := mcpserver.New(mcpserver.Options{
		Backend:    backend,
		AllowInput: mcpServeAllowInput,
		Timeout:    mcpServeTimeout,
		Logger:     logger,
	})
	base := cmd.Context()
	if base == nil {
		base = context.Background()
	}
	ctx, stop := signal.NotifyContext(base, os.Interrupt)
	defer stop()
	defer annotate.CloseShared()
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("MCP server stopped: %w", err)
	}
	return nil
}
