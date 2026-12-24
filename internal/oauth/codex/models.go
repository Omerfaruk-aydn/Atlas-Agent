package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultModelsBaseURL = "https://chatgpt.com/backend-api/codex"
	// modelsClientVersion is the client_version the Codex backend expects
	// on its listing request; the server uses it to shape the catalog.
	modelsClientVersion  = "0.99.0"
	modelsResponseLimit  = 4 << 20
	modelsRequestTimeout = 15 * time.Second
)

// ListModels asks the ChatGPT backend which Codex models the signed-in
// account may use. It mirrors GET {base}/models?client_version=... from the
// official Codex CLI, carrying the account id and originator headers the
// backend requires, and keeps only models the server marks as listed and
// callable through the API.
func ListModels(ctx context.Context, baseURL, accessToken, accountID string) ([]string, error) {
	if accessToken == "" {
		return nil, errors.New("chatgpt: listing models requires an access token")
	}
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		base = defaultModelsBaseURL
	}
	endpoint := base + "/models?client_version=" + url.QueryEscape(modelsClientVersion)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("chatgpt: build model list request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("originator", "codex_cli_rs")
	req.Header.Set("User-Agent", "codex_cli_rs/"+modelsClientVersion)
	if accountID != "" {
		req.Header.Set("chatgpt-account-id", accountID)
	}

	client := &http.Client{Timeout: modelsRequestTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("chatgpt: model list request: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, modelsResponseLimit+1))
	resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("chatgpt: read model list response: %w", readErr)
	}
	if len(data) > modelsResponseLimit {
		return nil, errors.New("chatgpt: model list response is too large")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("chatgpt: model list returned status %d", resp.StatusCode)
	}
	var body struct {
		Models []struct {
			Slug           string `json:"slug"`
			ID             string `json:"id"`
			Visibility     string `json:"visibility"`
			SupportedInAPI *bool  `json:"supported_in_api"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, fmt.Errorf("chatgpt: decode model list response: %w", err)
	}
	var ids []string
	seen := map[string]bool{}
	for _, m := range body.Models {
		id := m.Slug
		if id == "" {
			id = m.ID
		}
		if id == "" || seen[id] {
			continue
		}
		if m.Visibility != "" && !strings.EqualFold(m.Visibility, "list") {
			continue
		}
		if m.SupportedInAPI != nil && !*m.SupportedInAPI {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}
