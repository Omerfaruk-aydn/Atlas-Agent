package tools

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
)

//go:embed blender.md
var blenderDescription string

// BlenderToolName is the live Blender session tool.
const BlenderToolName = "blender"

// BlenderToolsDir is where the Blender scripts are installed in a project,
// inside Atlas's own folder so they never count as the user's change.
const BlenderToolsDir = ".atlas/blender"

// blenderAssets are the guide's scripts copied into BlenderToolsDir.
var blenderAssets = []string{"atlas_blender_qa.py", "atlas_bpy_kit.py", "atlas_pro_kit.py", "atlas_pro_vehicles.py", "atlas_pro_materials.py", "atlas_pro_builders.py", "atlas_pro_surface.py", "atlas_pro_pipeline.py", "atlas_pro_cameras.py", "atlas_pro_character.py", "atlas_pro_environment.py", "atlas_blender_live.py", "atlas_game_qa.py", "atlas_print_qa.py"}

const (
	blenderStartTimeout   = 120 * time.Second
	blenderDefaultTimeout = 300 * time.Second
	blenderMaxTimeout     = 1800 * time.Second
	blenderLogLines       = 60
)

// BlenderParams is the input of the blender tool.
type BlenderParams struct {
	Action         string   `json:"action" enum:"exec,look,qa,save,checkpoint,restore,stats,match,compare,status,stop" description:"exec runs Python in the live scene; look renders views as one image; qa saves the model and runs atlas_blender_qa.py on it; save writes the .blend (and a .glb); checkpoint/restore keep and bring back a named state; stats lists objects; match finds the camera of a reference photo; compare shows that photo next to the model; status reports the session; stop ends it."`
	Code           string   `json:"code,omitempty" description:"exec: Python run in the session's namespace, which keeps bpy, bmesh, math, np, Vector, Matrix, kit (atlas_bpy_kit) and every name an earlier exec defined."`
	Path           string   `json:"path,omitempty" description:"exec: a .py file in the project to run instead of code (its __file__ is set)."`
	File           string   `json:"file,omitempty" description:"The model .blend, relative to the project. Set it once; the session remembers it, opens it when it starts and qa/save write it."`
	Reset          bool     `json:"reset,omitempty" description:"exec: empty the scene and start a new journal first."`
	Views          []string `json:"views,omitempty" description:"look: front34, front34_r, rear34, rear34_l, front34_low, rear34_low, high34, side, side_l, front, rear, top, bottom, or az<deg>_el<deg>. Default front34, side, rear34, front."`
	Mode           string   `json:"mode,omitempty" description:"look/compare: solid (material colours, default), clay, wire (the cage over the surface), zebra or zebra_h (reflection stripes), render (EEVEE with the scene's lights and materials) or matcap:<name>."`
	Objects        []string `json:"objects,omitempty" description:"look: frame these objects (names, * globs allowed) for a close-up; stats: list only these."`
	Isolate        bool     `json:"isolate,omitempty" description:"look: show only the objects, not the rest of the model."`
	Glass          bool     `json:"glass,omitempty" description:"look: draw glass and lenses (opaque) in solid, clay and wire looks, which leave them out by default."`
	Size           int      `json:"size,omitempty" description:"look: width of each view in pixels, 160-1600."`
	Lens           float64  `json:"lens,omitempty" description:"look: focal length in mm for the perspective views."`
	Script         string   `json:"script,omitempty" enum:"model,game,print" description:"qa: which check runs: model (atlas_blender_qa.py, default), game (atlas_game_qa.py: budget, UVs, LODs) or print (atlas_print_qa.py: watertight, wall thickness, overhangs)."`
	Args           string   `json:"args,omitempty" description:"qa: arguments for the check script, for example --refs refs --dims 4.963,1.966,1.379 --ref-front left --require-ref."`
	GLB            string   `json:"glb,omitempty" description:"save: also export this .glb path."`
	Name           string   `json:"name,omitempty" description:"checkpoint/restore: the checkpoint name (restore autosave brings back the last autosave)."`
	Ref            string   `json:"ref,omitempty" description:"match/compare: a reference image in the project, ideally cut out on a plain or transparent background."`
	Azimuth        *float64 `json:"azimuth,omitempty" description:"match: a starting guess in degrees (0 front, 90 right side, 180 rear) to search around."`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty" description:"How long to wait for Blender, up to 1800. Defaults: 300, qa 900."`
}

// blenderSession is one Blender process serving a project.
type blenderSession struct {
	mu      sync.Mutex
	root    string
	cmd     *exec.Cmd
	port    int
	token   string
	done    chan struct{}
	version string
	file    string
	logs    *lineRing
	// recover is set after Blender was stopped mid-request; the next start
	// opens the last autosave instead of the model file.
	recover bool
	// recovered says, once, that the session started from the autosave.
	recovered bool
	// hasScene is true once the session opened an existing .blend/autosave or
	// modified the scene via exec/restore, so an untouched factory default
	// Cube is never exported or verified as the user's model.
	hasScene bool
	qa       qaTracker
}

var blenderSessions sync.Map // Project root -> *blenderSession.

// NewBlenderTool builds the blender tool for the project at workingDir.
func NewBlenderTool(perms permission.Service, workingDir string) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		BlenderToolName,
		blenderDescription,
		func(ctx context.Context, params BlenderParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			root := workingDir
			value, _ := blenderSessions.LoadOrStore(root, &blenderSession{root: root, logs: newLineRing(blenderLogLines)})
			s := value.(*blenderSession)
			action := strings.TrimSpace(params.Action)
			switch action {
			case "status":
				return fantasy.NewTextResponse(s.status()), nil
			case "stop":
				return fantasy.NewTextResponse(s.stop()), nil
			case "exec":
				if strings.TrimSpace(params.Code) == "" && strings.TrimSpace(params.Path) == "" {
					return fantasy.NewTextErrorResponse("exec needs code or path"), nil
				}
				description := "Run Python in the live Blender session"
				if params.Path != "" {
					description += ": " + params.Path
				} else {
					description += ":\n" + clipText(params.Code, 1500)
				}
				ok, err := perms.Request(ctx, permission.CreatePermissionRequest{
					SessionID: GetSessionFromContext(ctx), Path: root, ToolCallID: call.ID, ToolName: BlenderToolName,
					Action: "execute", Description: description, Params: params,
				})
				if err != nil {
					return fantasy.ToolResponse{}, err
				}
				if !ok {
					return NewPermissionDeniedResponse(perms), nil
				}
			case "look", "qa", "save", "checkpoint", "restore", "stats", "match", "compare":
			default:
				return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q", params.Action)), nil
			}
			return s.run(ctx, params)
		},
	)
}

// InstallBlenderAssets writes the Blender scripts into the project when
// they differ from the built-in copies.
func InstallBlenderAssets(root string) error {
	return installGuideAssets(root, BlenderToolsDir, "blender-modeling", blenderAssets)
}

// CADToolsDir is where the CAD guide's checker is installed in a project.
const CADToolsDir = ".atlas/cad"

// InstallCADAssets writes the CAD guide's checker into the project.
func InstallCADAssets(root string) error {
	return installGuideAssets(root, CADToolsDir, "cad-mechanical", []string{"atlas_cad_check.py"})
}

func installGuideAssets(root, toolsDir, skill string, files []string) error {
	dir := filepath.Join(root, filepath.FromSlash(toolsDir))
	var errs []error
	for _, file := range files {
		data, err := skills.BuiltinFS().ReadFile("builtin/" + skill + "/assets/" + file)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		path := filepath.Join(dir, file)
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// FindBlender locates the Blender executable: ATLAS_BLENDER, PATH, then the
// usual install folders.
func resolveEnvBlender(p string) (string, error) {
	info, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf("ATLAS_BLENDER %s does not exist: %w", p, err)
	}
	if !info.IsDir() {
		return p, nil
	}
	for _, name := range []string{"blender.exe", filepath.Join("Contents", "MacOS", "Blender"), "blender"} {
		candidate := filepath.Join(p, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("Blender executable does not exist in ATLAS_BLENDER directory %s", p)
}

var blenderVersionPattern = regexp.MustCompile(`(?i)blender[^0-9]*([0-9]+)\.([0-9]+)(?:\.([0-9]+))?`)

func pickBestBlenderCandidate(paths []string) string {
	best := ""
	bestVersion := [3]int{}
	for _, path := range paths {
		version := [3]int{}
		if match := blenderVersionPattern.FindStringSubmatch(path); match != nil {
			for i := range version {
				version[i], _ = strconv.Atoi(match[i+1])
			}
		}
		if best == "" || version[0] > bestVersion[0] || version[0] == bestVersion[0] && (version[1] > bestVersion[1] || version[1] == bestVersion[1] && (version[2] > bestVersion[2] || version[2] == bestVersion[2] && path < best)) {
			best, bestVersion = path, version
		}
	}
	return best
}

func FindBlender() (string, error) {
	if p := strings.TrimSpace(os.Getenv("ATLAS_BLENDER")); p != "" {
		return resolveEnvBlender(p)
	}
	for _, name := range []string{"blender", "Blender"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	var patterns []string
	switch runtime.GOOS {
	case "windows":
		for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")} {
			if base != "" {
				patterns = append(patterns, filepath.Join(base, "Blender Foundation", "Blender*", "blender.exe"),
					filepath.Join(base, "Steam", "steamapps", "common", "Blender", "blender.exe"))
			}
		}
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			patterns = append(patterns,
				filepath.Join(local, "Programs", "Blender Foundation", "Blender*", "blender.exe"),
				filepath.Join(local, "Microsoft", "WinGet", "Links", "blender.exe"),
				filepath.Join(local, "Microsoft", "WinGet", "Packages", "BlenderFoundation.Blender*", "blender.exe"),
				filepath.Join(local, "Microsoft", "WinGet", "Packages", "BlenderFoundation.Blender*", "*", "blender.exe"),
				filepath.Join(local, "Microsoft", "WinGet", "Packages", "BlenderFoundation.Blender*", "*", "*", "blender.exe"))
		}
		if home := os.Getenv("USERPROFILE"); home != "" {
			patterns = append(patterns, filepath.Join(home, "scoop", "apps", "blender", "current", "blender.exe"))
		}
		patterns = append(patterns, `C:\ProgramData\chocolatey\bin\blender.exe`, `C:\tools\blender*\blender.exe`)
		for d := 'C'; d <= 'Z'; d++ {
			drive := string(d) + `:\`
			patterns = append(patterns,
				filepath.Join(drive, "Steam", "steamapps", "common", "Blender", "blender.exe"),
				filepath.Join(drive, "SteamLibrary", "steamapps", "common", "Blender", "blender.exe"),
				filepath.Join(drive, "Program Files", "Blender Foundation", "Blender*", "blender.exe"))
		}
	case "darwin":
		patterns = []string{"/Applications/Blender*.app/Contents/MacOS/Blender", filepath.Join(os.Getenv("HOME"), "Applications", "Blender*.app", "Contents", "MacOS", "Blender")}
	default:
		patterns = []string{"/usr/bin/blender", "/usr/local/bin/blender", "/snap/bin/blender", "/opt/blender*/blender", filepath.Join(os.Getenv("HOME"), ".steam", "steam", "steamapps", "common", "Blender", "blender")}
	}
	var candidates []string
	for _, pattern := range patterns {
		matches, _ := filepath.Glob(pattern)
		for _, match := range matches {
			if info, err := os.Stat(match); err == nil && !info.IsDir() {
				candidates = append(candidates, match)
			}
		}
	}
	if best := pickBestBlenderCandidate(candidates); best != "" {
		return best, nil
	}
	return "", errors.New("cannot find Blender; install Blender 4.2 or newer, or set ATLAS_BLENDER to its executable")
}

func (s *blenderSession) alive() bool {
	if s.cmd == nil || s.done == nil {
		return false
	}
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

// hasLiveSceneFor reports whether a running Blender session already holds a
// non-default user scene for model (or any model when model is empty).
func (s *blenderSession) hasLiveSceneFor(model string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive() || !s.hasScene {
		return false
	}
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return true
	}
	return filepath.ToSlash(trimmed) == s.file
}

func blenderActionRequiresScene(action string) bool {
	switch action {
	case "save", "look", "qa", "stats", "match", "compare":
		return true
	default:
		return false
	}
}

func (s *blenderSession) status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive() {
		msg := "No Blender session is running; the next action starts one."
		if s.recover {
			msg += " It will open the last autosave, because the previous session was stopped mid-request."
		}
		return msg
	}
	return fmt.Sprintf("Blender %s is running (pid %d) for %s; model file %s; %d QA runs this session.",
		s.version, s.cmd.Process.Pid, s.root, cmpString(s.file, "not set"), s.qa.runs)
}

func (s *blenderSession) stop() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive() {
		return "No Blender session was running."
	}
	_, _ = s.request(context.Background(), map[string]any{"action": "quit"}, 10*time.Second)
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		_ = s.cmd.Process.Kill()
	}
	return "Blender session stopped. Save first next time if the scene had unsaved changes; the autosave is in " + BlenderToolsDir + "/live/autosave.blend."
}

func (s *blenderSession) start(ctx context.Context) error {
	if err := InstallBlenderAssets(s.root); err != nil {
		slog.Warn("Failed to install Blender scripts", "error", err)
	}
	bin, err := FindBlender()
	if err != nil {
		return err
	}
	port, err := freePort(ctx)
	if err != nil {
		return err
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return err
	}
	live := filepath.Join(s.root, filepath.FromSlash(BlenderToolsDir), "atlas_blender_live.py")
	args := []string{"--background", "--factory-startup"}
	note := ""
	autosave := filepath.Join(s.root, filepath.FromSlash(BlenderToolsDir), "live", "autosave.blend")
	openedScene := false
	switch {
	case s.recover && fileExists(autosave):
		args = append(args, autosave)
		note = "opened the last autosave"
		openedScene = true
	case s.file != "" && fileExists(resolvePath(s.root, s.file)):
		args = append(args, resolvePath(s.root, s.file))
		openedScene = true
	}
	args = append(args, "--python", live, "--", "--port", strconv.Itoa(port), "--root", s.root, "--parent", strconv.Itoa(os.Getpid()))
	if s.file != "" {
		args = append(args, "--file", s.file)
	}
	// The session outlives the call that starts it.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), bin, args...)
	cmd.Dir = s.root
	cmd.Env = append(os.Environ(), "ATLAS_BLENDER_TOKEN="+hex.EncodeToString(token))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = s.logs
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not start Blender: %w", err)
	}
	done := make(chan struct{})
	ready := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if rest, ok := strings.CutPrefix(line, "ATLAS_BLENDER_READY "); ok {
				select {
				case ready <- rest:
				default:
				}
				continue
			}
			s.logs.add(line)
		}
	}()
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	timer := time.NewTimer(blenderStartTimeout)
	defer timer.Stop()
	select {
	case line := <-ready:
		fields := strings.Fields(line)
		if len(fields) > 1 {
			s.version = fields[1]
		}
	case <-done:
		return fmt.Errorf("the Blender process exited while starting:\n%s", s.logs.tail(25))
	case <-timer.C:
		_ = cmd.Process.Kill()
		return fmt.Errorf("the Blender process did not start within %s:\n%s", blenderStartTimeout, s.logs.tail(25))
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		return ctx.Err()
	}
	s.cmd, s.port, s.token, s.done = cmd, port, hex.EncodeToString(token), done
	s.hasScene = openedScene
	if note != "" {
		s.recovered = true
		s.recover = false
	}
	return nil
}

// blenderReply is the live script's answer.
type blenderReply struct {
	OK    bool           `json:"ok"`
	Text  string         `json:"text"`
	Image string         `json:"image"`
	Data  map[string]any `json:"data"`
}

func (s *blenderSession) request(ctx context.Context, req map[string]any, timeout time.Duration) (blenderReply, error) {
	req["token"] = s.token
	body, err := json.Marshal(req)
	if err != nil {
		return blenderReply{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.port)))
	if err != nil {
		return blenderReply{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	if _, err := conn.Write(append(body, '\n')); err != nil {
		return blenderReply{}, err
	}
	line, err := bufio.NewReaderSize(conn, 1<<20).ReadBytes('\n')
	if ctx.Err() != nil {
		return blenderReply{}, ctx.Err()
	}
	if err != nil && len(line) == 0 {
		return blenderReply{}, err
	}
	var reply blenderReply
	if err := json.Unmarshal(line, &reply); err != nil {
		return blenderReply{}, fmt.Errorf("bad answer from Blender: %w", err)
	}
	return reply, nil
}

func (s *blenderSession) run(ctx context.Context, p BlenderParams) (fantasy.ToolResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if blenderActionRequiresScene(p.Action) {
		targetFile := filepath.ToSlash(strings.TrimSpace(p.File))
		if targetFile == "" {
			targetFile = s.file
		}
		if !s.alive() && !s.recover {
			if targetFile == "" {
				return fantasy.NewTextErrorResponse("no Blender scene is loaded: pass an existing .blend file or run exec first"), nil
			}
			if !fileExists(resolvePath(s.root, targetFile)) {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("Blender model file %q does not exist", targetFile)), nil
			}
		} else if s.alive() {
			if !s.hasScene {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("cannot %s: the Blender scene is still the untouched factory default scene (default Cube); open an existing .blend file or build a model with exec first", p.Action)), nil
			}
			if p.Action != "save" {
				if reqFile := filepath.ToSlash(strings.TrimSpace(p.File)); reqFile != "" && reqFile != s.file && !fileExists(resolvePath(s.root, reqFile)) {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("Blender model file %q does not exist", reqFile)), nil
				}
			}
		}
	}
	if p.File != "" {
		s.file = filepath.ToSlash(p.File)
	}
	started := ""
	if !s.alive() {
		if err := s.start(ctx); err != nil {
			if ctx.Err() != nil {
				return fantasy.ToolResponse{}, ctx.Err()
			}
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		started = fmt.Sprintf("Started Blender %s.", s.version)
		if s.recovered {
			s.recovered = false
			started += " It opened the last autosave, so the scene is as it was up to 20 s after the last successful exec; Python names from before are gone."
		}
		started += "\n"
	}
	req := map[string]any{"action": p.Action}
	setIf := func(key string, ok bool, value any) {
		if ok {
			req[key] = value
		}
	}
	setIf("code", p.Code != "", p.Code)
	setIf("file", p.Path != "" && p.Action == "exec", p.Path)
	setIf("reset", p.Reset, true)
	setIf("views", len(p.Views) > 0, p.Views)
	setIf("mode", p.Mode != "", p.Mode)
	setIf("objects", len(p.Objects) > 0, p.Objects)
	setIf("isolate", p.Isolate, true)
	setIf("glass", p.Glass, true)
	setIf("script", p.Script != "", p.Script)
	setIf("size", p.Size > 0, p.Size)
	setIf("lens", p.Lens > 0, p.Lens)
	setIf("args", p.Args != "", p.Args)
	setIf("glb", p.GLB != "", p.GLB)
	setIf("name", p.Name != "", p.Name)
	setIf("ref", p.Ref != "", p.Ref)
	setIf("azimuth", p.Azimuth != nil, p.Azimuth)
	if s.file != "" {
		req["model"] = s.file
	}
	timeout := blenderDefaultTimeout
	if p.Action == "qa" || p.Action == "match" {
		timeout = 900 * time.Second
	}
	if p.TimeoutSeconds > 0 {
		timeout = min(time.Duration(p.TimeoutSeconds)*time.Second, blenderMaxTimeout)
	}
	reply, err := s.request(ctx, req, timeout)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return fantasy.ToolResponse{}, ctx.Err()
		}
		// A stuck or crashed Blender loses the scene since the last
		// autosave; stop it so the next call starts clean from there.
		if s.alive() {
			_ = s.cmd.Process.Kill()
			<-s.done
		}
		s.recover = true
		msg := fmt.Sprintf("Blender did not answer %s (%v). The session was stopped; the next call starts Blender again from the last autosave (%s/live/autosave.blend, written at most 20 s after each successful exec). Check the code for an endless loop or a very heavy operation, and split it.",
			p.Action, err, BlenderToolsDir)
		if tail := s.logs.tail(15); tail != "" {
			msg += "\nLast Blender output:\n" + tail
		}
		return fantasy.NewTextErrorResponse(started + msg), nil
	}
	text := started + reply.Text
	if p.Action == "qa" && reply.OK {
		text += s.qa.note(reportFailed(reply.Data))
	}
	if !reply.OK {
		return fantasy.NewTextErrorResponse(text), nil
	}
	switch p.Action {
	case "restore":
		s.hasScene = true
	case "exec":
		if changed, ok := reply.Data["changed"].(bool); ok && changed {
			s.hasScene = true
		} else if p.Reset {
			s.hasScene = true
		}
	}
	if reply.Image != "" {
		data, err := os.ReadFile(reply.Image)
		if err == nil {
			resp := fantasy.NewImageResponse(data, "image/png")
			resp.Content = text
			return fantasy.WithResponseMetadata(resp, map[string]any{"image_path": reply.Image, "action": p.Action, "mode": p.Mode}), nil
		}
		text += "\n(The image could not be read: " + err.Error() + ")"
	}
	return fantasy.NewTextResponse(text), nil
}

func reportFailed(data map[string]any) ([]string, bool) {
	report, ok := data["report"].(map[string]any)
	if !ok {
		return nil, false
	}
	if _, isQA := report["ok"]; !isQA {
		return nil, false
	}
	var failed []string
	if list, ok := report["failed"].([]any); ok {
		for _, v := range list {
			if name, ok := v.(string); ok {
				failed = append(failed, name)
			}
		}
	}
	return failed, true
}

// qaTracker follows the QA failures across the runs of a session, so a
// check that keeps failing gets a change of method instead of a tenth
// round of the same tuning.
type qaTracker struct {
	runs    int
	streak  map[string]int
	history []int
	passed  bool
}

// qaStrategies are the changes of method per failing check.
var qaStrategies = []struct{ prefix, advice string }{
	{"silhouette_", "change the sections or profile curves of the region the report names (kit.shape for a smooth regional move, never single vertices); if the hint says the reference is cropped or shifted, fix the reference instead"},
	{"surface_fair", "look at the region with mode zebra; rebuild its sections or relax it (kit.relax) instead of moving more vertices"},
	{"lights_shaped", "rebuild the light with kit.light_unit, which cuts the opening, builds the housing and fits the lens to the body surface"},
	{"parts_seated", "rebuild glass and lights with kit.surface_patch / kit.light_unit so they sit in openings, and seat small parts with kit.seat"},
	{"no_floating_parts", "seat each named part on the body with kit.seat(part, body) and check it with look objects=[part]"},
	{"parts_visible", "a part buried inside another is invisible: move it out with kit.seat or delete it"},
	{"no_z_fighting", "two surfaces share a plane: offset one by 0.5-2 mm or delete the hidden one"},
	{"no_degenerate_faces", "merge by distance and dissolve degenerate faces in the named objects, or rebuild them with even segment spacing"},
	{"wheels_on_ground", "place the wheels with kit.place_wheel, which puts the tyre bottom at z = 0"},
	{"dimensions", "scale along the axis the report names, or fix the profile, then apply the scale"},
	{"smooth_shading", "shade the named objects smooth with an angle limit (kit.shade_smooth) and add bevels to hard edges"},
}

func strategyFor(check string) string {
	for _, s := range qaStrategies {
		if strings.HasPrefix(check, s.prefix) {
			return s.advice
		}
	}
	return "read its detail, view the evidence image, and change the method rather than the same numbers"
}

func (t *qaTracker) note(failed []string, ok bool) string {
	if !ok {
		return ""
	}
	t.runs++
	if t.streak == nil {
		t.streak = map[string]int{}
	}
	for name := range t.streak {
		if !slices.Contains(failed, name) {
			delete(t.streak, name)
		}
	}
	for _, name := range failed {
		t.streak[name]++
	}
	t.history = append(t.history, len(failed))
	if len(failed) == 0 {
		t.passed = true
		return ""
	}
	var stuck []string
	worst := 0
	for _, name := range failed {
		if n := t.streak[name]; n >= 3 {
			stuck = append(stuck, name)
			worst = max(worst, n)
		}
	}
	var b strings.Builder
	if len(stuck) > 0 {
		sort.Strings(stuck)
		fmt.Fprintf(&b, "\n\nStalled: %s failed %d QA runs in a row.", strings.Join(stuck, ", "), worst)
		switch {
		case worst >= 8:
			b.WriteString(" Stop working on these checks: finish the rest, then report them as open with the last numbers and the overlay, unless the user asks for more.")
		case worst >= 5:
			b.WriteString(" Tuning has not worked. Checkpoint, then compare the model with the reference photo (action compare) and name the cause in the region; restore the last good checkpoint if the model got worse.")
		default:
			b.WriteString(" Do not repeat the same change. For each:")
		}
		if worst < 8 {
			for _, name := range stuck {
				fmt.Fprintf(&b, "\n- %s: %s.", name, strategyFor(name))
			}
		}
	}
	if n := len(t.history); n >= 4 && t.history[n-1] >= t.history[n-4] && len(stuck) == 0 {
		fmt.Fprintf(&b, "\n\nNo progress: %d checks fail now, %d did three QA runs ago. Fix one check at a time, largest error first, and look at the result before the next QA run.", t.history[n-1], t.history[n-4])
	}
	return b.String()
}

// lineRing keeps the last lines Blender printed.
type lineRing struct {
	mu    sync.Mutex
	lines []string
	limit int
	part  []byte
}

func newLineRing(limit int) *lineRing { return &lineRing{limit: limit} }

func (r *lineRing) add(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, line)
	if len(r.lines) > r.limit {
		r.lines = r.lines[len(r.lines)-r.limit:]
	}
}

// Write takes stderr; complete lines go into the ring.
func (r *lineRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	r.part = append(r.part, p...)
	var lines []string
	for {
		i := bytes.IndexByte(r.part, '\n')
		if i < 0 {
			break
		}
		lines = append(lines, strings.TrimRight(string(r.part[:i]), "\r"))
		r.part = r.part[i+1:]
	}
	if len(r.part) > 8<<10 {
		r.part = r.part[len(r.part)-8<<10:]
	}
	r.mu.Unlock()
	for _, l := range lines {
		r.add(l)
	}
	return len(p), nil
}

func (r *lineRing) tail(n int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	start := max(0, len(r.lines)-n)
	return strings.Join(r.lines[start:], "\n")
}

func freePort(ctx context.Context) (int, error) {
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func cmpString(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func clipText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "\n..."
}
