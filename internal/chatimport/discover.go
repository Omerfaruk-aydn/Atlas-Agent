package chatimport

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

var localSourceDirs = map[SourceID]string{
	SourceClaudeCode: filepath.Join(".claude", "projects"),
	SourceCodex:      filepath.Join(".codex", "sessions"),
	SourceGemini:     filepath.Join(".gemini", "tmp"),
}

// DefaultHome returns the current user's home directory.
func DefaultHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// IsLocalSource reports whether id names a source discovered on disk.
func IsLocalSource(id string) bool {
	_, ok := localSourceDirs[SourceID(id)]
	return ok
}

// SourceRoot returns the directory a local source reads from.
func SourceRoot(home string, source SourceID) (string, bool) {
	if home == "" {
		home = DefaultHome()
	}
	rel, ok := localSourceDirs[source]
	if !ok || home == "" {
		return "", false
	}
	return filepath.Join(home, rel), true
}

// Sources lists every supported import provider with the number of local
// conversations currently available.
func Sources(home string) []Source {
	if home == "" {
		home = DefaultHome()
	}
	defs := SourceDefinitions()
	out := make([]Source, 0, len(defs))
	for _, def := range defs {
		src := def
		if src.Kind == SourceKindFile {
			src.Available = true
			out = append(out, src)
			continue
		}
		root, ok := SourceRoot(home, SourceID(src.ID))
		if !ok {
			out = append(out, src)
			continue
		}
		info, err := os.Stat(root)
		if err != nil {
			if !os.IsNotExist(err) {
				src.Error = err.Error()
			}
			out = append(out, src)
			continue
		}
		if !info.IsDir() {
			src.Error = "not a directory"
			out = append(out, src)
			continue
		}
		src.Available = true
		src.Conversations = countCandidates(root, SourceID(src.ID))
		out = append(out, src)
	}
	return out
}

func countCandidates(root string, source SourceID) int {
	count := 0
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if isCandidate(source, path) {
			count++
		}
		return nil
	})
	return count
}

func isCandidate(source SourceID, path string) bool {
	base := filepath.Base(path)
	switch source {
	case SourceClaudeCode:
		if hasPathSegment(path, "subagents") {
			return false
		}
		return strings.EqualFold(filepath.Ext(base), ".jsonl")
	case SourceCodex:
		return strings.EqualFold(filepath.Ext(base), ".jsonl")
	case SourceGemini:
		if !strings.EqualFold(filepath.Ext(base), ".json") {
			return false
		}
		parent := filepath.Base(filepath.Dir(path))
		return strings.EqualFold(parent, "chats") || strings.HasPrefix(base, "session-")
	default:
		return false
	}
}

func hasPathSegment(path, name string) bool {
	for _, segment := range strings.Split(filepath.ToSlash(filepath.Dir(path)), "/") {
		if strings.EqualFold(segment, name) {
			return true
		}
	}
	return false
}

type cachedConversations struct {
	modTime int64
	size    int64
	convs   []Conversation
	err     error
}

var conversationCache sync.Map // path -> cachedConversations

// Conversations lists the conversations a local source holds, newest first.
func Conversations(home, sourceID string) ([]Summary, error) {
	source := SourceID(sourceID)
	root, ok := SourceRoot(home, source)
	if !ok {
		return nil, fmt.Errorf("unknown local source %q", sourceID)
	}
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []Summary{}, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("the source directory is not a directory")
	}
	var out []Summary
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry == nil || entry.IsDir() {
			return nil
		}
		if !isCandidate(source, path) {
			return nil
		}
		convs, err := parseLocalFile(source, path)
		if err != nil {
			return nil
		}
		for _, conv := range convs {
			out = append(out, Summarize(conv))
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
	})
	return out, nil
}

// Load parses one local conversation by the ID a summary listed.
func Load(home, sourceID, conversationID string) (Conversation, error) {
	source := SourceID(sourceID)
	root, ok := SourceRoot(home, source)
	if !ok {
		return Conversation{}, fmt.Errorf("unknown local source %q", sourceID)
	}
	path := filepath.Clean(conversationID)
	if !filepath.IsAbs(path) {
		return Conversation{}, errors.New("conversation path must be absolute")
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return Conversation{}, errors.New("conversation is outside the source directory")
	}
	if !isCandidate(source, path) {
		return Conversation{}, errors.New("conversation file is not part of this source")
	}
	convs, err := parseLocalFile(source, path)
	if err != nil {
		return Conversation{}, err
	}
	if len(convs) == 0 {
		return Conversation{}, errors.New("no messages found in conversation")
	}
	return convs[0], nil
}

func parseLocalFile(source SourceID, path string) ([]Conversation, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > MaxLocalFileBytes {
		return nil, errors.New("file is too large")
	}
	if cached, ok := conversationCache.Load(path); ok {
		entry := cached.(cachedConversations)
		if entry.modTime == info.ModTime().UnixNano() && entry.size == info.Size() {
			return cloneConversations(entry.convs), entry.err
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var convs []Conversation
	switch source {
	case SourceClaudeCode:
		conv, parseErr := parseClaudeCode(data, path)
		if parseErr == nil {
			convs = []Conversation{conv}
		}
		err = parseErr
	case SourceCodex:
		conv, parseErr := parseCodex(data, path)
		if parseErr == nil {
			convs = []Conversation{conv}
		}
		err = parseErr
	case SourceGemini:
		conv, parseErr := parseGemini(data, path)
		if parseErr == nil {
			convs = []Conversation{conv}
		}
		err = parseErr
	default:
		err = errors.New("unknown local source")
	}
	if err == nil {
		for i := range convs {
			c := &convs[i]
			c.ID = path
			c.Source = string(source)
			if c.Title == "" {
				c.Title = titleFrom(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
			}
			if c.Title == "" {
				c.Title = "Imported chat"
			}
			if c.CreatedAt == 0 || c.UpdatedAt == 0 {
				mod := info.ModTime().UnixMilli()
				if c.CreatedAt == 0 {
					c.CreatedAt = mod
				}
				if c.UpdatedAt == 0 {
					c.UpdatedAt = mod
				}
			}
		}
	}
	conversationCache.Store(path, cachedConversations{modTime: info.ModTime().UnixNano(), size: info.Size(), convs: cloneConversations(convs), err: err})
	return convs, err
}

func cloneConversations(in []Conversation) []Conversation {
	if in == nil {
		return nil
	}
	out := make([]Conversation, len(in))
	for i, conv := range in {
		copyConv := conv
		if conv.Messages != nil {
			copyConv.Messages = append([]Message(nil), conv.Messages...)
		}
		out[i] = copyConv
	}
	return out
}

// Summarize turns a parsed conversation into its listing form.
func Summarize(conv Conversation) Summary {
	out := Summary{
		ID:           conv.ID,
		Source:       conv.Source,
		Title:        conv.Title,
		Cwd:          conv.Cwd,
		CreatedAt:    conv.CreatedAt,
		UpdatedAt:    conv.UpdatedAt,
		MessageCount: len(conv.Messages),
	}
	if conv.Cwd != "" {
		out.Project = filepath.Base(filepath.Clean(conv.Cwd))
	}
	if out.Title == "" {
		out.Title = titleFromFirstUser(conv.Messages)
	}
	for _, m := range conv.Messages {
		if m.Role == RoleUser && strings.TrimSpace(m.Text) != "" {
			out.Preview = truncatePreview(m.Text, 180)
			break
		}
	}
	return out
}

func truncatePreview(text string, limit int) string {
	line := singleLine(text)
	runes := []rune(line)
	if len(runes) <= limit {
		return line
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}
