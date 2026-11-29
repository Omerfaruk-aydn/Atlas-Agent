package copilot

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// AutoModelID is the catalog ID standing for Copilot's Auto selection. The
// API does not accept it as a model name: a session names the real model.
const AutoModelID = "auto"

const (
	// sessionMargin renews a session shortly before it expires.
	sessionMargin = time.Minute
	// sessionFallbackLife applies when a session carries no expiry.
	sessionFallbackLife = 30 * time.Minute
)

// AutoRoute is the model and headers one Auto request must use.
type AutoRoute struct {
	Model string
	// ResponsesOnly marks a model served by the Responses API alone.
	ResponsesOnly bool
	Headers       map[string]string
}

// AutoRouter opens and reuses Auto sessions. Its zero value is ready to
// use and safe for concurrent calls.
type AutoRouter struct {
	mu      sync.Mutex
	key     string
	route   AutoRoute
	expires time.Time
}

// Route returns the current Auto route, opening a new session when there is
// none, when it is about to expire or when the account token changed.
func (r *AutoRouter) Route(ctx context.Context, client *http.Client, baseURL, token string) (AutoRoute, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := baseURL + "\x00" + token
	if r.key == key && time.Until(r.expires) > sessionMargin {
		return r.route, nil
	}

	var session struct {
		Token     string   `json:"session_token"`
		Selected  string   `json:"selected_model"`
		Available []string `json:"available_models"`
		ExpiresAt int64    `json:"expires_at"`
	}
	body := strings.NewReader(`{"auto_mode":{"model_hints":["auto"]}}`)
	if err := call(ctx, client, http.MethodPost, baseURL, "/models/session", token, body, &session); err != nil {
		return AutoRoute{}, err
	}
	candidates := session.Available
	if session.Selected != "" {
		candidates = append([]string{session.Selected}, candidates...)
	}
	if session.Token == "" || len(candidates) == 0 {
		return AutoRoute{}, errors.New("copilot returned an Auto session without a token or a model")
	}

	// The listing only tells which API each candidate speaks. Without it
	// the first candidate is used as is.
	models, err := ListModels(ctx, client, baseURL, token)
	if err != nil {
		models = nil
	}
	route := AutoRoute{Headers: map[string]string{
		"Copilot-Session-Token": session.Token,
		"X-GitHub-Api-Version":  apiVersion,
	}}
	for _, id := range candidates {
		i := slices.IndexFunc(models, func(m Model) bool { return m.ID == id })
		if i < 0 || len(models[i].SupportedEndpoints) == 0 {
			route.Model = id
			break
		}
		endpoints := models[i].SupportedEndpoints
		chat := slices.Contains(endpoints, "/chat/completions")
		responses := slices.Contains(endpoints, "/responses")
		if chat || responses {
			route.Model, route.ResponsesOnly = id, !chat
			break
		}
	}
	if route.Model == "" {
		return AutoRoute{}, errors.New("copilot Auto offered no model Atlas can call")
	}

	r.key, r.route = key, route
	r.expires = time.Now().Add(sessionFallbackLife)
	if session.ExpiresAt > 0 {
		r.expires = time.Unix(session.ExpiresAt, 0)
	}
	return route, nil
}
