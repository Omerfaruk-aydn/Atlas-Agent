// Package chatimport reads conversation histories stored or exported by other
// coding agents (Claude Code, Claude Desktop data exports, Codex CLI, Gemini
// CLI, ChatGPT data exports and Atlas exports) so they can be imported into
// an Atlas workspace as ordinary sessions.
package chatimport

// Import limits. They bound memory use and keep one malformed file from
// monopolising the server.
const (
	MaxUploadBytes             = 32 << 20
	MaxMessagesPerConversation = 5000
	MaxMessageChars            = 200_000
	MaxLocalFileBytes          = 64 << 20
)

// Role is the speaker of one imported message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// SourceID identifies a conversation history provider.
type SourceID string

const (
	SourceClaudeCode    SourceID = "claude-code"
	SourceCodex         SourceID = "codex"
	SourceGemini        SourceID = "gemini"
	SourceClaudeExport  SourceID = "claude-export"
	SourceChatGPTExport SourceID = "chatgpt-export"
	SourceAtlasExport   SourceID = "atlas-export"
)

// Source kinds: local sources are discovered on disk, file sources are
// parsed from a file the person chooses.
const (
	SourceKindLocal = "local"
	SourceKindFile  = "file"
)

// Message is one turn of an imported conversation.
type Message struct {
	Role      Role   `json:"role"`
	Text      string `json:"text"`
	CreatedAt int64  `json:"created_at,omitempty"`
}

// Conversation is a fully parsed conversation ready to be written into an
// Atlas workspace.
type Conversation struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	Title     string    `json:"title"`
	Cwd       string    `json:"cwd,omitempty"`
	CreatedAt int64     `json:"created_at,omitempty"`
	UpdatedAt int64     `json:"updated_at,omitempty"`
	Messages  []Message `json:"messages"`
}

// Summary is the lightweight listing form of a conversation.
type Summary struct {
	ID           string `json:"id"`
	Source       string `json:"source"`
	Title        string `json:"title"`
	Cwd          string `json:"cwd,omitempty"`
	Project      string `json:"project,omitempty"`
	CreatedAt    int64  `json:"created_at,omitempty"`
	UpdatedAt    int64  `json:"updated_at,omitempty"`
	MessageCount int    `json:"message_count"`
	Preview      string `json:"preview,omitempty"`
}

// Source describes an import provider and how many local conversations it
// currently holds.
type Source struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Kind          string `json:"kind"`
	Available     bool   `json:"available"`
	Conversations int    `json:"conversations"`
	Error         string `json:"error,omitempty"`
}

// SourceDefinitions lists every supported source in display order.
func SourceDefinitions() []Source {
	return []Source{
		{
			ID:          string(SourceClaudeCode),
			Name:        "Claude Code",
			Description: "Conversations stored under ~/.claude/projects on this computer.",
			Kind:        SourceKindLocal,
		},
		{
			ID:          string(SourceCodex),
			Name:        "Codex CLI",
			Description: "Conversations stored under ~/.codex/sessions on this computer.",
			Kind:        SourceKindLocal,
		},
		{
			ID:          string(SourceGemini),
			Name:        "Gemini CLI",
			Description: "Conversations stored under ~/.gemini/tmp on this computer.",
			Kind:        SourceKindLocal,
		},
		{
			ID:          string(SourceClaudeExport),
			Name:        "Claude / Claude Desktop export",
			Description: "A conversations.json file from Claude's Export data (Settings, Privacy).",
			Kind:        SourceKindFile,
		},
		{
			ID:          string(SourceChatGPTExport),
			Name:        "ChatGPT export",
			Description: "A conversations.json file from ChatGPT's Export data.",
			Kind:        SourceKindFile,
		},
		{
			ID:          string(SourceAtlasExport),
			Name:        "Atlas export",
			Description: "An Atlas conversation export file.",
			Kind:        SourceKindFile,
		},
	}
}
