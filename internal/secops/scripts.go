package secops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	maxScriptBytes      = 128 << 10
	maxWorkspaceScripts = 100
	maxScriptArgs       = 16
	maxScriptArgLen     = 512
	maxBrowserScript    = 16 << 10
	maxTemplateVars     = 32
	defaultWaitMS       = 1500
	maxWaitMS           = 15000
)

var (
	scriptNamePattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	varNamePattern       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)
	scriptExtensions     = map[string]bool{".py": true, ".js": true, ".mjs": true, ".cjs": true, ".ps1": true, ".sh": true}
	reservedTemplateVars = map[string]bool{
		"BaseURL": true, "RootURL": true, "Hostname": true, "Host": true, "Port": true, "Scheme": true,
		"CallbackURL": true, "CallbackHost": true, "randstr": true, "timestamp": true,
	}
)

// ScriptInfo describes one workspace script.
type ScriptInfo struct {
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	SHA256      string    `json:"sha256"`
	UpdatedAt   time.Time `json:"updated_at"`
	Interpreter string    `json:"interpreter"`
}

// ScriptsDir returns the directory holding workspace security scripts.
func (s *Store) ScriptsDir() string {
	return filepath.Join(s.Dir(), "scripts")
}

func scriptName(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !scriptNamePattern.MatchString(name) {
		return "", fmt.Errorf("invalid script name %q (use lowercase letters, digits, dots, dashes or underscores)", name)
	}
	if !scriptExtensions[strings.ToLower(filepath.Ext(name))] {
		return "", fmt.Errorf("script %q has an unsupported extension (use .py, .js, .mjs, .cjs, .ps1 or .sh)", name)
	}
	return name, nil
}

// resolveScriptPath validates a script name and returns its absolute path.
func resolveScriptPath(root, name string) (string, string, error) {
	clean, err := scriptName(name)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(StateDirFor(root), "scripts", clean), clean, nil
}

// ListScripts lists workspace scripts with size and hash metadata.
func (s *Store) ListScripts() ([]ScriptInfo, error) {
	entries, err := os.ReadDir(s.ScriptsDir())
	if errors.Is(err, os.ErrNotExist) {
		return []ScriptInfo{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing security scripts: %w", err)
	}
	out := make([]ScriptInfo, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if _, nameErr := scriptName(entry.Name()); nameErr != nil {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(s.ScriptsDir(), entry.Name()))
		if readErr != nil {
			continue
		}
		info := entry.Name()
		modified := time.Now().UTC()
		if fileInfo, infoErr := entry.Info(); infoErr == nil {
			modified = fileInfo.ModTime().UTC()
		}
		out = append(out, ScriptInfo{
			Name: info, Size: int64(len(data)), SHA256: HashString(string(data)),
			UpdatedAt: modified, Interpreter: scriptInterpreterLabel(info),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SaveScript validates and writes a workspace script.
func (s *Store) SaveScript(name string, content []byte) (ScriptInfo, error) {
	abs, clean, err := resolveScriptPath(s.root, name)
	if err != nil {
		return ScriptInfo{}, err
	}
	if len(content) == 0 {
		return ScriptInfo{}, fmt.Errorf("script %q is empty", clean)
	}
	if len(content) > maxScriptBytes {
		return ScriptInfo{}, fmt.Errorf("script %q exceeds %d bytes", clean, maxScriptBytes)
	}
	if strings.ContainsRune(string(content), '\x00') {
		return ScriptInfo{}, fmt.Errorf("script %q contains a NUL character", clean)
	}
	entries, listErr := os.ReadDir(s.ScriptsDir())
	if listErr == nil {
		count := 0
		for _, entry := range entries {
			if !entry.IsDir() {
				count++
			}
		}
		if _, statErr := os.Stat(abs); statErr != nil && count >= maxWorkspaceScripts {
			return ScriptInfo{}, fmt.Errorf("workspace has more than %d scripts in %s", maxWorkspaceScripts, filepath.Join(StateDir, "scripts"))
		}
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return ScriptInfo{}, fmt.Errorf("creating security scripts directory: %w", err)
	}
	if err := writeFileAtomic(abs, content); err != nil {
		return ScriptInfo{}, fmt.Errorf("writing script: %w", err)
	}
	return ScriptInfo{
		Name: clean, Size: int64(len(content)), SHA256: HashString(string(content)),
		UpdatedAt: time.Now().UTC(), Interpreter: scriptInterpreterLabel(clean),
	}, nil
}

// LoadScript reads a workspace script.
func (s *Store) LoadScript(name string) ([]byte, error) {
	abs, _, err := resolveScriptPath(s.root, name)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(abs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("security script %q not found in %s", name, filepath.Join(StateDir, "scripts"))
	}
	if err != nil {
		return nil, fmt.Errorf("reading security script: %w", err)
	}
	return data, nil
}

// DeleteScript removes a workspace script.
func (s *Store) DeleteScript(name string) error {
	abs, clean, err := resolveScriptPath(s.root, name)
	if err != nil {
		return err
	}
	if err := os.Remove(abs); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("security script %q not found", clean)
		}
		return fmt.Errorf("removing security script: %w", err)
	}
	return nil
}

func scriptInterpreterLabel(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".py":
		return "python"
	case ".js", ".mjs", ".cjs":
		return "node"
	case ".ps1":
		return "powershell"
	case ".sh":
		return "bash"
	}
	return ""
}

// resolveBrowserScriptSource returns the inline JavaScript or the contents of
// a workspace script referenced with the "file:" prefix.
func resolveBrowserScriptSource(root, value string) (string, error) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "file:") {
		ref := strings.TrimSpace(strings.TrimPrefix(value, "file:"))
		data, err := NewStore(root).LoadScript(ref)
		if err != nil {
			return "", err
		}
		if len(data) > 64<<10 {
			return "", fmt.Errorf("browser script file %q exceeds 64 KiB", ref)
		}
		return string(data), nil
	}
	if len(value) > maxBrowserScript {
		return "", fmt.Errorf("browser_script exceeds %d bytes; save larger scripts under .atlas/security/scripts and use file:<name>", maxBrowserScript)
	}
	return value, nil
}

func validateTemplateVars(vars map[string]string) error {
	if len(vars) > maxTemplateVars {
		return fmt.Errorf("at most %d template variables are allowed", maxTemplateVars)
	}
	for name, value := range vars {
		if !varNamePattern.MatchString(name) {
			return fmt.Errorf("invalid template variable name %q", name)
		}
		if reservedTemplateVars[name] {
			return fmt.Errorf("template variable name %q is reserved", name)
		}
		if len(value) > 1024 || strings.ContainsAny(value, "\x00\r\n") {
			return fmt.Errorf("template variable %q value is invalid or too long", name)
		}
	}
	return nil
}

// validateAdapterOptions checks adapter-specific request fields before a run
// is accepted, so invalid options fail before any permission prompt.
func validateAdapterOptions(root, adapterID string, req *Request) error {
	req.Script = strings.TrimSpace(req.Script)
	req.BrowserScript = strings.TrimSpace(req.BrowserScript)
	if adapterID == "script" {
		if req.Script == "" {
			return fmt.Errorf("%w: the script adapter requires script (a file under %s)", ErrInvalidRun, filepath.Join(StateDir, "scripts"))
		}
		abs, clean, err := resolveScriptPath(root, req.Script)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidRun, err)
		}
		if info, statErr := os.Stat(abs); statErr != nil || info.IsDir() {
			return fmt.Errorf("%w: security script %q not found in %s", ErrInvalidRun, clean, filepath.Join(StateDir, "scripts"))
		}
		req.Script = clean
	} else if req.Script != "" || len(req.ScriptArgs) > 0 {
		return fmt.Errorf("%w: script and script_args are only valid for the script adapter", ErrInvalidRun)
	}
	if len(req.ScriptArgs) > maxScriptArgs {
		return fmt.Errorf("%w: at most %d script arguments are allowed", ErrInvalidRun, maxScriptArgs)
	}
	for _, arg := range req.ScriptArgs {
		if len(arg) > maxScriptArgLen || strings.ContainsAny(arg, "\x00\r\n") {
			return fmt.Errorf("%w: invalid script argument", ErrInvalidRun)
		}
	}
	if adapterID == "browser" {
		if req.BrowserScript != "" {
			if _, err := resolveBrowserScriptSource(root, req.BrowserScript); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidRun, err)
			}
		}
		if req.WaitMS < 0 || req.WaitMS > maxWaitMS {
			return fmt.Errorf("%w: wait_ms must be between 0 and %d", ErrInvalidRun, maxWaitMS)
		}
	} else {
		if req.BrowserScript != "" || req.WaitMS != 0 {
			return fmt.Errorf("%w: browser_script and wait_ms are only valid for the browser adapter", ErrInvalidRun)
		}
	}
	if len(req.Vars) > 0 {
		if adapterID != "templates" {
			return fmt.Errorf("%w: vars are only valid for the templates adapter", ErrInvalidRun)
		}
		if err := validateTemplateVars(req.Vars); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidRun, err)
		}
	}
	return nil
}
