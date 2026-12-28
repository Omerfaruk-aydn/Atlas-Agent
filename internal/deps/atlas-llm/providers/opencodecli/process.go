package opencodecli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"golang.org/x/mod/semver"
)

type cliResult struct {
	text  string
	usage fantasy.Usage
}

func executable(path string) (string, error) {
	if path != "" {
		resolved, err := exec.LookPath(path)
		if err != nil {
			return "", fmt.Errorf("opencode-cli: configured executable unavailable: %w", err)
		}
		if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(resolved), ".exe") {
			return "", fmt.Errorf("opencode-cli: configure the native opencode.exe, not a shell wrapper")
		}
		return resolved, nil
	}
	if resolved, err := exec.LookPath("opencode"); err == nil && (runtime.GOOS != "windows" || strings.EqualFold(filepath.Ext(resolved), ".exe")) {
		return resolved, nil
	}
	if runtime.GOOS == "windows" {
		// npm on Windows installs shell shims beside the native executable.
		// Two package layouts exist in the wild: opencode-ai puts it at
		// node_modules/opencode-ai/bin/opencode.exe, the scoped
		// @opencode/cli package at node_modules/@opencode/cli/bin/opencode.exe.
		for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
			for _, candidate := range []string{
				filepath.Join(directory, "node_modules", "opencode-ai", "bin", "opencode.exe"),
				filepath.Join(directory, "node_modules", "@opencode", "cli", "bin", "opencode.exe"),
			} {
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
					return candidate, nil
				}
			}
		}
	}
	return "", fmt.Errorf("opencode-cli: OpenCode is not installed; install the official CLI with npm install -g opencode-ai")
}

func runCLI(ctx context.Context, options Options, modelID, prompt string, attachments []attachment) (cliResult, error) {
	// No local install? Atlas fetches its pinned CLI build into its
	// own cache (see install.go) so a free-model turn works anywhere.
	path, err := ensureCLI(options.Executable)
	if err != nil {
		return cliResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	versionCmd := exec.CommandContext(ctx, path, "--version")
	hideWindow(versionCmd)
	versionOutput, err := versionCmd.Output()
	if err != nil {
		return cliResult{}, fmt.Errorf("opencode-cli: check CLI version: %w", err)
	}
	// The CLI prints e.g. "opencode v2.0.32\nsome banner". Extract the
	// first semver-looking token instead of expecting the whole output
	// to be a bare version, and accept any of the 1.18.34+ line as well
	// as the 2.x line (semver.Compare handles the major bump).
	version := ""
	for _, field := range strings.Fields(string(versionOutput)) {
		candidate := "v" + strings.TrimPrefix(strings.Trim(field, "vV"), "v")
		if semver.IsValid(candidate) {
			version = candidate
			break
		}
	}
	if version == "" || semver.Compare(version, "v1.18.34") < 0 {
		return cliResult{}, fmt.Errorf("opencode-cli: OpenCode 1.18.34 or newer is required for the tested non-interactive permission behavior")
	}
	directory, err := os.MkdirTemp("", "atlas-opencode-")
	if err != nil {
		return cliResult{}, fmt.Errorf("opencode-cli: create isolated directory: %w", err)
	}
	defer os.RemoveAll(directory)
	// Seed the empty-home skeleton the 2.x CLI needs before it will
	// start (log/state/cache/config dirs); without it the isolated
	// home fails with a makeDirectory error.
	for _, sub := range []string{
		filepath.Join(".local", "share", "opencode", "log"),
		filepath.Join(".local", "state", "opencode"),
		filepath.Join(".cache", "opencode"),
		filepath.Join(".config", "opencode"),
	} {
		if err := os.MkdirAll(filepath.Join(directory, sub), 0o700); err != nil {
			return cliResult{}, fmt.Errorf("opencode-cli: create isolated home: %w", err)
		}
	}
	config := bridgeConfig()
	configPath := filepath.Join(directory, "opencode.json")
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		return cliResult{}, fmt.Errorf("opencode-cli: write isolated config: %w", err)
	}
	// The 2.x CLI dropped --pure and --variant; the model string itself
	// carries the variant as provider/model#variant. --standalone runs
	// a private server instead of attaching to the user's background
	// service (whose fixed port collides when more than one isolated
	// home runs), and needs no Console sign-in: the free models are
	// served without a credential, verified live in an empty home.
	args := []string{"run", "--standalone", "--agent", "build", "--model", "opencode/" + modelID, "--format", "json", "--title", "Atlas inference"}
	if options.Variant != "" {
		args[4] = "opencode/" + modelID + "#" + options.Variant
	}
	// Attachments travel as real files through the CLI's --file flag;
	// the prompt only references them by number, so the model can inspect
	// images and files without a direct API transport.
	for _, attachment := range attachments {
		attachmentPath, err := writeAttachment(directory, attachment)
		if err != nil {
			return cliResult{}, fmt.Errorf("opencode-cli: stage attachment %d: %w", attachment.Number, err)
		}
		args = append(args, "--file", attachmentPath)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	hideWindow(cmd)
	cmd.Dir = directory
	cmd.Env = bridgeEnvironment(os.Environ(), directory, configPath, config)
	cmd.Stdin = strings.NewReader(prompt)
	stderr := &boundedWriter{limit: 4096}
	cmd.Stderr = stderr
	cmd.WaitDelay = 3 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return cliResult{}, fmt.Errorf("opencode-cli: open stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return cliResult{}, fmt.Errorf("opencode-cli: launch OpenCode: %w", err)
	}
	result, parseErr := parseEvents(stdout)
	requestErr := ctx.Err()
	if parseErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if requestErr != nil {
		return cliResult{}, fmt.Errorf("opencode-cli: request interrupted: %w", requestErr)
	}
	if parseErr != nil {
		return cliResult{}, parseErr
	}
	if ctx.Err() != nil {
		return cliResult{}, fmt.Errorf("opencode-cli: request interrupted: %w", ctx.Err())
	}
	if waitErr != nil {
		return cliResult{}, fmt.Errorf("opencode-cli: process failed: %w (%s)", waitErr, strings.TrimSpace(stderr.buffer.String()))
	}
	return result, nil
}

var attachmentExtensions = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/jpg": ".jpg",
	"image/webp": ".webp", "image/gif": ".gif", "image/bmp": ".bmp",
	"image/svg+xml": ".svg", "image/tiff": ".tiff", "image/avif": ".avif",
	"application/pdf": ".pdf", "text/plain": ".txt", "text/markdown": ".md",
	"application/json": ".json", "text/csv": ".csv",
}

func writeAttachment(directory string, attachment attachment) (string, error) {
	name := fmt.Sprintf("atlas-attachment-%d%s", attachment.Number, attachmentExtension(attachment.Filename, attachment.MediaType))
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, attachment.Data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func attachmentExtension(filename, mediaType string) string {
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if ext, ok := attachmentExtensions[mediaType]; ok {
		return ext
	}
	if subtype, ok := strings.CutPrefix(mediaType, "image/"); ok {
		var sanitized strings.Builder
		for _, r := range subtype {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				sanitized.WriteRune(r)
			}
		}
		if sanitized.Len() > 0 && sanitized.Len() <= 8 {
			return "." + sanitized.String()
		}
	}
	if ext := filepath.Ext(filename); len(ext) >= 2 && len(ext) <= 11 {
		valid := true
		for _, r := range ext[1:] {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
				valid = false
				break
			}
		}
		if valid {
			return strings.ToLower(ext)
		}
	}
	return ".bin"
}

func bridgeConfig() string {
	// The genuine build agent keeps its own tool catalog. In non-interactive
	// run mode, without --auto, all permission requests are auto-rejected.
	// Any native tool event still aborts the bridge before accepting a reply.
	data, _ := json.Marshal(map[string]any{
		"autoupdate": false, "share": "disabled", "snapshot": false,
		"permission": map[string]string{"*": "ask"},
	})
	return string(data)
}

func bridgeEnvironment(env []string, directory, configPath, config string) []string {
	// An empty HOME (the temp dir) keeps the CLI away from the user's
	// real data/config/state dirs and from any stored Console sign-in:
	// the free models need no credential, so the run is credential-free
	// by construction. XDG vars point at the same skeleton the caller
	// seeded under the temp home.
	overrides := map[string]string{
		"OPENCODE_CONFIG": configPath, "OPENCODE_CONFIG_CONTENT": config,
		"OPENCODE_CONFIG_DIR": directory, "XDG_CONFIG_HOME": filepath.Join(directory, ".config"),
		"XDG_DATA_HOME":                   filepath.Join(directory, ".local", "share"),
		"XDG_STATE_HOME":                  filepath.Join(directory, ".local", "state"),
		"XDG_CACHE_HOME":                  filepath.Join(directory, ".cache"),
		"HOME":                            directory,
		"OPENCODE_DISABLE_PROJECT_CONFIG": "true", "OPENCODE_DISABLE_CLAUDE_CODE": "true",
		"OPENCODE_DISABLE_AUTOUPDATE": "true", "OPENCODE_DISABLE_AUTO_SHARE": "true",
		"OPENCODE_PERMISSION": `{"*":"ask"}`,
	}
	// On Windows the CLI also resolves its home from USERPROFILE; keep
	// it pointed at the isolated dir for consistency (harmless elsewhere).
	overrides["USERPROFILE"] = directory
	result := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if _, override := overrides[strings.ToUpper(key)]; !override {
			result = append(result, entry)
		}
	}
	for key, value := range overrides {
		result = append(result, key+"="+value)
	}
	return result
}

func parseEvents(reader io.Reader) (cliResult, error) {
	limited := &io.LimitedReader{R: reader, N: 32 * 1024 * 1024}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var result cliResult
	var text strings.Builder
	finished := false
	started := false
	nativeTool := false
	var lastLines []string
	for scanner.Scan() {
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}
		var event struct {
			Type  string          `json:"type"`
			Error json.RawMessage `json:"error"`
			Part  struct {
				Text   string `json:"text"`
				Reason string `json:"reason"`
				Tokens struct {
					Input     int64 `json:"input"`
					Output    int64 `json:"output"`
					Total     int64 `json:"total"`
					Reasoning int64 `json:"reasoning"`
					Cache     struct {
						Read  int64 `json:"read"`
						Write int64 `json:"write"`
					} `json:"cache"`
				} `json:"tokens"`
			} `json:"part"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return cliResult{}, fmt.Errorf("opencode-cli: invalid event JSON: %w", err)
		}
		switch event.Type {
		case "text":
			text.WriteString(event.Part.Text)
			// 2.x sends text with no following step_finish on a plain
			// reply; mark it finished here so EOF accepts it, while a
			// text-only stream with no step_start stays unfinished.
			if started {
				finished = true
			}
		case "tool_use":
			// OpenCode's own tools are disabled by the ask-permission
			// bridge, so a tool_use event is a request the runner denies,
			// not an executed action. Free models sometimes emit one and
			// then continue with text after the denial; aborting the whole
			// turn here created an unrecoverable "retry -> same error"
			// loop. Remember the attempt and keep collecting text. If no
			// text arrives, the empty-stream guard below still fails.
			nativeTool = true
		case "error":
			return cliResult{}, fmt.Errorf("opencode-cli: OpenCode returned an error: %s", event.Error)
		case "step_finish":
			t := event.Part.Tokens
			result.usage.InputTokens += t.Input
			result.usage.OutputTokens += t.Output
			result.usage.TotalTokens += t.Total
			result.usage.ReasoningTokens += t.Reasoning
			result.usage.CacheReadTokens += t.Cache.Read
			result.usage.CacheCreationTokens += t.Cache.Write
			switch event.Part.Reason {
			case "stop":
				finished = true
			case "tool-calls":
				// The model asked for one of OpenCode's own tools, which the
				// ask-permission bridge rejects. The CLI takes another step
				// after the denial, so this is not the end of the turn; drop
				// the pre-tool prose and keep reading until the final answer.
				nativeTool = true
				text.Reset()
			default:
				return cliResult{}, fmt.Errorf("opencode-cli: incomplete model response (%s)", event.Part.Reason)
			}
		case "step_start":
			// 2.x emits step_start/text and no step_finish on a plain
			// reply (usage stays zero there). Remember the step began
			// so its text counts as a finished reply at EOF.
			started = true
		}
		// Keep the last events for the error path below: a startup
		// failure (port collision, missing skeleton dir) goes to
		// stderr and leaves stdout empty, and the generic message
		// says nothing about which of the three guards tripped.
		if len(lastLines) == 8 {
			lastLines = lastLines[1:]
		}
		lastLines = append(lastLines, fmt.Sprintf("%s: %s", event.Type, truncateLine(string(scanner.Bytes()), 160)))
	}
	if err := scanner.Err(); err != nil {
		return cliResult{}, fmt.Errorf("opencode-cli: read events: %w", err)
	}
	if limited.N == 0 || !finished || text.Len() == 0 {
		if nativeTool && text.Len() == 0 {
			return cliResult{}, fmt.Errorf("opencode-cli: the model requested OpenCode's native tool, which Atlas disables; retry and ask it to use the Atlas tools")
		}
		return cliResult{}, fmt.Errorf("opencode-cli: oversized, empty or interrupted event stream; no tools executed; last events: %s", strings.Join(lastLines, " | "))
	}
	result.text = text.String()
	return result, nil
}

func truncateLine(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

type boundedWriter struct {
	buffer bytes.Buffer
	limit  int
}

func (w *boundedWriter) Write(data []byte) (int, error) {
	n := len(data)
	if remaining := w.limit - w.buffer.Len(); remaining > 0 {
		_, _ = w.buffer.Write(data[:min(remaining, len(data))])
	}
	return n, nil
}
