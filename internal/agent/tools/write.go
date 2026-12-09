package tools

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/diff"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/filepathext"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/filetracker"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/fsext"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/history"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/lsp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
)

//go:embed write.md
var writeDescription string

type WriteParams struct {
	FilePath string `json:"file_path" description:"The path to the file to write"`
	Content  string `json:"content" description:"The content to write to the file"`
	// Append adds Content to the end of the file instead of replacing it,
	// so a file too large for one reply can be written in parts.
	Append bool `json:"append,omitempty" description:"Add content to the end of the file instead of replacing it (creates the file if missing). Use it to write a large file in parts."`
}

type WritePermissionsParams struct {
	FilePath   string `json:"file_path"`
	OldContent string `json:"old_content,omitempty"`
	NewContent string `json:"new_content,omitempty"`
}

type WriteResponseMetadata struct {
	Diff      string `json:"diff"`
	Additions int    `json:"additions"`
	Removals  int    `json:"removals"`
}

const WriteToolName = "write"

func NewWriteTool(
	lspManager *lsp.Manager,
	permissions permission.Service,
	files history.Service,
	filetracker filetracker.Service,
	workingDir string,
	pathPolicy PathPolicy,
) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		WriteToolName,
		writeDescription,
		func(ctx context.Context, params WriteParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			if params.FilePath == "" {
				return fantasy.NewTextErrorResponse("file_path is required"), nil
			}

			sessionID := GetSessionFromContext(ctx)
			if sessionID == "" {
				return fantasy.ToolResponse{}, fmt.Errorf("session_id is required")
			}

			filePath := filepathext.SmartJoin(workingDir, params.FilePath)

			if err := pathPolicy.Check(filePath); err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			target, err := pathPolicy.open(filePath)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			defer target.Close()

			fileInfo, err := target.Stat()
			fileExisted := err == nil
			oldContent := ""
			if err == nil {
				if fileInfo.IsDir() {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("Path is a directory, not a file: %s", filePath)), nil
				}

				modTime := fileInfo.ModTime().Truncate(time.Second)
				lastRead := filetracker.LastReadTime(ctx, sessionID, filePath)
				if modTime.After(lastRead) {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("File %s has been modified since it was last read.\nLast modification: %s\nLast read: %s\n\nPlease read the file again before modifying it.",
						filePath, modTime.Format(time.RFC3339), lastRead.Format(time.RFC3339))), nil
				}

				oldBytes, readErr := target.ReadFile()
				if readErr != nil {
					return fantasy.ToolResponse{}, fmt.Errorf("error reading file before writing: %w", readErr)
				}
				oldContent = string(oldBytes)
				if !params.Append && oldContent == params.Content {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("File %s already contains the exact content. No changes made.", filePath)), nil
				}
			} else if !os.IsNotExist(err) {
				return fantasy.ToolResponse{}, fmt.Errorf("error checking file: %w", err)
			}

			newContent := params.Content
			if params.Append {
				if params.Content == "" {
					return fantasy.NewTextErrorResponse("append needs content to add; nothing was written."), nil
				}
				newContent = oldContent + params.Content
			}
			diff, additions, removals := diff.GenerateDiff(
				oldContent,
				newContent,
				strings.TrimPrefix(filePath, workingDir),
			)
			// Appending keeps every existing line, so it is never a rewrite.
			if !params.Append {
				if refusal := checkRewrite(ctx, sessionID, filePath, oldContent, additions, removals); refusal != "" {
					return fantasy.NewTextErrorResponse(refusal), nil
				}
			}
			gate := checkSecurityGate(ctx, filePath, oldContent, newContent)
			if gate.Blocked {
				return fantasy.NewTextErrorResponse(gate.BlockMessage), nil
			}

			p, err := permissions.Request(
				ctx,
				permission.CreatePermissionRequest{
					SessionID:   sessionID,
					Path:        fsext.PathOrPrefix(filePath, workingDir),
					ToolCallID:  call.ID,
					ToolName:    WriteToolName,
					Action:      "write",
					Description: fmt.Sprintf("Create file %s", filePath),
					Params: WritePermissionsParams{
						FilePath:   filePath,
						OldContent: oldContent,
						NewContent: newContent,
					},
				},
			)
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
			if !p {
				resp := NewPermissionDeniedResponse(permissions, call.ID)
				resp = fantasy.WithResponseMetadata(resp, WriteResponseMetadata{
					Diff:      diff,
					Additions: additions,
					Removals:  removals,
				})
				return resp, nil
			}

			if err = target.MkdirParents(); err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("error creating directory: %w", err)
			}
			if fileExisted {
				current, readErr := target.ReadFile()
				if readErr != nil || string(current) != oldContent {
					return fantasy.NewTextErrorResponse("File changed while waiting for permission; read it again before writing."), nil
				}
				err = target.WriteFile([]byte(newContent), 0o644)
			} else {
				err = target.WriteNew([]byte(newContent), 0o644)
			}
			if err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("error writing file: %w", err)
			}

			// Check if file exists in history
			file, err := files.GetByPathAndSession(ctx, filePath, sessionID)
			if err != nil {
				// Genuine pre-chat baseline only if the file actually
				// existed on disk before this write; otherwise this is a
				// brand-new file and the placeholder must be tagged with
				// the current message so ResolveAsOf doesn't mistake it
				// for content that predates the file's existence.
				baselineMessageID := ""
				if !fileExisted {
					baselineMessageID = GetMessageFromContext(ctx)
				}
				_, err = files.Create(ctx, sessionID, filePath, oldContent, baselineMessageID)
				if err != nil {
					// The file is already written; a history failure must
					// not report the write as failed.
					slog.Error("Error creating file history", "error", err)
				}
			} else if file.Content != oldContent {
				// User manually changed the content outside of chat; store an
				// intermediate version with no message association.
				_, err = files.CreateVersion(ctx, sessionID, filePath, oldContent, "")
				if err != nil {
					slog.Error("Error creating file history version", "error", err)
				}
			}
			// Store the new version
			_, err = files.CreateVersion(ctx, sessionID, filePath, newContent, GetMessageFromContext(ctx))
			if err != nil {
				slog.Error("Error creating file history version", "error", err)
			}

			filetracker.RecordRead(ctx, sessionID, filePath)

			notifyLSPs(ctx, lspManager, params.FilePath)

			result := fmt.Sprintf("File successfully written: %s", filePath)
			if params.Append {
				result = fmt.Sprintf("Appended %d bytes to %s; it is now %d bytes.", len(params.Content), filePath, len(newContent))
			}
			result = fmt.Sprintf("<result>\n%s\n</result>", result)
			result += getDiagnostics(filePath, lspManager)
			if gate.WarningBlock != "" {
				result += gate.WarningBlock
			}
			return fantasy.WithResponseMetadata(
				fantasy.NewTextResponse(result),
				WriteResponseMetadata{
					Diff:      diff,
					Additions: additions,
					Removals:  removals,
				},
			), nil
		},
	)
}
