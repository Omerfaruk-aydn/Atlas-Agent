package tools

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/documents"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/filepathext"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/filetracker"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/lsp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
)

//go:embed view.md.tpl
var viewDescriptionTmpl []byte

var viewDescriptionTpl = template.Must(
	template.New("viewDescription").
		Parse(string(viewDescriptionTmpl)),
)

type viewDescriptionData struct {
	DefaultReadLimit int
	MaxViewSizeKB    int
	HashAnchors      bool
}

func viewDescription(limits ViewLimits) string {
	return renderTemplate(viewDescriptionTpl, viewDescriptionData{
		DefaultReadLimit: limits.readLimit(),
		MaxViewSizeKB:    MaxViewSize / 1024,
		HashAnchors:      limits.HashAnchors,
	})
}

type ViewParams struct {
	FilePath string `json:"file_path" description:"The path to the file to read"`
	Offset   int    `json:"offset,omitempty" description:"The line number to start reading from (0-based)"`
	Limit    int    `json:"limit,omitempty" description:"The number of lines to read (defaults to 200)"`
	Force    bool   `json:"force,omitempty" description:"Force returning full file content even if unchanged since a recent view in this session."`
	Outline  bool   `json:"outline,omitempty" description:"Return a compact structural outline (types, functions, classes, headings with line ranges) instead of full contents."`
}

type ViewPermissionsParams struct {
	FilePath string `json:"file_path"`
	Offset   int    `json:"offset"`
	Limit    int    `json:"limit"`
}

type ViewResourceType string

const (
	ViewResourceUnset ViewResourceType = ""
	ViewResourceSkill ViewResourceType = "skill"
)

type ViewResponseMetadata struct {
	FilePath            string           `json:"file_path"`
	Content             string           `json:"content"`
	ResourceType        ViewResourceType `json:"resource_type,omitempty"`
	ResourceName        string           `json:"resource_name,omitempty"`
	ResourceDescription string           `json:"resource_description,omitempty"`
	Unchanged           bool             `json:"unchanged,omitempty"`
	Outline             bool             `json:"outline,omitempty"`
}

const (
	ViewToolName = "view"
	MaxViewSize  = 200 * 1024 // 200KB of text; images use MaxImageDeliveryBytes.
	// MaxViewImageFileSize bounds the image files view will read to build a
	// preview; it is not what is delivered.
	MaxViewImageFileSize = 64 * 1024 * 1024
	DefaultReadLimit     = 200
	MaxLineLength        = 2000
)

type contentTooLargeError struct {
	Size int
	Max  int
}

func (e contentTooLargeError) Error() string {
	return fmt.Sprintf("content section is too large (%d bytes). Maximum size is %d bytes", e.Size, e.Max)
}

func NewViewTool(
	lspManager *lsp.Manager,
	permissions permission.Service,
	filetracker filetracker.Service,
	skillTracker *skills.Tracker,
	workingDir string,
	limits ViewLimits,
	skillsPaths ...string,
) fantasy.AgentTool {
	cache := newViewReadCache()
	return fantasy.NewParallelAgentTool(
		ViewToolName,
		viewDescription(limits),
		func(ctx context.Context, params ViewParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			if params.FilePath == "" {
				return fantasy.NewTextErrorResponse("file_path is required"), nil
			}

			// Handle embedded skills, including legacy conversation references.
			if skills.IsBuiltinPath(params.FilePath) {
				resp, err := readBuiltinFile(params, skillTracker)
				return resp, err
			}

			// Handle relative paths
			filePath := filepathext.SmartJoin(workingDir, params.FilePath)

			// Check if file is outside working directory and request permission if needed
			absWorkingDir, err := filepath.Abs(workingDir)
			if err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("error resolving working directory: %w", err)
			}

			absFilePath, err := filepath.Abs(filePath)
			if err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("error resolving file path: %w", err)
			}

			relPath, err := filepath.Rel(absWorkingDir, absFilePath)
			isOutsideWorkDir := err != nil || strings.HasPrefix(relPath, "..")
			isSkillFile := isInSkillsPath(absFilePath, skillsPaths)

			sessionID := GetSessionFromContext(ctx)
			if sessionID == "" {
				return fantasy.ToolResponse{}, fmt.Errorf("session ID is required for accessing files outside working directory")
			}

			// Request permission for files outside working directory, unless it's a skill file.
			if isOutsideWorkDir && !isSkillFile {
				granted, permReqErr := permissions.Request(
					ctx,
					permission.CreatePermissionRequest{
						SessionID:   sessionID,
						Path:        absFilePath,
						ToolCallID:  call.ID,
						ToolName:    ViewToolName,
						Action:      "read",
						Description: fmt.Sprintf("Read file outside working directory: %s", absFilePath),
						Params:      ViewPermissionsParams{FilePath: params.FilePath, Offset: params.Offset, Limit: params.Limit},
					},
				)
				if permReqErr != nil {
					return fantasy.ToolResponse{}, permReqErr
				}
				if !granted {
					return NewPermissionDeniedResponse(permissions), nil
				}
			}

			// Check if file exists
			fileInfo, err := os.Stat(filePath)
			if err != nil {
				if os.IsNotExist(err) {
					// Try to offer suggestions for similarly named files
					dir := filepath.Dir(filePath)
					base := filepath.Base(filePath)

					dirEntries, dirErr := os.ReadDir(dir)
					if dirErr == nil {
						var suggestions []string
						for _, entry := range dirEntries {
							if strings.Contains(strings.ToLower(entry.Name()), strings.ToLower(base)) ||
								strings.Contains(strings.ToLower(base), strings.ToLower(entry.Name())) {
								suggestions = append(suggestions, filepath.Join(dir, entry.Name()))
								if len(suggestions) >= 3 {
									break
								}
							}
						}

						if len(suggestions) > 0 {
							return fantasy.NewTextErrorResponse(fmt.Sprintf("File not found: %s\n\nDid you mean one of these?\n%s",
								filePath, strings.Join(suggestions, "\n"))), nil
						}
					}

					return fantasy.NewTextErrorResponse(fmt.Sprintf("File not found: %s", filePath)), nil
				}
				return fantasy.ToolResponse{}, fmt.Errorf("error accessing file: %w", err)
			}

			// A directory is not a failed read. Models pass folder paths to view
			// (for example D:/Atlas/npm); one level is enough to continue,
			// and ls remains the tool for a deeper tree.
			if fileInfo.IsDir() {
				output, metadata, listErr := ListDirectoryTree(filePath, LSParams{Depth: 1}, config.ToolLs{})
				if listErr != nil {
					return fantasy.NewTextErrorResponse(listErr.Error()), nil
				}
				body := fmt.Sprintf("Path is a directory. Showing one level of %s. Use ls for a deeper tree.\n\n%s", filePath, output)
				return fantasy.WithResponseMetadata(fantasy.NewTextResponse(body), map[string]any{
					"file_path":       filePath,
					"directory":       true,
					"number_of_files": metadata.NumberOfFiles,
					"truncated":       metadata.Truncated,
				}), nil
			}

			// Set default limit if not provided (no limit for SKILL.md files)
			if documents.Supported(filePath) {
				result, err := documents.Extract(ctx, filePath)
				if err != nil {
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				lines := strings.Split(result.Text(), "\n")
				start := max(0, params.Offset)
				if start >= len(lines) {
					return fantasy.NewTextResponse("No more extracted lines"), nil
				}
				limit := params.Limit
				if limit <= 0 {
					limit = limits.readLimit()
				}
				limit = min(limit, 1000)
				content := strings.Join(lines[start:min(start+limit, len(lines))], "\n")
				if len(content) > MaxViewSize {
					content = content[:MaxViewSize] + "\n[Output truncated]"
				}
				filetracker.RecordRead(ctx, sessionID, filePath)
				return fantasy.WithResponseMetadata(fantasy.NewTextResponse(content), map[string]any{"file_path": filePath, "format": result.Format, "warnings": result.Warnings, "truncated": result.Truncated, "total_lines": len(lines), "offset": start, "has_more": start+limit < len(lines)}), nil
			}
			if params.Limit <= 0 {
				if isSkillFile {
					params.Limit = 1000000 // Effectively no limit for skill files
				} else {
					params.Limit = limits.readLimit()
				}
			}

			isSupportedImage, mimeType := getImageMimeType(filePath)
			if isSupportedImage {
				// Images have their own raw-byte limit; MaxViewSize is
				// for text. Larger files get a preview, but reading one
				// far beyond what any preview needs is refused outright.
				if fileInfo.Size() > MaxViewImageFileSize {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("Image file is too large (%d bytes). Images up to %d bytes are delivered as-is and files up to %d bytes get an automatic preview",
						fileInfo.Size(), MaxImageDeliveryBytes, MaxViewImageFileSize)), nil
				}
				if !GetSupportsImagesFromContext(ctx) {
					modelName := GetModelNameFromContext(ctx)
					return fantasy.NewTextErrorResponse(fmt.Sprintf("This model (%s) does not support image data.", modelName)), nil
				}

				imageData, readErr := os.ReadFile(filePath)
				if readErr != nil {
					return fantasy.ToolResponse{}, fmt.Errorf("error reading image file: %w", readErr)
				}

				// Some tools save files with a mismatched extension
				// (e.g. pinchtab writes JPEG bytes to a .png file).
				// Providers like Anthropic strictly validate the
				// media type against the base64 magic bytes and 400
				// on mismatch, so prefer the sniffed type whenever
				// it identifies a supported image format.
				mimeType = sniffImageMimeType(imageData, mimeType)

				delivery, prepErr := PrepareImageForDelivery(imageData, mimeType)
				if prepErr != nil {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("Cannot show %s: %v", filePath, prepErr)), nil
				}
				resp := fantasy.NewImageResponse(delivery.Data, delivery.MediaType)
				resp.Content = delivery.Note()
				filetracker.RecordRead(ctx, sessionID, filePath)
				return fantasy.WithResponseMetadata(resp, map[string]any{"file_path": filePath, "image_delivery": delivery}), nil
			}

			// Read the file content
			if params.Outline && !isSkillFile && fileInfo.Size() <= maxOutlineFileBytes {
				if raw, readErr := os.ReadFile(filePath); readErr == nil && utf8.Valid(raw) {
					if outline, totalLines, ok := buildFileOutline(filePath, raw); ok {
						openInLSPs(ctx, lspManager, filePath)
						filetracker.RecordRead(ctx, sessionID, filePath)
						output := fmt.Sprintf("<file outline=\"true\" path=%q total_lines=\"%d\">\n%s\n\n(Outline mode: call view with offset and limit to read specific line ranges.)\n</file>\n", filePath, totalLines, outline)
						output += getDiagnostics(filePath, lspManager)
						return fantasy.WithResponseMetadata(
							fantasy.NewTextResponse(output),
							ViewResponseMetadata{FilePath: filePath, Outline: true},
						), nil
					}
				}
			}

			maxContentSize := MaxViewSize
			if isSkillFile {
				maxContentSize = 0
			}
			content, hasMore, err := readTextFile(filePath, params.Offset, params.Limit, maxContentSize, limits.lineLength())
			if err != nil {
				var tooLarge contentTooLargeError
				if errors.As(err, &tooLarge) {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("Content section is too large (%d bytes). Maximum size is %d bytes",
						tooLarge.Size, tooLarge.Max)), nil
				}
				return fantasy.ToolResponse{}, fmt.Errorf("error reading file: %w", err)
			}
			if !utf8.ValidString(content) {
				return fantasy.NewTextErrorResponse("File content is not valid UTF-8"), nil
			}

			openInLSPs(ctx, lspManager, filePath)
			waitForLSPDiagnostics(ctx, lspManager, filePath, 300*time.Millisecond)
			if !isSkillFile && sessionID != "" {
				hash := contentSHA256Short(content)
				lineCount := 0
				if content != "" {
					lineCount = strings.Count(content, "\n") + 1
				}
				key := viewCacheKey(sessionID, absFilePath, params.Offset, params.Limit, limits.HashAnchors)
				if hit, deduped := cache.checkAndRecord(key, hash, call.ID, len(content), lineCount, hasMore, params.Force, time.Now()); deduped {
					filetracker.RecordRead(ctx, sessionID, filePath)
					output := formatDeduplicatedView(filePath, params.Offset+1, lineCount, hash, hit)
					output += getDiagnostics(filePath, lspManager)
					return fantasy.WithResponseMetadata(
						fantasy.NewTextResponse(output),
						ViewResponseMetadata{FilePath: filePath, Unchanged: true},
					), nil
				}
			}
			output := "<file>\n"
			output += addLineNumbers(content, params.Offset+1, limits.HashAnchors)

			if hasMore {
				output += fmt.Sprintf("\n\n(File has more lines. Use 'offset' parameter to read beyond line %d)",
					params.Offset+len(strings.Split(content, "\n")))
			}
			output += "\n</file>\n"
			output += getDiagnostics(filePath, lspManager)
			filetracker.RecordRead(ctx, sessionID, filePath)

			meta := ViewResponseMetadata{
				FilePath: filePath,
				Content:  content,
			}
			if isSkillFile {
				if skill, err := skills.Parse(filePath); err == nil {
					meta.ResourceType = ViewResourceSkill
					meta.ResourceName = skill.Name
					meta.ResourceDescription = skill.Description
					skillTracker.MarkLoaded(skill.Name)
				}
			}

			return fantasy.WithResponseMetadata(
				fantasy.NewTextResponse(output),
				meta,
			), nil
		},
	)
}

// addLineNumbers renders content with a line-number prefix on every line.
// When showHashAnchors is set, each line also gets its lineAnchorHash so
// edit's anchor_line/anchor_hash mode can target it without reproducing
// its exact, whitespace-sensitive text.
func addLineNumbers(content string, startLine int, showHashAnchors bool) string {
	if content == "" {
		return ""
	}

	lines := strings.Split(content, "\n")

	var result []string
	for i, line := range lines {
		line = strings.TrimSuffix(line, "\r")

		lineNum := i + startLine
		numStr := fmt.Sprintf("%d", lineNum)
		if len(numStr) < 6 {
			numStr = fmt.Sprintf("%6s", numStr)
		}

		if showHashAnchors {
			result = append(result, fmt.Sprintf("%s|%s|%s", numStr, lineAnchorHash(line), line))
		} else {
			result = append(result, fmt.Sprintf("%s|%s", numStr, line))
		}
	}

	return strings.Join(result, "\n")
}

func readTextFile(filePath string, offset, limit, maxContentSize, maxLineLength int) (string, bool, error) {
	if maxLineLength <= 0 {
		maxLineLength = MaxLineLength
	}
	file, err := os.Open(filePath)
	if err != nil {
		return "", false, err
	}
	defer file.Close()

	reader := bufio.NewReader(file)
	skipped := 0
	for skipped < offset {
		_, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				return "", false, nil
			}
			return "", false, err
		}
		skipped++
	}

	lines := make([]string, 0, min(limit, DefaultReadLimit))
	contentSize := 0

	for len(lines) < limit {
		lineText, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", false, err
		}
		lineText = strings.TrimSuffix(lineText, "\n")
		lineText = strings.TrimSuffix(lineText, "\r")
		if len(lineText) > maxLineLength {
			// Truncate at a rune boundary to avoid splitting
			// multi-byte characters.
			lineText = strings.ToValidUTF8(lineText[:maxLineLength], "") + "..."
		}
		projectedSize := contentSize + len(lineText)
		if len(lines) > 0 {
			projectedSize++
		}
		if maxContentSize > 0 && projectedSize > maxContentSize {
			return "", false, contentTooLargeError{Size: projectedSize, Max: maxContentSize}
		}
		contentSize = projectedSize
		lines = append(lines, lineText)
		if err == io.EOF {
			break
		}
	}

	// Peek one more line only when we filled the limit.
	hasMore := false
	if len(lines) == limit {
		lineText, peekErr := reader.ReadString('\n')
		hasMore = len(lineText) > 0 || peekErr == nil
	}

	return strings.Join(lines, "\n"), hasMore, nil
}

func getImageMimeType(filePath string) (bool, string) {
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".jpg", ".jpeg":
		return true, "image/jpeg"
	case ".png":
		return true, "image/png"
	case ".gif":
		return true, "image/gif"
	case ".webp":
		return true, "image/webp"
	default:
		return false, ""
	}
}

// sniffImageMimeType returns the content-sniffed MIME type when it identifies
// a supported image format. Otherwise it returns the provided fallback, which
// is usually the extension-derived type. Providers that validate the image
// media type against the base64 magic bytes (e.g. Anthropic) reject mismatched
// requests with a 400, so trusting the filename alone is unsafe.
func sniffImageMimeType(data []byte, fallback string) string {
	sniffed := http.DetectContentType(data)
	// http.DetectContentType may return the MIME with a ";" parameter
	// (e.g. "image/svg+xml; charset=utf-8") although current image sniffers
	// return bare types; strip defensively.
	if i := strings.IndexByte(sniffed, ';'); i >= 0 {
		sniffed = strings.TrimSpace(sniffed[:i])
	}
	switch sniffed {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return sniffed
	}
	return fallback
}

// isInSkillsPath checks if filePath is within any of the configured skills
// directories. Returns true for files that can be read without permission
// prompts and without size limits.
//
// Note that symlinks are resolved to prevent path traversal attacks via
// symbolic links.
func isInSkillsPath(filePath string, skillsPaths []string) bool {
	if len(skillsPaths) == 0 {
		return false
	}

	absFilePath, err := filepath.Abs(filePath)
	if err != nil {
		return false
	}

	evalFilePath, err := filepath.EvalSymlinks(absFilePath)
	if err != nil {
		return false
	}

	for _, skillsPath := range skillsPaths {
		absSkillsPath, err := filepath.Abs(skillsPath)
		if err != nil {
			continue
		}

		evalSkillsPath, err := filepath.EvalSymlinks(absSkillsPath)
		if err != nil {
			continue
		}

		relPath, err := filepath.Rel(evalSkillsPath, evalFilePath)
		if err == nil && !strings.HasPrefix(relPath, "..") {
			return true
		}
	}

	return false
}

// readBuiltinFile reads a file from the embedded builtin skills filesystem.
func readBuiltinFile(params ViewParams, skillTracker *skills.Tracker) (fantasy.ToolResponse, error) {
	params.FilePath = skills.CanonicalBuiltinPath(params.FilePath)
	embeddedPath := "builtin/" + strings.TrimPrefix(params.FilePath, skills.BuiltinPrefix)
	builtinFS := skills.BuiltinFS()

	data, err := fs.ReadFile(builtinFS, embeddedPath)
	if err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("Builtin file not found: %s", params.FilePath)), nil
	}

	content := string(data)
	if !utf8.ValidString(content) {
		return fantasy.NewTextErrorResponse("File content is not valid UTF-8"), nil
	}

	limit := params.Limit
	if limit <= 0 {
		limit = 1000000 // Effectively no limit for skill files.
	}

	lines := strings.Split(content, "\n")
	offset := min(params.Offset, len(lines))
	lines = lines[offset:]

	hasMore := len(lines) > limit
	if hasMore {
		lines = lines[:limit]
	}

	output := "<file>\n"
	output += addLineNumbers(strings.Join(lines, "\n"), offset+1, false)
	if hasMore {
		output += fmt.Sprintf("\n\n(File has more lines. Use 'offset' parameter to read beyond line %d)",
			offset+len(lines))
	}
	output += "\n</file>\n"

	meta := ViewResponseMetadata{
		FilePath: params.FilePath,
		Content:  strings.Join(lines, "\n"),
	}
	if skill, err := skills.ParseContent(data); err == nil {
		meta.ResourceType = ViewResourceSkill
		meta.ResourceName = skill.Name
		meta.ResourceDescription = skill.Description
		skillTracker.MarkLoaded(skill.Name)
	}

	return fantasy.WithResponseMetadata(
		fantasy.NewTextResponse(output),
		meta,
	), nil
}
