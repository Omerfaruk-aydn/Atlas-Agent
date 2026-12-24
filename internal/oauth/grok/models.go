package grok

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultModelsBaseURL = "https://api.x.ai/v1"
	modelsResponseLimit  = 4 << 20
	modelsRequestTimeout = 15 * time.Second
)

// ListModels asks xAI's OpenAI-compatible /models endpoint which models the
// signed-in SuperGrok or X Premium account may use. The OAuth access token
// is a plain bearer credential for api.x.ai, so the same request works with
// no API key.
func ListModels(ctx context.Context, baseURL, accessToken string) ([]string, error) {
	if accessToken == "" {
		return nil, errors.New("grok: listing models requires an access token")
	}
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		base = defaultModelsBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, fmt.Errorf("grok: build model list request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)

	client := &http.Client{Timeout: modelsRequestTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("grok: model list request: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, modelsResponseLimit+1))
	resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("grok: read model list response: %w", readErr)
	}
	if len(data) > modelsResponseLimit {
		return nil, errors.New("grok: model list response is too large")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("grok: model list returned status %d", resp.StatusCode)
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, fmt.Errorf("grok: decode model list response: %w", err)
	}
	var ids []string
	seen := map[string]bool{}
	for _, m := range body.Data {
		if m.ID == "" || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		ids = append(ids, m.ID)
	}
	for _, m := range body.Models {
		if m.ID == "" || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		ids = append(ids, m.ID)
	}
	return ids, nil
}
