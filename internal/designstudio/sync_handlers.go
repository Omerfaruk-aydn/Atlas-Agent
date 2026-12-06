package designstudio

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/design"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/designsync"
)

// DesignSyncStatus returns the link manifest, drift/conflict status, approved
// contracts, and latest Pixel Contract Guard report for a design file.
func DesignSyncStatus(w http.ResponseWriter, r *http.Request, root string) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if !design.ValidName(name) {
		WriteError(w, http.StatusBadRequest, "invalid design file name")
		return
	}
	engine := designsync.NewEngine(root)
	report, err := engine.Status(name)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, report)
}

// DesignSyncPush applies canvas edits to linked source files.
func DesignSyncPush(w http.ResponseWriter, r *http.Request, root string) {
	var req struct {
		Name   string `json:"name"`
		Force  bool   `json:"force"`
		DryRun bool   `json:"dry_run"`
	}
	if !DecodeJSON(w, r, 1<<20, &req) {
		return
	}
	if !design.ValidName(req.Name) {
		WriteError(w, http.StatusBadRequest, "invalid design file name")
		return
	}
	engine := designsync.NewEngine(root)
	res, err := engine.PushCanvas(designsync.PushOptions{
		DesignFile: req.Name,
		Force:      req.Force,
		DryRun:     req.DryRun,
	})
	if err != nil {
		if errors.Is(err, designsync.ErrConflict) && res != nil {
			WriteJSON(w, http.StatusConflict, res)
			return
		}
		if errors.Is(err, designsync.ErrNotLinked) {
			WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

// DesignSyncPull pulls source code edits back into the design document.
func DesignSyncPull(w http.ResponseWriter, r *http.Request, root string) {
	var req struct {
		Name string `json:"name"`
	}
	if !DecodeJSON(w, r, 1<<20, &req) {
		return
	}
	if !design.ValidName(req.Name) {
		WriteError(w, http.StatusBadRequest, "invalid design file name")
		return
	}
	engine := designsync.NewEngine(root)
	res, err := engine.PullCode(designsync.PullOptions{DesignFile: req.Name})
	if err != nil {
		if errors.Is(err, designsync.ErrNotLinked) {
			WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

// DesignSyncContractCheck runs the Pixel Contract Guard against the running app.
func DesignSyncContractCheck(w http.ResponseWriter, r *http.Request, root string) {
	var req struct {
		Name   string `json:"name"`
		PageID string `json:"page_id,omitempty"`
		AppURL string `json:"app_url,omitempty"`
	}
	if !DecodeJSON(w, r, 1<<20, &req) {
		return
	}
	if !design.ValidName(req.Name) {
		WriteError(w, http.StatusBadRequest, "invalid design file name")
		return
	}
	engine := designsync.NewEngine(root)
	report, err := engine.CheckContract(r.Context(), designsync.CheckContractOptions{
		DesignFile: req.Name,
		PageID:     req.PageID,
		AppURL:     req.AppURL,
	})
	if err != nil {
		if errors.Is(err, designsync.ErrNoContracts) {
			WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, report)
}

// DesignSyncArtifact serves baseline, actual, or diff PNG images stored under
// .atlas/design/contracts/.
func DesignSyncArtifact(w http.ResponseWriter, r *http.Request, root string) {
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		WriteError(w, http.StatusBadRequest, "path is required")
		return
	}
	cleanRel := filepath.ToSlash(filepath.Clean(rel))
	if !strings.HasPrefix(cleanRel, designsync.ContractsDir+"/") || !strings.HasSuffix(strings.ToLower(cleanRel), ".png") {
		WriteError(w, http.StatusForbidden, "artifact path must be a PNG inside "+designsync.ContractsDir)
		return
	}
	abs, err := InsideRoot(root, cleanRel)
	if err != nil {
		WriteError(w, http.StatusForbidden, err.Error())
		return
	}
	data, err := os.ReadFile(abs)
	if errors.Is(err, os.ErrNotExist) {
		WriteError(w, http.StatusNotFound, "artifact not found")
		return
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
