package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/stretchr/testify/require"
)

func newSkillTool(t *testing.T, builtins ...*skills.Skill) (fantasy.AgentTool, SkillDirs) {
	t.Helper()
	dir := t.TempDir()
	dirs := SkillDirs{
		Root:    dir,
		Project: filepath.Join(dir, "project"),
		User:    filepath.Join(dir, "user"),
	}
	return NewSkillManageTool(dirs, builtins, permission.NewPermissionService(t.TempDir(), true, nil)), dirs
}

func TestExportCinematic(t *testing.T) {
	t.Parallel()
	tool, dirs := newSkillTool(t)
	info := tool.Info()
	require.Equal(t, SkillManageToolName, info.Name)
	schema, err := json.Marshal(info.Parameters)
	require.NoError(t, err)
	require.Contains(t, string(schema), `"dest"`)
	require.Contains(t, string(schema), "export-cinematic")
	p := SkillManageParams{Action: "export-cinematic", Scope: "project", Name: "threejs-worlds", Dest: "film"}
	res := runSkill(t, tool, p)
	require.False(t, res.IsError, res.Content)
	const source = "builtin/threejs-worlds/assets/cinematic"
	count := 0
	err = fs.WalkDir(skills.BuiltinFS(), source, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		count++
		want, err := fs.ReadFile(skills.BuiltinFS(), name)
		require.NoError(t, err)
		got, err := os.ReadFile(filepath.Join(dirs.Root, "film", filepath.FromSlash(strings.TrimPrefix(name, source+"/"))))
		require.NoError(t, err)
		require.Equal(t, want, got)
		return nil
	})
	require.NoError(t, err)
	require.Positive(t, count)
	for _, name := range []string{"camera.mjs", "runtime.mjs", "qa.mjs", "showcase.mjs", "index.html", "capture.mjs", "surfaces.mjs", "surfaces.md", "asset-library.mjs", "asset-studio.html", "asset-studio.mjs", "forest.mjs", "river-bank.mjs"} {
		require.FileExists(t, filepath.Join(dirs.Root, "film", name))
	}
	for _, name := range []string{"manifest.json", "water-wheel-lod0.glb", "water-wheel-lod1.glb", "water-wheel-lod2.glb"} {
		require.FileExists(t, filepath.Join(dirs.Root, "film", "assets", "water-wheel", name))
	}
	for _, name := range []string{"manifest.json", "rock-0.glb", "rock-1.glb", "rock-2.glb"} {
		require.FileExists(t, filepath.Join(dirs.Root, "film", "assets", "river-rocks", name))
	}
	vendor := filepath.Join(dirs.Root, "film", "third_party", "three")
	manifest, err := os.ReadFile(filepath.Join(vendor, "INTEGRITY.txt"))
	require.NoError(t, err)
	checked := 0
	for _, line := range strings.Split(string(manifest), "\n") {
		hash, name, ok := strings.Cut(strings.TrimSpace(line), "  ")
		if !ok || len(hash) != 64 {
			continue
		}
		content, err := os.ReadFile(filepath.Join(vendor, filepath.FromSlash(name)))
		require.NoError(t, err)
		require.Equal(t, hash, fmt.Sprintf("%x", sha256.Sum256(content)))
		checked++
	}
	require.Equal(t, 9, checked)
	index, err := os.ReadFile(filepath.Join(dirs.Root, "film", "index.html"))
	require.NoError(t, err)
	require.Contains(t, string(index), "./third_party/three/build/three.module.js")
	require.NotContains(t, string(index), "https://cdn")
	sentinel := filepath.Join(dirs.Root, "film", "keep.txt")
	require.NoError(t, os.WriteFile(sentinel, []byte("keep"), 0o644))
	require.True(t, runSkill(t, tool, p).IsError)
	data, err := os.ReadFile(sentinel)
	require.NoError(t, err)
	require.Equal(t, "keep", string(data))
	p.Dest = "../escape"
	require.True(t, runSkill(t, tool, p).IsError)
	p.Dest = filepath.Join(t.TempDir(), "absolute")
	require.True(t, runSkill(t, tool, p).IsError)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dirs.Root, "link")); err == nil {
		p.Dest = filepath.Join("link", "film")
		require.True(t, runSkill(t, tool, p).IsError)
		require.NoDirExists(t, filepath.Join(outside, "film"))
	}
}

func TestExportCinematicRequiresPermission(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	perms := permission.NewPermissionService(dir, false, nil)
	tool := NewSkillManageTool(SkillDirs{Root: dir}, nil, perms)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	events := perms.Subscribe(ctx)
	go func() {
		for event := range events {
			perms.Deny(event.Payload)
		}
	}()
	input, err := json.Marshal(SkillManageParams{Action: "export-cinematic", Scope: "project", Name: "threejs-worlds", Dest: "film"})
	require.NoError(t, err)
	res, err := tool.Run(context.WithValue(ctx, SessionIDContextKey, "s"), fantasy.ToolCall{ID: "c", Name: SkillManageToolName, Input: string(input)})
	require.NoError(t, err)
	require.True(t, res.IsError)
	require.NoDirExists(t, filepath.Join(dir, "film"))
}

func TestExportCinematicBlenderAvailability(t *testing.T) {
	t.Parallel()
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			tool := NewSkillManageTool(SkillDirs{Root: dir}, nil, permission.NewPermissionService(t.TempDir(), true, nil), func() bool { return enabled })
			result := runSkill(t, tool, SkillManageParams{Action: "export-cinematic", Scope: "project", Name: "threejs-worlds", Dest: "film"})
			require.False(t, result.IsError, result.Content)
			for _, name := range []string{"atlas_asset_pipeline.py", "atlas_normal_bake.py", "atlas_pbr_materials.py", "atlas_modeling.py", "atlas_photogrammetry.py", "atlas_photogrammetry_import.py", "atlas_photogrammetry_fixture.py", "atlas_bake_maps_fixture.py", "atlas_river_rocks.py", "photogrammetry.md", "test_modeling.py", "test_photogrammetry.py", "test_bake_maps.py", "test_river_rocks.py"} {
				target := filepath.Join(dir, "film", "blender", name)
				if !enabled {
					require.NoFileExists(t, target)
					continue
				}
				want, err := fs.ReadFile(skills.BuiltinFS(), "builtin/blender-modeling/assets/"+name)
				require.NoError(t, err)
				got, err := os.ReadFile(target)
				require.NoError(t, err)
				require.Equal(t, want, got)
			}
		})
	}
}

func runSkill(t *testing.T, tool fantasy.AgentTool, params SkillManageParams) fantasy.ToolResponse {
	t.Helper()

	input, err := json.Marshal(params)
	require.NoError(t, err)

	res, err := tool.Run(
		context.WithValue(t.Context(), SessionIDContextKey, "test-session"),
		fantasy.ToolCall{ID: "test-call", Name: SkillManageToolName, Input: string(input)},
	)
	require.NoError(t, err)
	return res
}

func TestSkillManageWritesADiscoverableSkill(t *testing.T) {
	t.Parallel()
	tool, dirs := newSkillTool(t)

	res := runSkill(t, tool, SkillManageParams{
		Action:       "create",
		Scope:        "project",
		Name:         "release-checklist",
		Description:  "Use when cutting a release.",
		Instructions: "Run the tests before tagging.",
	})

	require.False(t, res.IsError)
	require.Contains(t, res.Content, "next session")

	found := skills.Discover([]string{dirs.Project})
	require.Len(t, found, 1)
	require.Equal(t, "release-checklist", found[0].Name)
	require.Equal(t, "Run the tests before tagging.", found[0].Instructions)
}

func TestSkillManageWontOverwriteBlindly(t *testing.T) {
	t.Parallel()
	tool, _ := newSkillTool(t)

	params := SkillManageParams{
		Action: "create", Scope: "user", Name: "a-skill",
		Description: "d", Instructions: "b",
	}
	require.False(t, runSkill(t, tool, params).IsError)

	res := runSkill(t, tool, params)
	require.True(t, res.IsError)
	require.Contains(t, res.Content, "use update to rewrite it")
}

func TestSkillManageUpdateNeedsSomethingToUpdate(t *testing.T) {
	t.Parallel()
	tool, _ := newSkillTool(t)

	res := runSkill(t, tool, SkillManageParams{
		Action: "update", Scope: "project", Name: "never-written",
		Description: "d", Instructions: "b",
	})

	require.True(t, res.IsError)
	require.Contains(t, res.Content, "use create to write a new one")
}

func TestSkillManageRefusesToShadowABuiltin(t *testing.T) {
	t.Parallel()
	tool, dirs := newSkillTool(t, &skills.Skill{Name: "atlas-config", Builtin: true})

	res := runSkill(t, tool, SkillManageParams{
		Action: "create", Scope: "project", Name: "atlas-config",
		Description: "d", Instructions: "b",
	})

	require.True(t, res.IsError)
	require.Contains(t, res.Content, "built in")
	require.NoDirExists(t, filepath.Join(dirs.Project, "atlas-config"))
}

func TestSkillManageInsistsOnADescription(t *testing.T) {
	t.Parallel()
	tool, _ := newSkillTool(t)

	res := runSkill(t, tool, SkillManageParams{
		Action: "create", Scope: "project", Name: "no-description", Instructions: "b",
	})

	require.True(t, res.IsError)
	require.Contains(t, res.Content, "before deciding to load the skill")
}

func TestSkillManageRejectsAnUnknownScope(t *testing.T) {
	t.Parallel()
	tool, _ := newSkillTool(t)

	res := runSkill(t, tool, SkillManageParams{
		Action: "create", Scope: "everywhere", Name: "x", Description: "d", Instructions: "b",
	})

	require.True(t, res.IsError)
	require.Contains(t, res.Content, "unknown scope")
}

func TestSkillManageDelete(t *testing.T) {
	t.Parallel()
	tool, dirs := newSkillTool(t)

	require.False(t, runSkill(t, tool, SkillManageParams{
		Action: "create", Scope: "project", Name: "short-lived",
		Description: "d", Instructions: "b",
	}).IsError)

	res := runSkill(t, tool, SkillManageParams{Action: "delete", Scope: "project", Name: "short-lived"})
	require.False(t, res.IsError)
	require.NoDirExists(t, filepath.Join(dirs.Project, "short-lived"))
}

func TestSkillManageAsksBeforeWriting(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dirs := SkillDirs{Project: filepath.Join(dir, "project"), User: filepath.Join(dir, "user")}
	permissions := permission.NewPermissionService(t.TempDir(), false, nil)
	tool := NewSkillManageTool(dirs, nil, permissions)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	events := permissions.Subscribe(ctx)

	var (
		mu   sync.Mutex
		seen []permission.PermissionRequest
		done = make(chan struct{})
	)
	go func() {
		defer close(done)
		for event := range events {
			mu.Lock()
			seen = append(seen, event.Payload)
			mu.Unlock()
			permissions.Deny(event.Payload)
		}
	}()

	input, err := json.Marshal(SkillManageParams{
		Action: "create", Scope: "project", Name: "denied-skill",
		Description: "d", Instructions: "b",
	})
	require.NoError(t, err)

	res, err := tool.Run(context.WithValue(ctx, SessionIDContextKey, "s"), fantasy.ToolCall{
		ID: "c", Name: SkillManageToolName, Input: string(input),
	})
	require.NoError(t, err)
	cancel()
	<-done

	require.True(t, res.IsError)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, seen, 1)
	params, ok := seen[0].Params.(SkillManagePermissionParams)
	require.True(t, ok)
	require.Empty(t, params.OldContent)
	require.Contains(t, params.NewContent, "denied-skill")

	_, statErr := os.Stat(filepath.Join(dirs.Project, "denied-skill"))
	require.True(t, os.IsNotExist(statErr), "denied means nothing on disk")
}

func TestSkillManagePatchesOnlyThePart(t *testing.T) {
	t.Parallel()
	tool, dirs := newSkillTool(t)

	require.False(t, runSkill(t, tool, SkillManageParams{
		Action: "create", Scope: "project", Name: "deploy-steps",
		Description:  "Use when deploying.",
		Instructions: "1. Build.\n2. Run the old script.\n3. Verify.",
	}).IsError)

	res := runSkill(t, tool, SkillManageParams{
		Action: "patch", Scope: "project", Name: "deploy-steps",
		Old: "Run the old script.", New: "Run deploy.sh.",
	})
	require.False(t, res.IsError)

	found := skills.Discover([]string{dirs.Project})
	require.Len(t, found, 1)
	require.Contains(t, found[0].Instructions, "Run deploy.sh.")
	require.NotContains(t, found[0].Instructions, "Run the old script.")
	require.Equal(t, "Use when deploying.", found[0].Description, "patch does not touch the description")
}

func TestSkillManagePatchNeedsAnExistingSkill(t *testing.T) {
	t.Parallel()
	tool, _ := newSkillTool(t)

	res := runSkill(t, tool, SkillManageParams{
		Action: "patch", Scope: "project", Name: "never-written", Old: "a", New: "b",
	})

	require.True(t, res.IsError)
	require.Contains(t, res.Content, "no skill named")
}

func TestSkillManagePatchRequiresAUniqueMatch(t *testing.T) {
	t.Parallel()
	tool, _ := newSkillTool(t)

	require.False(t, runSkill(t, tool, SkillManageParams{
		Action: "create", Scope: "project", Name: "ambiguous",
		Description: "d", Instructions: "dup dup",
	}).IsError)

	res := runSkill(t, tool, SkillManageParams{
		Action: "patch", Scope: "project", Name: "ambiguous", Old: "dup", New: "x",
	})
	require.True(t, res.IsError)
	require.Contains(t, res.Content, "more than once")
}
