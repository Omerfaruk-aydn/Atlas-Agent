package tools

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

const (
	// Assets3DToolName searches and downloads CC0 3D models, PBR textures, and
	// HDRI environments from Poly Haven into the project workspace.
	Assets3DToolName = "assets_3d"

	defaultPolyHavenAPIBase = "https://api.polyhaven.com"
	maxAssets3DResults      = 15
	maxAssets3DDownloadSize = 100 << 20 // 100 MiB per file safety cap
)

//go:embed assets_3d.md
var assets3DDescription string

type Assets3DParams struct {
	Action     string `json:"action" enum:"search,info,download" description:"search finds CC0 HDRIs, PBR textures, or 3D models; info inspects available resolutions/formats for an asset ID; download fetches the files into the project."`
	Type       string `json:"type,omitempty" enum:"all,hdris,textures,models" description:"search: asset type filter (default all)."`
	Query      string `json:"query,omitempty" description:"search: keyword filter matched against asset ID, name, categories, and tags (e.g. 'studio', 'limestone', 'pine', 'coastal')."`
	AssetID    string `json:"asset_id,omitempty" description:"info/download: exact Poly Haven asset ID from search results."`
	Resolution string `json:"resolution,omitempty" description:"download: target resolution (1k, 2k, 4k). Default 2k."`
	Format     string `json:"format,omitempty" description:"download: optional format preference (e.g. hdr, exr, gltf, jpg, png)."`
	Dest       string `json:"dest,omitempty" description:"download: relative destination directory inside the workspace. Defaults to assets/3d/<asset_id>."`
	Limit      int    `json:"limit,omitempty" description:"search: maximum results (1-15, default 8)."`
}

type Assets3DOptions struct {
	BaseURL string
	Client  *http.Client
}

type polyHavenAssetMeta struct {
	Name          string   `json:"name"`
	Type          int      `json:"type"` // 0=hdri, 1=texture, 2=model
	Categories    []string `json:"categories"`
	Tags          []string `json:"tags"`
	DownloadCount int      `json:"download_count"`
}

type polyHavenFileRef struct {
	URL     string                         `json:"url"`
	Size    int64                          `json:"size"`
	Include map[string]polyHavenSubInclude `json:"include,omitempty"`
}

type polyHavenSubInclude struct {
	URL  string `json:"url"`
	Size int64  `json:"size"`
}

func NewAssets3DTool(workingDir string, opts *Assets3DOptions) fantasy.AgentTool {
	baseURL := defaultPolyHavenAPIBase
	var client *http.Client
	if opts != nil {
		if opts.BaseURL != "" {
			baseURL = strings.TrimRight(opts.BaseURL, "/")
		}
		client = opts.Client
	}
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}

	return fantasy.NewAgentTool(
		Assets3DToolName,
		assets3DDescription,
		func(ctx context.Context, params Assets3DParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			switch strings.ToLower(strings.TrimSpace(params.Action)) {
			case "search":
				return runAssets3DSearch(ctx, client, baseURL, params)
			case "info":
				return runAssets3DInfo(ctx, client, baseURL, params)
			case "download":
				return runAssets3DDownload(ctx, client, baseURL, workingDir, params)
			default:
				return fantasy.NewTextErrorResponse("action must be one of: search, info, download"), nil
			}
		},
	)
}

func runAssets3DSearch(ctx context.Context, client *http.Client, baseURL string, params Assets3DParams) (fantasy.ToolResponse, error) {
	assetType := cmp.Or(strings.ToLower(strings.TrimSpace(params.Type)), "all")
	u := baseURL + "/assets"
	if assetType != "all" {
		u += "?t=" + url.QueryEscape(assetType)
	}
	body, err := fetchAssets3DJSON(ctx, client, u)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}

	var raw map[string]polyHavenAssetMeta
	if err := json.Unmarshal(body, &raw); err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to parse Poly Haven asset list: %v", err)), nil
	}

	terms := strings.Fields(strings.ToLower(strings.TrimSpace(params.Query)))
	type matchItem struct {
		ID            string   `json:"id"`
		Name          string   `json:"name"`
		Type          string   `json:"type"`
		Categories    []string `json:"categories,omitempty"`
		Tags          []string `json:"tags,omitempty"`
		DownloadCount int      `json:"download_count"`
	}
	matches := make([]matchItem, 0, len(raw))
	for id, meta := range raw {
		haystack := strings.ToLower(id + " " + meta.Name + " " + strings.Join(meta.Categories, " ") + " " + strings.Join(meta.Tags, " "))
		matched := true
		for _, term := range terms {
			if !strings.Contains(haystack, term) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		matches = append(matches, matchItem{
			ID:            id,
			Name:          meta.Name,
			Type:          polyHavenTypeLabel(meta.Type),
			Categories:    meta.Categories,
			Tags:          meta.Tags,
			DownloadCount: meta.DownloadCount,
		})
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].DownloadCount != matches[j].DownloadCount {
			return matches[i].DownloadCount > matches[j].DownloadCount
		}
		return matches[i].ID < matches[j].ID
	})

	limit := params.Limit
	if limit <= 0 {
		limit = 8
	}
	if limit > maxAssets3DResults {
		limit = maxAssets3DResults
	}
	total := len(matches)
	if len(matches) > limit {
		matches = matches[:limit]
	}

	out, _ := json.MarshalIndent(map[string]any{
		"total_matches": total,
		"results":       matches,
		"next":          "Call assets_3d with action='info' or action='download' and asset_id='<id>'.",
	}, "", "  ")
	return fantasy.NewTextResponse(string(out)), nil
}

func runAssets3DInfo(ctx context.Context, client *http.Client, baseURL string, params Assets3DParams) (fantasy.ToolResponse, error) {
	id := strings.TrimSpace(params.AssetID)
	if id == "" {
		return fantasy.NewTextErrorResponse("asset_id is required for info"), nil
	}
	body, err := fetchAssets3DJSON(ctx, client, baseURL+"/files/"+url.PathEscape(id))
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	var tree map[string]any
	if err := json.Unmarshal(body, &tree); err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to parse asset files: %v", err)), nil
	}
	summary := map[string]any{"asset_id": id, "channels": map[string][]string{}}
	channels := summary["channels"].(map[string][]string)
	for ch, v := range tree {
		resMap, ok := v.(map[string]any)
		if !ok {
			continue
		}
		var res []string
		for r := range resMap {
			res = append(res, r)
		}
		sort.Strings(res)
		channels[ch] = res
	}
	out, _ := json.MarshalIndent(summary, "", "  ")
	return fantasy.NewTextResponse(string(out)), nil
}

func runAssets3DDownload(ctx context.Context, client *http.Client, baseURL, workingDir string, params Assets3DParams) (fantasy.ToolResponse, error) {
	id := strings.TrimSpace(params.AssetID)
	if id == "" {
		return fantasy.NewTextErrorResponse("asset_id is required for download"), nil
	}
	if strings.ContainsAny(id, `/\..`) && strings.Contains(id, "..") {
		return fantasy.NewTextErrorResponse("invalid asset_id"), nil
	}
	res := cmp.Or(strings.ToLower(strings.TrimSpace(params.Resolution)), "2k")
	prefFmt := strings.ToLower(strings.TrimSpace(params.Format))

	destDir := strings.TrimSpace(params.Dest)
	if destDir == "" {
		destDir = filepath.Join("assets", "3d", id)
	}
	if !filepath.IsAbs(destDir) {
		destDir = filepath.Join(workingDir, destDir)
	}
	absRoot, _ := filepath.Abs(workingDir)
	absDest, _ := filepath.Abs(destDir)
	if rel, relErr := filepath.Rel(absRoot, absDest); relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("destination %q must stay inside the workspace", params.Dest)), nil
	}

	body, err := fetchAssets3DJSON(ctx, client, baseURL+"/files/"+url.PathEscape(id))
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}

	var filesTree map[string]map[string]map[string]polyHavenFileRef
	if err := json.Unmarshal(body, &filesTree); err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to parse Poly Haven file manifest: %v", err)), nil
	}

	downloads := collectPolyHavenDownloads(filesTree, res, prefFmt)
	if len(downloads) == 0 {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("no downloadable files found for %q at resolution %q (format %q)", id, res, prefFmt)), nil
	}

	if err := os.MkdirAll(absDest, 0o755); err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to create destination directory: %v", err)), nil
	}

	var saved []string
	var totalBytes int64
	for _, dl := range downloads {
		targetPath := filepath.Join(absDest, filepath.FromSlash(dl.relPath))
		if rel, relErr := filepath.Rel(absDest, targetPath); relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		n, dlErr := downloadAssets3DFile(ctx, client, dl.url, targetPath)
		if dlErr != nil {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("download failed for %s: %v", dl.relPath, dlErr)), nil
		}
		totalBytes += n
		if relToRoot, relErr := filepath.Rel(absRoot, targetPath); relErr == nil {
			saved = append(saved, filepath.ToSlash(relToRoot))
		} else {
			saved = append(saved, filepath.ToSlash(targetPath))
		}
	}

	out, _ := json.MarshalIndent(map[string]any{
		"asset_id":    id,
		"resolution":  res,
		"files":       saved,
		"total_bytes": totalBytes,
		"license":     "CC0",
	}, "", "  ")
	return fantasy.NewTextResponse(string(out)), nil
}

type polyHavenDownloadItem struct {
	relPath string
	url     string
}

func collectPolyHavenDownloads(tree map[string]map[string]map[string]polyHavenFileRef, res, prefFmt string) []polyHavenDownloadItem {
	var out []polyHavenDownloadItem
	seen := map[string]bool{}
	add := func(rel, u string) {
		rel = strings.TrimLeft(filepath.ToSlash(rel), "/")
		if rel == "" || u == "" || seen[rel] {
			return
		}
		seen[rel] = true
		out = append(out, polyHavenDownloadItem{relPath: rel, url: u})
	}

	// Priority 1: HDRI
	if hdriMap, ok := tree["hdri"]; ok {
		if fmtMap := pickResolutionMap(hdriMap, res); fmtMap != nil {
			ref, ext := pickFormatRef(fmtMap, prefFmt, []string{"hdr", "exr"})
			if ref.URL != "" {
				add("env."+ext, ref.URL)
				return out
			}
		}
	}

	// Priority 2: 3D Model (gltf + included bin/textures)
	if modelMap, ok := tree["gltf"]; ok {
		if fmtMap := pickResolutionMap(modelMap, res); fmtMap != nil {
			ref, _ := pickFormatRef(fmtMap, prefFmt, []string{"gltf", "glb"})
			if ref.URL != "" {
				add(filepath.Base(ref.URL), ref.URL)
				for incPath, inc := range ref.Include {
					add(incPath, inc.URL)
				}
				return out
			}
		}
	}

	// Priority 3: PBR texture channels (Diffuse, nor_gl, Rough, ao)
	channelOrder := []string{"Diffuse", "nor_gl", "Rough", "ao", "Displacement", "Metal"}
	for _, ch := range channelOrder {
		chMap, ok := tree[ch]
		if !ok {
			continue
		}
		fmtMap := pickResolutionMap(chMap, res)
		if fmtMap == nil {
			continue
		}
		ref, ext := pickFormatRef(fmtMap, prefFmt, []string{"png", "jpg"})
		if ref.URL != "" {
			add(strings.ToLower(ch)+"."+ext, ref.URL)
		}
	}
	return out
}

func pickResolutionMap(resMap map[string]map[string]polyHavenFileRef, desired string) map[string]polyHavenFileRef {
	if m, ok := resMap[desired]; ok {
		return m
	}
	for _, fallback := range []string{"2k", "1k", "4k"} {
		if m, ok := resMap[fallback]; ok {
			return m
		}
	}
	for _, m := range resMap {
		return m
	}
	return nil
}

func pickFormatRef(fmtMap map[string]polyHavenFileRef, pref string, order []string) (polyHavenFileRef, string) {
	if pref != "" {
		if ref, ok := fmtMap[pref]; ok {
			return ref, pref
		}
	}
	for _, f := range order {
		if ref, ok := fmtMap[f]; ok {
			return ref, f
		}
	}
	for f, ref := range fmtMap {
		return ref, f
	}
	return polyHavenFileRef{}, ""
}

func fetchAssets3DJSON(ctx context.Context, client *http.Client, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ATLAS-AGENT/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("poly haven request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("poly haven API returned status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

func downloadAssets3DFile(ctx context.Context, client *http.Client, rawURL, destPath string) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "ATLAS-AGENT/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return 0, err
	}
	f, err := os.Create(destPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	n, err := io.Copy(f, io.LimitReader(resp.Body, maxAssets3DDownloadSize+1))
	if err != nil {
		return 0, err
	}
	if n > maxAssets3DDownloadSize {
		_ = os.Remove(destPath)
		return 0, fmt.Errorf("file exceeded %d byte safety limit", maxAssets3DDownloadSize)
	}
	return n, nil
}

func polyHavenTypeLabel(t int) string {
	switch t {
	case 0:
		return "hdri"
	case 1:
		return "texture"
	case 2:
		return "model"
	default:
		return "unknown"
	}
}
