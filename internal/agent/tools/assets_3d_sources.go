package tools

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

type assets3DConfig struct {
	client                                              *http.Client
	poly, ambient, index, khronos, three, sketch, token string
	disabled                                            map[string]bool
}
type assets3DItem struct {
	ID          string   `json:"id"`
	Source      string   `json:"source"`
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	License     string   `json:"license"`
	Tags        []string `json:"tags,omitempty"`
	Categories  []string `json:"categories,omitempty"`
	Description string   `json:"description,omitempty"`
	URL         string   `json:"url,omitempty"`
	Author      string   `json:"author,omitempty"`
	Details     any      `json:"details,omitempty"`
}

func newAssets3DConfig(poly string, client *http.Client, opts *Assets3DOptions) assets3DConfig {
	c := assets3DConfig{client: client, poly: poly, ambient: "https://ambientcg.com/api/v2", index: "https://raw.githubusercontent.com/KhronosGroup/glTF-Sample-Assets/main/Models/model-index.json", khronos: "https://raw.githubusercontent.com/KhronosGroup/glTF-Sample-Assets/main/Models", three: "https://threejs.org/examples/models/gltf", sketch: "https://api.sketchfab.com/v3", disabled: map[string]bool{}}
	if opts != nil {
		if opts.BaseURL != "" && opts.AmbientCGBaseURL == "" && opts.KhronosIndexURL == "" && opts.SketchfabBaseURL == "" {
			c.disabled["ambientcg"] = true
			c.disabled["sketchfab"] = true
			c.disabled["khronos-index"] = true
		}
		if opts.AmbientCGBaseURL != "" {
			c.ambient = opts.AmbientCGBaseURL
		}
		if opts.KhronosIndexURL != "" {
			c.index = opts.KhronosIndexURL
		}
		if opts.KhronosModelsBaseURL != "" {
			c.khronos = opts.KhronosModelsBaseURL
		}
		if opts.ThreeJSModelsBaseURL != "" {
			c.three = opts.ThreeJSModelsBaseURL
		}
		if opts.SketchfabBaseURL != "" {
			c.sketch = opts.SketchfabBaseURL
		}
		c.token = strings.TrimSpace(opts.SketchfabToken)
		for _, s := range opts.DisableRemoteSources {
			c.disabled[strings.ToLower(s)] = true
		}
	}
	if c.token == "" {
		c.token = strings.TrimSpace(os.Getenv("SKETCHFAB_API_TOKEN"))
	}
	return c
}
func assets3DResponse(v any) fantasy.ToolResponse {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	return fantasy.NewTextResponse(string(b))
}
func (c assets3DConfig) run(ctx context.Context, root string, p Assets3DParams) fantasy.ToolResponse {
	action := strings.ToLower(strings.TrimSpace(p.Action))
	p.Source = strings.ToLower(strings.TrimSpace(p.Source))
	p.Type = strings.ToLower(strings.TrimSpace(p.Type))
	p.License = strings.ToLower(strings.TrimSpace(p.License))
	p.Format = strings.ToLower(strings.TrimSpace(p.Format))
	p.Resolution = strings.ToLower(strings.TrimSpace(p.Resolution))
	if p.Source != "" && !strings.Contains("|all|polyhaven|ambientcg|khronos|threejs|sketchfab|", "|"+p.Source+"|") {
		return fantasy.NewTextErrorResponse("invalid source")
	}
	if p.Type != "" && !strings.Contains("|all|hdris|textures|models|", "|"+p.Type+"|") {
		return fantasy.NewTextErrorResponse("invalid type")
	}
	if p.License != "" && !strings.Contains("|all|cc0|cc-by|", "|"+p.License+"|") {
		return fantasy.NewTextErrorResponse("invalid license")
	}
	if p.Resolution != "" && p.Resolution != "1k" && p.Resolution != "2k" && p.Resolution != "4k" {
		return fantasy.NewTextErrorResponse("resolution must be 1k, 2k, or 4k")
	}
	if p.Format != "" && !strings.Contains("|glb|gltf|hdr|exr|png|jpg|", "|"+p.Format+"|") {
		return fantasy.NewTextErrorResponse("invalid format")
	}
	if action == "inspect" {
		if strings.TrimSpace(p.Path) == "" {
			return fantasy.NewTextErrorResponse("path is required for inspect")
		}
		f, err := assets3DSafePath(root, p.Path)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error())
		}
		x, err := inspectGLTFFile(f)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error())
		}
		return assets3DResponse(map[string]any{"gltf_inspection": x})
	}
	if action == "search" {
		return c.search(ctx, p)
	}
	if action != "info" && action != "download" {
		return fantasy.NewTextErrorResponse("action must be one of: search, info, download, inspect")
	}
	id := strings.TrimSpace(p.AssetID)
	if id == "" {
		return fantasy.NewTextErrorResponse("asset_id is required")
	}
	if a, b, ok := strings.Cut(id, ":"); ok {
		a = strings.ToLower(a)
		if !strings.Contains("|polyhaven|ambientcg|khronos|threejs|sketchfab|", "|"+a+"|") {
			return fantasy.NewTextErrorResponse("invalid asset source")
		}
		if p.Source != "" && p.Source != "all" && p.Source != a {
			return fantasy.NewTextErrorResponse("asset_id source conflicts with source")
		}
		p.Source = a
		id = b
	}
	if id == "" || id == "." || strings.ContainsAny(id, "/\\:") || strings.Contains(id, "..") {
		return fantasy.NewTextErrorResponse("invalid asset_id")
	}
	if p.Source == "" || p.Source == "all" {
		p.Source = "polyhaven"
		for _, item := range curatedAssets() {
			if strings.EqualFold(item.ID, id) {
				p.Source = item.Source
				id = item.ID
				break
			}
		}
	}
	p.AssetID = id
	if p.Source == "polyhaven" {
		if action == "info" {
			r, _ := runAssets3DInfo(ctx, c.client, c.poly, p)
			return r
		}
		r, _ := runAssets3DDownload(ctx, c.client, c.poly, root, p)
		return r
	}
	if action == "info" {
		v, err := c.info(ctx, p.Source, id)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error())
		}
		return assets3DResponse(v)
	}
	return c.download(ctx, root, p)
}
func curatedAssets() []assets3DItem {
	var out []assets3DItem
	licenses := map[string]string{
		"CarConcept": "CC-BY-4.0", "ToyCar": "CC0-1.0", "CesiumMilkTruck": "CC-BY-4.0",
		"DamagedHelmet": "CC-BY-NC-4.0 / Khronos Sample", "FlightHelmet": "Khronos Sample License",
		"ChronographWatch": "CC-BY-4.0", "BoomBox": "CC0-1.0", "AntiqueCamera": "CC0-1.0",
		"MosquitoInAmber": "CC-BY-4.0", "Shoe": "CC0-1.0", "MaterialsVariantsShoe": "CC0-1.0",
		"SheenChair": "CC0-1.0", "IridescenceLamp": "CC-BY-4.0", "ClearCoatCarPaint": "CC0-1.0",
		"DragonAttenuation": "CC-BY-4.0", "ABeautifulGame": "CC0-1.0", "Sponza": "CC-BY-3.0",
		"ferrari": "CC-BY-4.0 (Three.js examples)", "CollisionWorld": "MIT / CC0 (Three.js examples)",
		"LittlestTokyo": "CC-BY-4.0", "RobotExpressive": "CC0-1.0", "Soldier": "Mixamo / Three.js examples",
		"Michelle": "Mixamo / Three.js examples", "Xbot": "Mixamo / Three.js examples", "PrimaryIonDrive": "CC-BY-4.0",
		"Horse": "CC-BY-3.0 (rome.ro / Three.js)", "Flamingo": "CC-BY-3.0 (rome.ro / Three.js)",
		"Parrot": "CC-BY-3.0 (rome.ro / Three.js)", "Stork": "CC-BY-3.0 (rome.ro / Three.js)", "LeePerrySmith": "CC-BY-3.0",
	}
	add := func(source, id, tags string) {
		out = append(out, assets3DItem{ID: id, Source: source, Name: id, Type: "model", License: licenses[id], Tags: strings.Split(tags, ",")})
	}
	for _, x := range []struct{ id, t string }{{"CarConcept", "car,vehicle,automobile,suv,clearcoat,wheels"}, {"ToyCar", "car,vehicle,automobile,wheels"}, {"CesiumMilkTruck", "truck,vehicle,car,wheels,animation"}, {"DamagedHelmet", "helmet,pbr"}, {"FlightHelmet", "helmet"}, {"ChronographWatch", "watch,mechanical"}, {"BoomBox", "electronics"}, {"AntiqueCamera", "camera"}, {"MosquitoInAmber", "insect"}, {"Shoe", "shoe"}, {"MaterialsVariantsShoe", "shoe"}, {"SheenChair", "chair,furniture"}, {"IridescenceLamp", "lamp"}, {"ClearCoatCarPaint", "car,paint"}, {"DragonAttenuation", "dragon"}, {"ABeautifulGame", "chess"}, {"Sponza", "architecture,environment"}} {
		add("khronos", x.id, x.t)
	}
	for _, x := range []struct{ id, t string }{{"ferrari", "car,vehicle,suv,automobile,sports car,wheels,interior,draco,pbr"}, {"LittlestTokyo", "city,architecture,animation,draco"}, {"Soldier", "character,animation"}, {"RobotExpressive", "robot,character,animation"}, {"Michelle", "character"}, {"Xbot", "humanoid,character"}, {"PrimaryIonDrive", "engine,mechanical,animation"}, {"CollisionWorld", "physics,environment"}, {"SheenChair", "chair,furniture"}, {"IridescenceLamp", "lamp,furniture"}, {"Horse", "animal,animation"}, {"Flamingo", "bird,animation"}, {"Parrot", "bird,animation"}, {"Stork", "bird,animation"}, {"LeePerrySmith", "head,sculpt"}} {
		add("threejs", x.id, x.t)
	}
	return out
}
func matchesAsset(x assets3DItem, p Assets3DParams) bool {
	if p.Type != "" && p.Type != "all" && p.Type != x.Type+"s" {
		return false
	}
	l := strings.ToLower(x.License)
	if p.License == "cc0" && !strings.Contains(l, "cc0") {
		return false
	}
	if p.License == "cc-by" && !strings.Contains(l, "cc-by") && !strings.Contains(l, "cc by") {
		return false
	}
	hay := strings.ToLower(x.ID + " " + x.Name + " " + x.Description + " " + strings.Join(x.Tags, " ") + " " + strings.Join(x.Categories, " "))
	for _, term := range strings.Fields(strings.ToLower(p.Query)) {
		if strings.Contains("|car|suv|vehicle|automobile|automotive|", "|"+term+"|") {
			if strings.Contains(hay, "car") || strings.Contains(hay, "vehicle") || strings.Contains(hay, "automobile") || strings.Contains(hay, "automotive") {
				continue
			}
		}
		if !strings.Contains(hay, term) {
			return false
		}
	}
	return true
}
func (c assets3DConfig) search(ctx context.Context, p Assets3DParams) fantasy.ToolResponse {
	sources := []string{"polyhaven", "ambientcg", "khronos", "threejs", "sketchfab"}
	if p.Source != "" && p.Source != "all" {
		sources = []string{p.Source}
	}
	type result struct {
		items  []assets3DItem
		err    error
		source string
	}
	ch := make(chan result, len(sources))
	for _, source := range sources {
		go func(s string) {
			sub, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			items, err := c.searchSource(sub, s, p)
			ch <- result{items, err, s}
		}(source)
	}
	var all []assets3DItem
	var warnings []string
	for range sources {
		r := <-ch
		if r.err != nil {
			if len(sources) == 1 && len(r.items) == 0 {
				return fantasy.NewTextErrorResponse(r.err.Error())
			}
			warnings = append(warnings, r.source+": "+r.err.Error())
		}
		for _, x := range r.items {
			if matchesAsset(x, p) {
				all = append(all, x)
			}
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Source == all[j].Source {
			return all[i].ID < all[j].ID
		}
		return all[i].Source < all[j].Source
	})
	sort.Strings(warnings)
	total := len(all)
	limit := p.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 20 {
		limit = 20
	}
	if len(all) > limit {
		all = all[:limit]
	}
	if all == nil {
		all = []assets3DItem{}
	}
	return assets3DResponse(map[string]any{"total_matches": total, "results": all, "warnings": warnings})
}

type khronosIndexEntry struct {
	Name     string            `json:"name"`
	Variants map[string]string `json:"variants"`
}

func (c assets3DConfig) khronosIndex(ctx context.Context) ([]khronosIndexEntry, error) {
	if c.disabled["khronos-index"] || c.disabled["khronos"] {
		return nil, fmt.Errorf("Khronos index is disabled")
	}
	b, err := fetchAssets3DJSON(ctx, c.client, c.index)
	if err != nil {
		return nil, err
	}
	var index []khronosIndexEntry
	if err = json.Unmarshal(b, &index); err != nil {
		return nil, err
	}
	return index, nil
}

func (c assets3DConfig) searchSource(ctx context.Context, s string, p Assets3DParams) ([]assets3DItem, error) {
	if s == "threejs" || s == "khronos" {
		var out []assets3DItem
		for _, x := range curatedAssets() {
			if x.Source == s {
				out = append(out, x)
			}
		}
		if s == "khronos" && !c.disabled["khronos-index"] && !c.disabled[s] {
			index, err := c.khronosIndex(ctx)
			if err != nil {
				return out, err
			}
			seen := map[string]bool{}
			for _, x := range out {
				seen[strings.ToLower(x.ID)] = true
			}
			for _, x := range index {
				if x.Name != "" && !seen[strings.ToLower(x.Name)] {
					out = append(out, assets3DItem{ID: x.Name, Name: x.Name, Source: s, Type: "model", License: "See upstream asset license", Details: x.Variants})
				}
			}
		}
		return out, nil
	}
	if c.disabled[s] {
		return nil, nil
	}
	switch s {
	case "polyhaven":
		u := strings.TrimRight(c.poly, "/") + "/assets"
		if p.Type != "" && p.Type != "all" {
			u += "?t=" + url.QueryEscape(p.Type)
		}
		b, err := fetchAssets3DJSON(ctx, c.client, u)
		if err != nil {
			return nil, err
		}
		var raw map[string]polyHavenAssetMeta
		if err = json.Unmarshal(b, &raw); err != nil {
			return nil, err
		}
		var out []assets3DItem
		for id, m := range raw {
			out = append(out, assets3DItem{ID: id, Name: m.Name, Source: s, Type: polyHavenTypeLabel(m.Type), License: "CC0 1.0", Categories: m.Categories, Tags: m.Tags})
		}
		return out, nil
	case "ambientcg":
		return c.ambientSearch(ctx, p.Query)
	case "sketchfab":
		if p.Type != "" && p.Type != "all" && p.Type != "models" {
			return nil, nil
		}
		v := url.Values{"type": {"models"}, "downloadable": {"true"}, "q": {p.Query}, "count": {"20"}}
		if p.License == "cc0" {
			v.Set("licenses", "cc0")
		} else if p.License == "cc-by" {
			v.Set("licenses", "by")
		}
		b, err := fetchAssets3DJSON(ctx, c.client, strings.TrimRight(c.sketch, "/")+"/search?"+v.Encode())
		if err != nil {
			return nil, err
		}
		var d struct {
			Results []sketchModel `json:"results"`
		}
		if err = json.Unmarshal(b, &d); err != nil {
			return nil, err
		}
		var out []assets3DItem
		for _, m := range d.Results {
			if x, ok := m.item(); ok {
				out = append(out, x)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown source")
}

type sketchModel struct {
	UID         string `json:"uid"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ViewerURL   string `json:"viewerUrl"`
	User        struct {
		DisplayName string `json:"displayName"`
	} `json:"user"`
	License struct {
		Slug  string `json:"slug"`
		Label string `json:"label"`
	} `json:"license"`
	FaceCount      int             `json:"faceCount"`
	VertexCount    int             `json:"vertexCount"`
	AnimationCount int             `json:"animationCount"`
	Archives       json.RawMessage `json:"archives"`
}

func (m sketchModel) item() (assets3DItem, bool) {
	slug := strings.ToLower(m.License.Slug)
	if slug != "cc0" && slug != "by" && slug != "cc-by" {
		return assets3DItem{}, false
	}
	lic := m.License.Label
	if lic == "" {
		lic = slug
	}
	return assets3DItem{ID: m.UID, Name: m.Name, Source: "sketchfab", Type: "model", License: lic, Author: m.User.DisplayName, URL: m.ViewerURL, Description: m.Description, Details: m}, true
}

type ambientAsset struct {
	AssetID         string          `json:"assetId"`
	DataType        string          `json:"dataType"`
	DisplayName     string          `json:"displayName"`
	Tags            []string        `json:"tags"`
	DownloadFolders json.RawMessage `json:"downloadFolders"`
}

func (c assets3DConfig) ambientSearch(ctx context.Context, q string) ([]assets3DItem, error) {
	v := url.Values{"q": {q}, "include": {"downloadData,tagData,imageData"}, "limit": {"25"}}
	b, err := fetchAssets3DJSON(ctx, c.client, strings.TrimRight(c.ambient, "/")+"/full_json?"+v.Encode())
	if err != nil {
		return nil, err
	}
	var d struct {
		FoundAssets []ambientAsset `json:"foundAssets"`
	}
	if err = json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	var out []assets3DItem
	for _, a := range d.FoundAssets {
		typ := ""
		switch strings.ToLower(a.DataType) {
		case "material":
			typ = "texture"
		case "hdri":
			typ = "hdri"
		case "3dmodel", "3d":
			typ = "model"
		}
		if typ != "" {
			out = append(out, assets3DItem{ID: a.AssetID, Name: a.DisplayName, Source: "ambientcg", Type: typ, License: "CC0 1.0", Tags: a.Tags, Details: a})
		}
	}
	return out, nil
}
func (c assets3DConfig) info(ctx context.Context, s, id string) (any, error) {
	switch s {
	case "ambientcg":
		items, err := c.ambientSearch(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, x := range items {
			if strings.EqualFold(x.ID, id) {
				return x, nil
			}
		}
		return nil, fmt.Errorf("ambientCG asset %q not found", id)
	case "khronos", "threejs":
		for _, x := range curatedAssets() {
			if x.Source == s && strings.EqualFold(x.ID, id) {
				return x, nil
			}
		}
		if s == "khronos" {
			index, err := c.khronosIndex(ctx)
			if err != nil {
				return nil, err
			}
			for _, x := range index {
				if strings.EqualFold(x.Name, id) {
					return assets3DItem{ID: x.Name, Name: x.Name, Source: s, Type: "model", License: "See upstream asset license", Details: x.Variants}, nil
				}
			}
		}
		return nil, fmt.Errorf("asset %q not in curated catalog", id)
	case "sketchfab":
		b, err := fetchAssets3DJSON(ctx, c.client, strings.TrimRight(c.sketch, "/")+"/models/"+url.PathEscape(id))
		if err != nil {
			return nil, err
		}
		var m sketchModel
		if err = json.Unmarshal(b, &m); err != nil {
			return nil, err
		}
		x, ok := m.item()
		if !ok {
			return nil, fmt.Errorf("unsupported or unspecified Sketchfab license")
		}
		return map[string]any{"asset": x, "token_configured": c.token != ""}, nil
	}
	return nil, fmt.Errorf("unknown source")
}

func assets3DSafePath(root, name string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", fmt.Errorf("path must stay inside the workspace")
	}
	target := name
	if !filepath.IsAbs(target) {
		target = filepath.Join(absRoot, target)
	}
	target, err = filepath.Abs(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absRoot, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q must stay inside the workspace", name)
	}
	// Reject symlinks in existing components to prevent workspace escapes.
	current := absRoot
	parts := strings.Split(rel, string(filepath.Separator))
	for _, part := range parts {
		current = filepath.Join(current, part)
		st, e := os.Lstat(current)
		if e == nil && st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("path %q must stay inside the workspace (symlink)", name)
		}
		if e != nil && !os.IsNotExist(e) {
			return "", e
		}
	}
	return target, nil
}
func assets3DFinalize(root, dest, source, id, license string, files []string, total int64, extra map[string]any, attribution string) fantasy.ToolResponse {
	out := map[string]any{"source": source, "asset_id": id, "license": license, "files": files, "total_bytes": total}
	for k, v := range extra {
		out[k] = v
	}
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f))
		if ext == ".glb" || ext == ".gltf" {
			p, err := assets3DSafePath(root, filepath.FromSlash(f))
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error())
			}
			inspection, err := inspectGLTFFile(p)
			if err != nil {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("inspect downloaded model: %v", err))
			}
			out["gltf_inspection"] = inspection
			break
		}
	}
	attr, err := assets3DSafePath(dest, "ATTRIBUTION.md")
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	if err = os.WriteFile(attr, []byte("# Attribution\n\n"+attribution+"\n"), 0o644); err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	manifest, err := assets3DSafePath(dest, "manifest.json")
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	if err = os.WriteFile(manifest, data, 0o644); err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	return assets3DResponse(out)
}
func assets3DExtract(zipPath, dest, root string) ([]string, map[string]string, error) {
	z, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, nil, err
	}
	defer z.Close()
	var total uint64
	for _, f := range z.File {
		n := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.HasPrefix(n, "/") || strings.Contains(n, ":") || path.IsAbs(n) {
			return nil, nil, fmt.Errorf("unsafe zip entry %q", f.Name)
		}
		for _, part := range strings.Split(n, "/") {
			if part == ".." {
				return nil, nil, fmt.Errorf("unsafe zip entry %q", f.Name)
			}
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, nil, fmt.Errorf("symlink zip entry %q", f.Name)
		}
		if f.UncompressedSize64 > 250<<20-total {
			return nil, nil, fmt.Errorf("zip exceeds uncompressed size limit")
		}
		total += f.UncompressedSize64
		if _, err := assets3DSafePath(dest, filepath.FromSlash(n)); err != nil {
			return nil, nil, err
		}
	}
	var files []string
	channels := map[string]string{}
	var written int64
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		n := strings.ReplaceAll(f.Name, "\\", "/")
		target, err := assets3DSafePath(dest, filepath.FromSlash(n))
		if err != nil {
			return nil, nil, err
		}
		if err = os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, nil, err
		}
		in, err := f.Open()
		if err != nil {
			return nil, nil, err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			in.Close()
			return nil, nil, err
		}
		count, copyErr := io.Copy(out, io.LimitReader(in, (250<<20)-written+1))
		closeErr := out.Close()
		in.Close()
		written += count
		if copyErr != nil {
			return nil, nil, copyErr
		}
		if closeErr != nil {
			return nil, nil, closeErr
		}
		if written > 250<<20 {
			return nil, nil, fmt.Errorf("zip exceeds uncompressed size limit")
		}
		rel, _ := filepath.Rel(root, target)
		rel = filepath.ToSlash(rel)
		files = append(files, rel)
		base := strings.ToLower(filepath.Base(n))
		switch {
		case strings.Contains(base, "normalgl"):
			channels["normal_gl"] = rel
		case strings.Contains(base, "normaldx"):
		case strings.Contains(base, "color") || strings.Contains(base, "colour"):
			channels["color"] = rel
		case strings.Contains(base, "roughness"):
			channels["roughness"] = rel
		case strings.Contains(base, "metalness"):
			channels["metalness"] = rel
		case strings.Contains(base, "ambientocclusion") || strings.Contains(base, "_ao."):
			channels["ao"] = rel
		case strings.Contains(base, "displacement"):
			channels["displacement"] = rel
		}
	}
	return files, channels, nil
}
func (c assets3DConfig) download(ctx context.Context, root string, p Assets3DParams) fantasy.ToolResponse {
	id := p.AssetID
	dest := p.Dest
	if dest == "" {
		dest = filepath.Join("assets", "3d", id)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	absDest, err := assets3DSafePath(absRoot, dest)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	if p.Source == "sketchfab" && c.token == "" {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("Sketchfab model %s requires SKETCHFAB_API_TOKEN in the environment to request a signed download URL from Sketchfab's API. Set SKETCHFAB_API_TOKEN, or download a zero-auth CC0/sample model from source 'threejs', 'khronos', 'polyhaven', or 'ambientcg'.", id))
	}
	if err = os.MkdirAll(absDest, 0o755); err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	var files []string
	var total int64
	extra := map[string]any{}
	license := "See upstream asset license"
	attr := ""
	save := func(raw, rel string) error {
		target, err := assets3DSafePath(absDest, filepath.FromSlash(rel))
		if err != nil {
			return err
		}
		n, err := downloadAssets3DFile(ctx, c.client, raw, target)
		if err != nil {
			return err
		}
		total += n
		r, _ := filepath.Rel(absRoot, target)
		files = append(files, filepath.ToSlash(r))
		return nil
	}
	extract := func(raw string) error {
		f, err := os.CreateTemp(absDest, ".asset-*.zip")
		if err != nil {
			return err
		}
		tmp := f.Name()
		f.Close()
		defer os.Remove(tmp)
		n, err := downloadAssets3DFile(ctx, c.client, raw, tmp)
		if err != nil {
			return err
		}
		total += n
		fs, ch, err := assets3DExtract(tmp, absDest, absRoot)
		if err != nil {
			return err
		}
		files = append(files, fs...)
		extra["channels"] = ch
		return nil
	}
	switch p.Source {
	case "threejs":
		found := false
		for _, x := range curatedAssets() {
			if x.Source == "threejs" && strings.EqualFold(x.ID, id) {
				id = x.ID
				license = x.License
				found = true
				break
			}
		}
		if !found {
			return fantasy.NewTextErrorResponse("unknown Three.js asset")
		}
		name := id + ".glb"
		if id == "CollisionWorld" {
			name = "collision-world.glb"
		}
		if id == "LeePerrySmith" {
			name = "LeePerrySmith/LeePerrySmith.glb"
		}
		err = save(strings.TrimRight(c.three, "/")+"/"+name, filepath.Base(name))
		if err == nil && id == "ferrari" {
			err = save(strings.TrimRight(c.three, "/")+"/ferrari_ao.png", "ferrari_ao.png")
		}
		attr = "Three.js examples asset: " + id + ". Individual model licenses may differ; consult the upstream asset and its author before use. https://github.com/mrdoob/three.js/tree/r187/examples/models/gltf"
	case "khronos":
		v, e := c.info(ctx, "khronos", id)
		if e != nil {
			return fantasy.NewTextErrorResponse(e.Error())
		}
		item := v.(assets3DItem)
		id, license = item.ID, item.License
		variants, _ := item.Details.(map[string]string)
		base := strings.TrimRight(c.khronos, "/") + "/" + url.PathEscape(id)
		choices := []string{"glTF-Binary", "glTF"}
		if p.Format == "gltf" {
			choices = []string{"glTF"}
		} else if p.Format == "glb" {
			choices = []string{"glTF-Binary"}
		}
		for _, variant := range choices {
			ext := "glb"
			if variant == "glTF" {
				ext = "gltf"
			}
			name := variants[variant]
			if name == "" {
				name = id + "." + ext
			}
			if name == "." || name == ".." || strings.ContainsAny(name, "/\\:") {
				return fantasy.NewTextErrorResponse("invalid Khronos variant filename")
			}
			modelURL := base + "/" + variant + "/" + url.PathEscape(name)
			err = save(modelURL, name)
			if err == nil {
				if variant == "glTF" {
					err = c.downloadGLTFDependencies(ctx, absDest, modelURL, name, save)
				}
				break
			}
		}
		attr = "Khronos glTF Sample Assets: " + id + ". Consult upstream README for license and attribution. " + base
		if b, e := fetchAssets3DJSON(ctx, c.client, base+"/README.md"); e == nil {
			attr += "\n\n" + string(b)
		}
	case "ambientcg":
		v, e := c.info(ctx, "ambientcg", id)
		if e != nil {
			return fantasy.NewTextErrorResponse(e.Error())
		}
		item := v.(assets3DItem)
		a := item.Details.(ambientAsset)
		var tree any
		if e = json.Unmarshal(a.DownloadFolders, &tree); e != nil {
			return fantasy.NewTextErrorResponse(e.Error())
		}
		raw := ambientDownloadURL(tree, p.Resolution, p.Format, item.Type)
		if raw == "" {
			return fantasy.NewTextErrorResponse("no suitable ambientCG download found")
		}
		license = "CC0 1.0"
		attr = "CC0 1.0 Universal — ambientCG.com. https://ambientcg.com/view?id=" + id
		if item.Type == "hdri" && !strings.Contains(strings.ToLower(raw), ".zip") {
			ext := p.Format
			if ext != "exr" {
				ext = "hdr"
			}
			err = save(raw, "env."+ext)
		} else {
			err = extract(raw)
		}
	case "sketchfab":
		v, e := c.info(ctx, "sketchfab", id)
		if e != nil {
			return fantasy.NewTextErrorResponse(e.Error())
		}
		item := v.(map[string]any)["asset"].(assets3DItem)
		license = item.License
		attr = fmt.Sprintf("Title: %s\n\nCreator: %s\n\nSource: %s\n\nLicense: %s", item.Name, item.Author, item.URL, item.License)
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.sketch, "/")+"/models/"+url.PathEscape(id)+"/download", nil)
		if e != nil {
			return fantasy.NewTextErrorResponse(e.Error())
		}
		req.Header.Set("Authorization", "Token "+c.token)
		resp, e := c.client.Do(req)
		if e != nil {
			return fantasy.NewTextErrorResponse(e.Error())
		}
		body, e := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if e != nil || resp.StatusCode != 200 {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("Sketchfab download request failed: HTTP %d", resp.StatusCode))
		}
		var d struct {
			GLB struct {
				URL string `json:"url"`
			} `json:"glb"`
			GLTF struct {
				URL string `json:"url"`
			} `json:"gltf"`
		}
		if e = json.Unmarshal(body, &d); e != nil {
			return fantasy.NewTextErrorResponse(e.Error())
		}
		raw := d.GLB.URL
		if raw == "" {
			raw = d.GLTF.URL
		}
		if raw == "" {
			return fantasy.NewTextErrorResponse("Sketchfab returned no downloadable archive")
		}
		u, _ := url.Parse(raw)
		if strings.HasSuffix(strings.ToLower(u.Path), ".glb") {
			err = save(raw, id+".glb")
		} else {
			err = extract(raw)
		}
	default:
		return fantasy.NewTextErrorResponse("unknown source")
	}
	if err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("download failed: %v", err))
	}
	return assets3DFinalize(absRoot, absDest, p.Source, id, license, files, total, extra, attr)
}
func (c assets3DConfig) downloadGLTFDependencies(ctx context.Context, dest, modelURL, modelFile string, save func(string, string) error) error {
	b, err := os.ReadFile(filepath.Join(dest, modelFile))
	if err != nil {
		return err
	}
	var doc struct {
		Buffers []struct {
			URI string `json:"uri"`
		} `json:"buffers"`
		Images []struct {
			URI string `json:"uri"`
		} `json:"images"`
	}
	if err = json.Unmarshal(b, &doc); err != nil {
		return err
	}
	base, err := url.Parse(modelURL)
	if err != nil {
		return err
	}
	var uris []string
	for _, x := range doc.Buffers {
		uris = append(uris, x.URI)
	}
	for _, x := range doc.Images {
		uris = append(uris, x.URI)
	}
	seen := map[string]bool{}
	for _, s := range uris {
		if s == "" || strings.HasPrefix(s, "data:") {
			continue
		}
		u, err := url.Parse(s)
		if err != nil || u.IsAbs() || u.Host != "" || strings.HasPrefix(u.Path, "/") || u.RawQuery != "" || u.Fragment != "" || strings.Contains(u.Path, "\\") {
			return fmt.Errorf("unsafe glTF URI %q", s)
		}
		for _, part := range strings.Split(u.Path, "/") {
			if part == ".." {
				return fmt.Errorf("unsafe glTF URI %q", s)
			}
		}
		if _, err = assets3DSafePath(dest, filepath.FromSlash(u.Path)); err != nil {
			return err
		}
		if !seen[u.Path] {
			if err = save(base.ResolveReference(u).String(), u.Path); err != nil {
				return err
			}
			seen[u.Path] = true
		}
	}
	return nil
}
func ambientDownloadURL(tree any, res, format, typ string) string {
	if res == "" {
		res = "2k"
	}
	if format == "" {
		format = "jpg"
	}
	type candidate struct{ url, label string }
	var all []candidate
	var walk func(any, string)
	walk = func(v any, label string) {
		switch x := v.(type) {
		case map[string]any:
			if u, ok := x["downloadLink"].(string); ok {
				l := label
				if a, ok := x["attribute"].(string); ok {
					l += " " + a
				}
				if a, ok := x["downloadAttribute"].(string); ok {
					l += " " + a
				}
				all = append(all, candidate{u, strings.ToLower(l)})
			}
			for k, v := range x {
				walk(v, label+" "+k)
			}
		case []any:
			for _, v := range x {
				walk(v, label)
			}
		}
	}
	walk(tree, "")
	best := ""
	score := -1
	for _, x := range all {
		s := 0
		l := strings.ToLower(x.label + " " + x.url)
		if strings.Contains(l, res) {
			s += 20
		}
		if strings.Contains(l, format) {
			s += 10
		}
		if strings.Contains(l, "2k") {
			s += 3
		} else if strings.Contains(l, "1k") {
			s += 2
		} else if strings.Contains(l, "4k") {
			s++
		}
		if typ == "hdri" {
			if strings.Contains(l, "hdr") || strings.Contains(l, "exr") {
				s += 5
			} else {
				continue
			}
		} else if !strings.Contains(l, "zip") {
			continue
		}
		if s > score {
			score = s
			best = x.url
		}
	}
	return best
}
