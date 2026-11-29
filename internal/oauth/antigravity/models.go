package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strings"
)

// modelsEndpoint is the backend that serves generation, and so the one whose
// model list applies. A var so a test can point it at an httptest.Server.
var modelsEndpoint = "https://daily-cloudcode-pa.googleapis.com"

// AccountModels is what the signed-in account reports about itself.
type AccountModels struct {
	// Tier is the account's current plan tier, empty when unknown.
	Tier string
	// IDs are the model route IDs the backend lists for the account.
	IDs []string
}

// ListAccountModels asks which model routes the account is offered. Both
// client identities are queried because the backend serves some routes (the
// Gemini 4 family) to the CLI client only; if either query fails the result
// is an error, as a partial list would hide usable models.
func ListAccountModels(ctx context.Context, accessToken, project string) (AccountModels, error) {
	var out AccountModels
	cli := "antigravity/cli/1.4.8 (aidev_client; os_type=" + runtime.GOOS + "; arch=" + runtime.GOARCH + "; auth_method=consumer)"
	for _, userAgent := range []string{"", cli} {
		ids, err := fetchAvailableModels(ctx, accessToken, project, userAgent)
		if err != nil {
			return AccountModels{}, err
		}
		out.IDs = append(out.IDs, ids...)
	}
	slices.Sort(out.IDs)
	out.IDs = slices.Compact(out.IDs)
	if len(out.IDs) == 0 {
		return AccountModels{}, errors.New("fetchAvailableModels listed no models")
	}

	// The tier only narrows the list further, so failing to read it is fine.
	load, err := postCodeAssist[loadCodeAssistResponse](ctx, accessToken, "loadCodeAssist", loadCodeAssistRequest{Metadata: metadata()})
	if err == nil {
		switch {
		case load.PaidTier != nil && load.PaidTier.ID != "":
			out.Tier = load.PaidTier.ID
		case load.CurrentTier != nil:
			out.Tier = load.CurrentTier.ID
		}
	}
	return out, nil
}

func fetchAvailableModels(ctx context.Context, accessToken, project, userAgent string) ([]string, error) {
	payload, err := json.Marshal(map[string]string{"project": project})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		modelsEndpoint+"/v1internal:fetchAvailableModels", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for k, v := range RequestHeaders() {
		req.Header.Set(k, v)
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetchAvailableModels failed: %s", resp.Status)
	}
	var body struct {
		Models map[string]struct {
			IsInternal bool `json:"isInternal"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode fetchAvailableModels response: %w", err)
	}
	var ids []string
	for id, m := range body.Models {
		if !m.IsInternal && !strings.Contains(id, "-disabled") {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
