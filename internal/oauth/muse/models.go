package muse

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
	defaultModelsBaseURL = "https://api.meta.ai"
	modelsPageLimit      = 1000
	maxModelPages        = 10
	modelsResponseLimit  = 4 << 20
	modelsRequestTimeout = 15 * time.Second
)

// ListModels asks Meta's Anthropic-compatible Models API which Muse models
// the signed-in subscription may use. The minted Model API key travels as
// the bearer credential, exactly as it does on inference requests.
func ListModels(ctx context.Context, baseURL, accessToken string) ([]string, error) {
	if accessToken == "" {
		return nil, errors.New("muse: listing models requires an access token")
	}
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		base = defaultModelsBaseURL
	}
	base = strings.TrimSuffix(base, "/v1")

	client := &http.Client{Timeout: modelsRequestTimeout}
	var ids []string
	seen := map[string]bool{}
	afterID := ""
	for page := range maxModelPages {
		endpoint := base + "/v1/models?limit=" + fmt.Sprintf("%d", modelsPageLimit)
		if afterID != "" {
			endpoint += "&after_id=" + url.QueryEscape(afterID)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("muse: build model list request: %w", err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+accessToken)
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("User-Agent", userAgent)

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("muse: model list request: %w", err)
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, modelsResponseLimit+1))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("muse: read model list response: %w", readErr)
		}
		if len(data) > modelsResponseLimit {
			return nil, errors.New("muse: model list response is too large")
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("muse: model list returned status %d", resp.StatusCode)
		}
		var body struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			Models []struct {
				ID   string `json:"id"`
				Slug string `json:"slug"`
			} `json:"models"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err := json.Unmarshal(data, &body); err != nil {
			return nil, fmt.Errorf("muse: decode model list response: %w", err)
		}
		for _, m := range body.Data {
			if m.ID == "" || seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
		for _, m := range body.Models {
			id := m.ID
			if id == "" {
				id = m.Slug
			}
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
		if !body.HasMore || body.LastID == "" || body.LastID == afterID || page == maxModelPages-1 {
			break
		}
		afterID = body.LastID
	}
	return ids, nil
}
