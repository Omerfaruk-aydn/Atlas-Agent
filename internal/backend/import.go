package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/chatimport"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
)

const maxImportedConversationsPerRequest = 200

func importHome() string {
	if override := strings.TrimSpace(os.Getenv("ATLAS_CHAT_IMPORT_HOME")); override != "" {
		return override
	}
	return chatimport.DefaultHome()
}

// ImportSources lists every supported conversation import source and how
// many local conversations it currently holds.
func (b *Backend) ImportSources(workspaceID string) ([]chatimport.Source, error) {
	if _, err := b.GetWorkspace(workspaceID); err != nil {
		return nil, err
	}
	return chatimport.Sources(importHome()), nil
}

// ImportConversations lists the conversations a local source holds.
func (b *Backend) ImportConversations(workspaceID, source string) ([]chatimport.Summary, error) {
	if _, err := b.GetWorkspace(workspaceID); err != nil {
		return nil, err
	}
	if !chatimport.IsLocalSource(source) {
		return nil, fmt.Errorf("source %q is not a local conversation source", source)
	}
	return chatimport.Conversations(importHome(), source)
}

// ImportSelectedConversations parses the selected conversations from a local
// source and writes each into the workspace as its own session.
func (b *Backend) ImportSelectedConversations(ctx context.Context, workspaceID, source string, ids []string) ([]proto.ChatImportedSession, []proto.ChatImportFailure, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	if !chatimport.IsLocalSource(source) {
		return nil, nil, fmt.Errorf("source %q is not a local conversation source", source)
	}
	if len(ids) == 0 {
		return nil, nil, errors.New("select at least one conversation to import")
	}
	if len(ids) > maxImportedConversationsPerRequest {
		return nil, nil, fmt.Errorf("at most %d conversations can be imported at once", maxImportedConversationsPerRequest)
	}
	home := importHome()
	var imported []proto.ChatImportedSession
	var failures []proto.ChatImportFailure
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		conv, loadErr := chatimport.Load(home, source, id)
		if loadErr != nil {
			failures = append(failures, proto.ChatImportFailure{SourceID: id, Error: loadErr.Error()})
			continue
		}
		item, importErr := importConversation(ctx, ws, conv)
		if importErr != nil {
			failures = append(failures, proto.ChatImportFailure{Title: conv.Title, SourceID: id, Error: importErr.Error()})
			continue
		}
		imported = append(imported, item)
	}
	return imported, failures, nil
}

// ImportUploadedConversations parses an exported conversation file and writes
// every conversation it contains into the workspace.
func (b *Backend) ImportUploadedConversations(ctx context.Context, workspaceID, filename string, data []byte) ([]proto.ChatImportedSession, []proto.ChatImportFailure, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	source, convs, err := chatimport.ParseUpload(filename, data)
	if err != nil {
		return nil, nil, err
	}
	if len(convs) == 0 {
		return nil, nil, errors.New("the file contains no conversations")
	}
	var imported []proto.ChatImportedSession
	var failures []proto.ChatImportFailure
	limit := min(len(convs), maxImportedConversationsPerRequest)
	for i := 0; i < limit; i++ {
		conv := convs[i]
		if conv.Source == "" {
			conv.Source = source
		}
		item, importErr := importConversation(ctx, ws, conv)
		if importErr != nil {
			failures = append(failures, proto.ChatImportFailure{Title: conv.Title, SourceID: conv.ID, Error: importErr.Error()})
			continue
		}
		imported = append(imported, item)
	}
	if len(convs) > limit {
		failures = append(failures, proto.ChatImportFailure{Error: fmt.Sprintf("%d more conversations were skipped because one import is limited to %d", len(convs)-limit, limit)})
	}
	return imported, failures, nil
}

func importConversation(ctx context.Context, ws *Workspace, conv chatimport.Conversation) (proto.ChatImportedSession, error) {
	title := importedTitle(conv.Title)
	source := strings.TrimSpace(conv.Source)
	tags := []string{"imported"}
	if source != "" {
		tags = append(tags, "imported:"+source)
	}
	var sess session.Session
	var err error
	if tagged, ok := ws.Sessions.(session.TaggedCreator); ok {
		sess, err = tagged.CreateWithTags(ctx, title, tags)
	} else {
		sess, err = ws.Sessions.Create(ctx, title)
		if err == nil {
			err = ws.Sessions.SetTags(ctx, sess.ID, tags)
		}
	}
	if err != nil {
		return proto.ChatImportedSession{}, err
	}
	created := 0
	for _, msg := range conv.Messages {
		text := strings.TrimSpace(msg.Text)
		if text == "" {
			continue
		}
		var role message.MessageRole
		var parts []message.ContentPart
		switch msg.Role {
		case chatimport.RoleUser:
			role = message.User
			parts = []message.ContentPart{message.TextContent{Text: text}}
		case chatimport.RoleAssistant:
			role = message.Assistant
			parts = []message.ContentPart{
				message.TextContent{Text: text},
				message.Finish{Reason: message.FinishReasonEndTurn},
			}
		default:
			continue
		}
		if _, err := ws.Messages.Create(ctx, sess.ID, message.CreateMessageParams{Role: role, Parts: parts}); err != nil {
			_ = ws.Sessions.Delete(context.WithoutCancel(ctx), sess.ID)
			return proto.ChatImportedSession{}, err
		}
		created++
	}
	if created == 0 {
		_ = ws.Sessions.Delete(context.WithoutCancel(ctx), sess.ID)
		return proto.ChatImportedSession{}, errors.New("the conversation has no text messages")
	}
	return proto.ChatImportedSession{
		ID:       sess.ID,
		Title:    title,
		Messages: created,
		Source:   source,
		SourceID: conv.ID,
		Cwd:      conv.Cwd,
	}, nil
}

func importedTitle(raw string) string {
	title := strings.Join(strings.Fields(raw), " ")
	runes := []rune(title)
	if len(runes) > 120 {
		title = strings.TrimSpace(string(runes[:119])) + "…"
	}
	if title == "" {
		title = "Imported chat"
	}
	return title
}
