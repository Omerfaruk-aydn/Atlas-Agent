package tools

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/verify3d"
)

//go:embed verify_3d.md
var verify3DDescription string

// Verify3DToolName is the 3D visual-geometric verification tool.
const Verify3DToolName = "verify_3d"

// Verify3DParams is the input of verify_3d.
type Verify3DParams struct {
	Action   string   `json:"action" enum:"check,render,accept,report" description:"check measures the model, evaluates the spec and compares renders with the baseline; render does only the renders; accept makes the latest renders the baseline; report reads the latest report."`
	Model    string   `json:"model,omitempty" description:"The model file (.gltf, .glb, .stl, .obj) relative to the project. With source blender, the model .blend (set it once; the Blender session remembers it)."`
	ID       string   `json:"id,omitempty" description:"Name of the run folder under .atlas/3d-verify. Defaults to the spec name or the model file name."`
	Source   string   `json:"source,omitempty" enum:"file,blender" description:"file (default) reads the model file; blender exports the live Blender scene to a .glb first and renders it with Blender."`
	Spec     string   `json:"spec,omitempty" description:"The 3D spec as inline JSON or YAML (dimensions, max_triangles, watertight, required_parts, symmetry, visual ...)."`
	SpecPath string   `json:"spec_path,omitempty" description:"A spec file (.json, .yaml) in the project, instead of inline spec."`
	Views    []string `json:"views,omitempty" description:"Views to render: front, back, side, left, top, bottom, iso, iso_back. Default front, side, top, iso."`
	Size     int      `json:"size,omitempty" description:"Width and height of each view in pixels, 64-2048 (default 512)."`
	Renderer string   `json:"renderer,omitempty" enum:"auto,native" description:"auto renders with Blender for source blender and with the built-in rasterizer otherwise; native always uses the built-in rasterizer."`
	Visual   *bool    `json:"visual,omitempty" description:"check: false skips the renders and compares geometry only."`
	Force    bool     `json:"force,omitempty" description:"accept: accept although a geometry check fails."`
	Format   string   `json:"format,omitempty" enum:"summary,markdown,json" description:"report: how to print the report (default summary)."`
}

// verify3DMu serializes runs, which share one store folder per id.
var verify3DMu sync.Mutex

// NewVerify3DTool builds verify_3d for the project at workingDir.
func NewVerify3DTool(workingDir string) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		Verify3DToolName,
		verify3DDescription,
		func(ctx context.Context, p Verify3DParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			verify3DMu.Lock()
			defer verify3DMu.Unlock()
			resp, err := runVerify3D(ctx, workingDir, p)
			if err != nil {
				if ctx.Err() != nil {
					return fantasy.ToolResponse{}, ctx.Err()
				}
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return resp, nil
		},
	)
}

func runVerify3D(ctx context.Context, root string, p Verify3DParams) (fantasy.ToolResponse, error) {
	store := verify3d.Store{Root: root}
	switch strings.TrimSpace(p.Action) {
	case "report":
		return verify3DReport(store, p)
	case "accept":
		id, err := verify3DID(store, p, nil)
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		b, err := store.Accept(id, p.Force, time.Now())
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		return fantasy.NewTextResponse(fmt.Sprintf("Accepted run %d of %s as the baseline (%s renders, %d views: %s). Later runs are compared with it.",
			b.Run, id, b.Renderer, len(b.Views), strings.Join(b.Views, ", "))), nil
	case "check", "render":
	default:
		return fantasy.ToolResponse{}, fmt.Errorf("unknown action %q (use check, render, accept or report)", p.Action)
	}

	spec, err := verify3DSpec(store, p)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	in := verify3d.Input{Store: store, Spec: spec, Views: p.Views, Size: p.Size, Mode: verify3d.ModeCheck, NoVisual: p.Visual != nil && !*p.Visual, Source: "file"}
	if p.Action == "render" {
		in.Mode = verify3d.ModeRender
	}
	if p.Size != 0 && (p.Size < 64 || p.Size > 2048) {
		return fantasy.ToolResponse{}, errors.New("size must be between 64 and 2048")
	}

	switch p.Source {
	case "", "file":
		if strings.TrimSpace(p.Model) == "" {
			return fantasy.ToolResponse{}, errors.New("model is required: the .gltf, .glb, .stl or .obj file to verify")
		}
		in.ModelPath = resolvePath(root, p.Model)
		if !verify3d.SupportedExt(in.ModelPath) {
			return fantasy.ToolResponse{}, fmt.Errorf("%s is not a .gltf, .glb, .stl or .obj file; for a .blend use source blender", p.Model)
		}
		in.ID = verify3DIDOr(p, spec, in.ModelPath)
	case "blender":
		id := verify3DIDOr(p, spec, firstNonBlank(p.Model, "blender-scene"))
		in.ID = id
		session := blenderSessionFor(root)
		model := strings.TrimSpace(p.Model)
		if model != "" {
			if !strings.HasSuffix(strings.ToLower(model), ".blend") {
				return fantasy.ToolResponse{}, fmt.Errorf("%s is not a .blend file; use source file for .gltf, .glb, .stl or .obj", model)
			}
			if !fileExists(resolvePath(root, model)) && !session.hasLiveSceneFor(model) {
				return fantasy.ToolResponse{}, fmt.Errorf("blender model file %q does not exist", model)
			}
		} else if !session.hasLiveSceneFor("") {
			return fantasy.ToolResponse{}, errors.New("no active Blender scene and no .blend model specified")
		}
		export := filepath.ToSlash(filepath.Join(verify3d.StoreDir, id, "blender_export.glb"))
		saveArgs := BlenderParams{Action: "save", GLB: export}
		if model != "" {
			saveArgs.File = model
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(export))), 0o755); err != nil {
			return fantasy.ToolResponse{}, err
		}
		saved, err := session.run(ctx, saveArgs)
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		if saved.IsError {
			return fantasy.ToolResponse{}, fmt.Errorf("the Blender scene could not be exported: %s", saved.Content)
		}
		in.ModelPath = filepath.Join(root, filepath.FromSlash(export))
		in.Source = "blender"
		if p.Renderer != "native" {
			in.RendererName = "blender"
			in.ExternalRender = func(view string, size int) (image.Image, error) {
				return blenderView(ctx, session, view, size)
			}
		}
	default:
		return fantasy.ToolResponse{}, fmt.Errorf("unknown source %q (use file or blender)", p.Source)
	}
	if err := ctx.Err(); err != nil {
		return fantasy.ToolResponse{}, err
	}

	rep, err := verify3d.Run(in)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	text := rep.Summary() + fmt.Sprintf("\nReport: %s (json: %s)", rep.ReportMarkdown, rep.ReportJSON)
	if rep.Sheet != "" {
		text += fmt.Sprintf("\nViews (%s, left to right, top to bottom): %s. Sheet: %s", rep.Renderer, strings.Join(rep.Views, ", "), rep.Sheet)
	}
	if rep.DiffSheet != "" {
		text += "\nDiffs against the baseline: " + rep.DiffSheet
	}
	if rep.Verdict == "pass" {
		text += "\nWhen the pictures show what you intend, run accept to make them the baseline."
	}
	meta := map[string]any{"id": rep.ID, "run": rep.Run, "verdict": rep.Verdict, "failed": rep.FailedIDs(), "report": rep.ReportJSON, "sheet": rep.Sheet}
	if rep.Sheet != "" {
		if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rep.Sheet))); err == nil {
			resp := fantasy.NewImageResponse(data, "image/png")
			resp.Content = text
			return fantasy.WithResponseMetadata(resp, meta), nil
		}
	}
	return fantasy.WithResponseMetadata(fantasy.NewTextResponse(text), meta), nil
}

func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func verify3DIDOr(p Verify3DParams, spec *verify3d.Spec, modelPath string) string {
	if id := verify3d.SanitizeID(p.ID); id != "" {
		return id
	}
	return verify3d.DefaultID(spec, modelPath)
}

// verify3DID resolves the run id for accept and report.
func verify3DID(store verify3d.Store, p Verify3DParams, spec *verify3d.Spec) (string, error) {
	if id := verify3d.SanitizeID(p.ID); id != "" {
		return id, nil
	}
	if strings.TrimSpace(p.Model) != "" {
		return verify3d.DefaultID(spec, p.Model), nil
	}
	ids := verify3DIDs(store)
	if len(ids) == 1 {
		return ids[0], nil
	}
	if len(ids) == 0 {
		return "", errors.New("there are no verification runs yet: run check first")
	}
	return "", fmt.Errorf("id is required; existing runs: %s", strings.Join(ids, ", "))
}

func verify3DIDs(store verify3d.Store) []string {
	entries, err := os.ReadDir(filepath.Join(store.Root, filepath.FromSlash(verify3d.StoreDir)))
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids
}

func verify3DSpec(store verify3d.Store, p Verify3DParams) (*verify3d.Spec, error) {
	switch {
	case strings.TrimSpace(p.Spec) != "":
		return verify3d.ParseSpec([]byte(p.Spec))
	case strings.TrimSpace(p.SpecPath) != "":
		return verify3d.LoadSpec(resolvePath(store.Root, p.SpecPath))
	}
	// Reuse the spec of the last run of this id.
	id := verify3d.SanitizeID(p.ID)
	if id == "" && strings.TrimSpace(p.Model) != "" {
		id = verify3d.DefaultID(nil, p.Model)
	}
	if id == "" {
		return nil, nil
	}
	spec, err := store.LoadSpec(id)
	if err != nil {
		return nil, nil
	}
	return spec, nil
}

func verify3DReport(store verify3d.Store, p Verify3DParams) (fantasy.ToolResponse, error) {
	if verify3d.SanitizeID(p.ID) == "" && strings.TrimSpace(p.Model) == "" {
		ids := verify3DIDs(store)
		if len(ids) == 0 {
			return fantasy.NewTextResponse("There are no verification runs yet."), nil
		}
		var b strings.Builder
		b.WriteString("Verification runs:\n")
		for _, id := range ids {
			line := "- " + id
			if r, err := store.LoadReport(id); err == nil {
				line += fmt.Sprintf(": run %d, %s (%d failed)", r.Run, strings.ToUpper(r.Verdict), r.Failed)
			}
			b.WriteString(line + "\n")
		}
		return fantasy.NewTextResponse(strings.TrimRight(b.String(), "\n")), nil
	}
	id, err := verify3DID(store, p, nil)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	rep, err := store.LoadReport(id)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	switch p.Format {
	case "markdown":
		return fantasy.NewTextResponse(rep.Markdown()), nil
	case "json":
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		return fantasy.NewTextResponse(string(data)), nil
	}
	return fantasy.NewTextResponse(rep.Summary() + "\nReport: " + rep.ReportMarkdown), nil
}

// blenderSessionFor returns the project's Blender session, creating the
// record (not the process) when none exists yet.
func blenderSessionFor(root string) *blenderSession {
	value, _ := blenderSessions.LoadOrStore(root, &blenderSession{root: root, logs: newLineRing(blenderLogLines)})
	return value.(*blenderSession)
}

// blenderViews maps the canonical view names to the live script's.
var blenderViews = map[string]string{
	"front": "front", "back": "rear", "side": "side", "left": "side_l",
	"top": "top", "bottom": "bottom", "iso": "front34", "iso_back": "rear34",
}

// blenderView renders one canonical view in the live Blender session.
func blenderView(ctx context.Context, s *blenderSession, view string, size int) (image.Image, error) {
	name, ok := blenderViews[view]
	if !ok {
		return nil, fmt.Errorf("view %q has no Blender camera", view)
	}
	resp, err := s.run(ctx, BlenderParams{Action: "look", Views: []string{name}, Mode: "solid", Size: size})
	if err != nil {
		return nil, err
	}
	if resp.IsError {
		return nil, errors.New(resp.Content)
	}
	if len(resp.Data) == 0 {
		return nil, errors.New("Blender returned no image: " + resp.Content)
	}
	return verify3d.DecodeImage(resp.Data)
}
