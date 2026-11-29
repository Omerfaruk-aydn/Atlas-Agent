package copilot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// apiVersion is sent on the model listing and Auto session calls. Copilot
// does not serve Auto sessions to requests without an API version.
const apiVersion = "2026-06-01"

// maxResponseBytes bounds a model listing or session response.
const maxResponseBytes = 4 << 20

// Model is one entry of Copilot's GET /models response, reduced to the
// fields that decide whether the signed-in account may call it.
type Model struct {
	ID            string `json:"id"`
	PickerEnabled *bool  `json:"model_picker_enabled"`
	Policy        *struct {
		State string `json:"state"`
	} `json:"policy"`
	Capabilities struct {
		Type string `json:"type"`
	} `json:"capabilities"`
	SupportedEndpoints []string `json:"supported_endpoints"`
}

func (m Model) chat() bool {
	return m.Capabilities.Type == "" || m.Capabilities.Type == "chat"
}

// Entitlement is what one account may choose from.
type Entitlement struct {
	// Models are the IDs the account may name in a request.
	Models []string `json:"models,omitempty"`
	// AutoOnly marks plans without a model picker (Free and Student), which
	// only reach models through an Auto session.
	AutoOnly bool `json:"auto_only,omitempty"`
}

// Entitled reads a model listing. ok is false when the listing says nothing
// about the model picker, so that an unfamiliar response never hides models.
func Entitled(models []Model) (e Entitlement, ok bool) {
	var pickerKnown, pickable bool
	for _, m := range models {
		if !m.chat() || m.PickerEnabled == nil {
			continue
		}
		pickerKnown = true
		if !*m.PickerEnabled {
			continue
		}
		pickable = true
		// A policy that is disabled or not yet accepted rejects requests.
		if m.Policy != nil && m.Policy.State != "" && m.Policy.State != "enabled" {
			continue
		}
		e.Models = append(e.Models, m.ID)
	}
	if !pickerKnown {
		return Entitlement{}, false
	}
	if !pickable {
		return Entitlement{AutoOnly: true}, true
	}
	return e, len(e.Models) > 0
}

// APIError is a non-200 answer from the Copilot API.
type APIError struct {
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("copilot request failed: status %d: %s", e.StatusCode, e.Body)
}

// ListModels returns the models Copilot reports for the account. token is
// the short-lived Copilot token, not the GitHub one.
func ListModels(ctx context.Context, client *http.Client, baseURL, token string) ([]Model, error) {
	var out struct {
		Data []Model `json:"data"`
	}
	if err := call(ctx, client, http.MethodGet, baseURL, "/models", token, nil, &out); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(out.Data, func(m Model) bool { return m.ID == "" }), nil
}

func call(ctx context.Context, client *http.Client, method, baseURL, path, token string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(baseURL, "/")+path, body)
	if err != nil {
		return err
	}
	for k, v := range Headers() {
		req.Header.Set(k, v)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return &APIError{StatusCode: resp.StatusCode, Body: string(data)}
	}
	return json.Unmarshal(data, out)
}
