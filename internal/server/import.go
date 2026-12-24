package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/chatimport"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
)

const importUploadBodyLimit = 48 << 20

// handleGetWorkspaceImportSources lists the conversation import providers
// available on this computer.
//
//	@Summary		List chat import sources
//	@Tags			import
//	@Produce		json
//	@Param			id	path		string	true	"Workspace ID"
//	@Success		200	{array}		proto.ChatImportSource
//	@Failure		404	{object}	proto.Error
//	@Router			/workspaces/{id}/import/sources [get]
func (c *controllerV1) handleGetWorkspaceImportSources(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sources, err := c.backend.ImportSources(id)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	out := make([]proto.ChatImportSource, len(sources))
	for i, src := range sources {
		out[i] = proto.ChatImportSource{
			ID:            src.ID,
			Name:          src.Name,
			Description:   src.Description,
			Kind:          src.Kind,
			Available:     src.Available,
			Conversations: src.Conversations,
			Error:         src.Error,
		}
	}
	jsonEncode(w, out)
}

// handleGetWorkspaceImportConversations lists conversations found in one
// local import source.
//
//	@Summary		List importable conversations
//	@Tags			import
//	@Produce		json
//	@Param			id		path		string	true	"Workspace ID"
//	@Param			source	query		string	true	"Source ID"
//	@Success		200		{array}		proto.ChatImportSummary
//	@Failure		400		{object}	proto.Error
//	@Failure		404		{object}	proto.Error
//	@Router			/workspaces/{id}/import/conversations [get]
func (c *controllerV1) handleGetWorkspaceImportConversations(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	if source == "" {
		jsonError(w, http.StatusBadRequest, "source is required")
		return
	}
	if !chatimport.IsLocalSource(source) {
		jsonError(w, http.StatusBadRequest, "source is not a local conversation source")
		return
	}
	items, err := c.backend.ImportConversations(id, source)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	out := make([]proto.ChatImportSummary, len(items))
	for i, item := range items {
		out[i] = proto.ChatImportSummary{
			ID:           item.ID,
			Source:       item.Source,
			Title:        item.Title,
			Cwd:          item.Cwd,
			Project:      item.Project,
			CreatedAt:    item.CreatedAt,
			UpdatedAt:    item.UpdatedAt,
			MessageCount: item.MessageCount,
			Preview:      item.Preview,
		}
	}
	jsonEncode(w, out)
}

// handlePostWorkspaceImport imports selected conversations from a local
// source into the workspace.
//
//	@Summary		Import conversations
//	@Tags			import
//	@Accept			json
//	@Produce		json
//	@Param			id		path		string					true	"Workspace ID"
//	@Param			request	body		proto.ChatImportRequest	true	"Import request"
//	@Success		200		{object}	proto.ChatImportResponse
//	@Failure		400		{object}	proto.Error
//	@Failure		404		{object}	proto.Error
//	@Router			/workspaces/{id}/import [post]
func (c *controllerV1) handlePostWorkspaceImport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req proto.ChatImportRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid import request")
		return
	}
	req.Source = strings.TrimSpace(req.Source)
	if !chatimport.IsLocalSource(req.Source) {
		jsonError(w, http.StatusBadRequest, "source is not a local conversation source")
		return
	}
	if len(req.IDs) == 0 {
		jsonError(w, http.StatusBadRequest, "select at least one conversation to import")
		return
	}
	if _, err := c.backend.GetWorkspace(id); err != nil {
		c.handleError(w, r, err)
		return
	}
	imported, failures, err := c.backend.ImportSelectedConversations(r.Context(), id, req.Source, req.IDs)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	jsonEncode(w, proto.ChatImportResponse{Imported: nonNilImported(imported), Errors: failures})
}

// handlePostWorkspaceImportUpload imports conversations parsed from an
// exported chat file uploaded by the client.
//
//	@Summary		Import an exported chat file
//	@Tags			import
//	@Accept			json
//	@Produce		json
//	@Param			id		path		string							true	"Workspace ID"
//	@Param			request	body		proto.ChatImportUploadRequest	true	"Exported chat file"
//	@Success		200		{object}	proto.ChatImportResponse
//	@Failure		400		{object}	proto.Error
//	@Failure		404		{object}	proto.Error
//	@Router			/workspaces/{id}/import/upload [post]
func (c *controllerV1) handlePostWorkspaceImportUpload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req proto.ChatImportUploadRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, importUploadBodyLimit))
	if err := decoder.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			jsonError(w, http.StatusRequestEntityTooLarge, "file is too large to import")
			return
		}
		jsonError(w, http.StatusBadRequest, "invalid import file request")
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		jsonError(w, http.StatusBadRequest, "invalid import file request")
		return
	}
	if len(req.Content) == 0 {
		jsonError(w, http.StatusBadRequest, "file is empty")
		return
	}
	if len(req.Content) > chatimport.MaxUploadBytes {
		jsonError(w, http.StatusRequestEntityTooLarge, "file is larger than 32 MB")
		return
	}
	if _, err := c.backend.GetWorkspace(id); err != nil {
		c.handleError(w, r, err)
		return
	}
	imported, failures, err := c.backend.ImportUploadedConversations(r.Context(), id, req.Filename, []byte(req.Content))
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	jsonEncode(w, proto.ChatImportResponse{Imported: nonNilImported(imported), Errors: failures})
}

func nonNilImported(items []proto.ChatImportedSession) []proto.ChatImportedSession {
	if items == nil {
		return []proto.ChatImportedSession{}
	}
	return items
}
