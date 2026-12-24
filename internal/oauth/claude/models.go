package claude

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
	defaultModelsBaseURL = "https://api.anthropic.com"
	modelsPageLimit      = 1000
	maxModelPages        = 10
	modelsResponseLimit  = 4 << 20
	modelsRequestTimeout = 15 * time.Second
)

// ListModels asks Anthropic's Models API which models the signed-in
// subscription may use. The OAuth grant authenticates with a bearer token
// and the same oauth beta flag the inference requests carry, so a newly
// launched Claude model becomes visible without waiting for a catalog
// release. It returns model IDs in the order the API lists them.
func ListModels(ctx context.Context, baseURL, accessToken string) ([]string, error) {
	if accessToken == "" {
		return nil, errors.New("claude: listing models requires an access token")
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
			return nil, fmt.Errorf("claude: build model list request: %w", err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+accessToken)
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("anthropic-beta", anthropicBeta)
		req.Header.Set("User-Agent", "claude-cli/"+claudeCodeVersion+" (external, cli)")

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("claude: model list request: %w", err)
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, modelsResponseLimit+1))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("claude: read model list response: %w", readErr)
		}
		if len(data) > modelsResponseLimit {
			return nil, errors.New("claude: model list response is too large")
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("claude: model list returned status %d", resp.StatusCode)
		}
		var body struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err := json.Unmarshal(data, &body); err != nil {
			return nil, fmt.Errorf("claude: decode model list response: %w", err)
		}
		for _, m := range body.Data {
			if m.ID == "" || seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
		if !body.HasMore || body.LastID == "" || body.LastID == afterID || page == maxModelPages-1 {
			break
		}
		afterID = body.LastID
	}
	return ids, nil
}
