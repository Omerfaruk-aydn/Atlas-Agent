package proto

// ChatImportSource describes one provider of importable conversations.
type ChatImportSource struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Kind          string `json:"kind"`
	Available     bool   `json:"available"`
	Conversations int    `json:"conversations"`
	Error         string `json:"error,omitempty"`
}

// ChatImportSummary is one conversation found in an import source.
type ChatImportSummary struct {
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

// ChatImportRequest asks to import selected local conversations.
type ChatImportRequest struct {
	Source string   `json:"source"`
	IDs    []string `json:"ids"`
}

// ChatImportUploadRequest carries an exported chat file's contents.
type ChatImportUploadRequest struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

// ChatImportedSession reports one conversation written into the workspace.
type ChatImportedSession struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Messages int    `json:"messages"`
	Source   string `json:"source"`
	SourceID string `json:"source_id,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
}

// ChatImportFailure reports one conversation that could not be imported.
type ChatImportFailure struct {
	Title    string `json:"title,omitempty"`
	SourceID string `json:"source_id,omitempty"`
	Error    string `json:"error"`
}

// ChatImportResponse is the result of an import request.
type ChatImportResponse struct {
	Imported []ChatImportedSession `json:"imported"`
	Errors   []ChatImportFailure   `json:"errors,omitempty"`
}
