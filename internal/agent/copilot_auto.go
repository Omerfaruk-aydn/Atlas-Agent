package agent

import (
	"context"
	"errors"
	"maps"
	"net/http"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/copilot"
)

// copilotAutoProvider serves Copilot's Auto selection. Plans without a model
// picker reject requests that name a model, so each request asks the current
// Auto session which model to call and carries that session's token.
type copilotAutoProvider struct {
	fantasy.Provider
	baseURL string
	token   string
	client  *http.Client
	router  *copilot.AutoRouter
	// build returns the provider for one route.
	build func(route copilot.AutoRoute) (fantasy.Provider, error)
}

// LanguageModel implements fantasy.Provider. Models other than Auto go to
// the wrapped provider unchanged.
func (p *copilotAutoProvider) LanguageModel(ctx context.Context, modelID string) (fantasy.LanguageModel, error) {
	if modelID != copilot.AutoModelID {
		return p.Provider.LanguageModel(ctx, modelID)
	}
	return &copilotAutoModel{provider: p}, nil
}

type copilotAutoModel struct {
	provider *copilotAutoProvider
}

func (m *copilotAutoModel) Model() string    { return copilot.AutoModelID }
func (m *copilotAutoModel) Provider() string { return m.provider.Name() }

func (m *copilotAutoModel) resolve(ctx context.Context) (fantasy.LanguageModel, error) {
	p := m.provider
	route, err := p.router.Route(ctx, p.client, p.baseURL, p.token)
	if err != nil {
		// Keep the status so an expired token is refreshed and retried.
		var apiErr *copilot.APIError
		if errors.As(err, &apiErr) {
			return nil, &fantasy.ProviderError{Title: "Copilot Auto", Message: apiErr.Error(), StatusCode: apiErr.StatusCode}
		}
		return nil, err
	}
	provider, err := p.build(route)
	if err != nil {
		return nil, err
	}
	return provider.LanguageModel(ctx, route.Model)
}

// Generate implements fantasy.LanguageModel.
func (m *copilotAutoModel) Generate(ctx context.Context, call fantasy.Call) (*fantasy.Response, error) {
	model, err := m.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return model.Generate(ctx, call)
}

// Stream implements fantasy.LanguageModel.
func (m *copilotAutoModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	model, err := m.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return model.Stream(ctx, call)
}

// GenerateObject implements fantasy.LanguageModel.
func (m *copilotAutoModel) GenerateObject(ctx context.Context, call fantasy.ObjectCall) (*fantasy.ObjectResponse, error) {
	model, err := m.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return model.GenerateObject(ctx, call)
}

// StreamObject implements fantasy.LanguageModel.
func (m *copilotAutoModel) StreamObject(ctx context.Context, call fantasy.ObjectCall) (fantasy.ObjectStreamResponse, error) {
	model, err := m.resolve(ctx)
	if err != nil {
		return nil, err
	}
	return model.StreamObject(ctx, call)
}

// withRouteHeaders returns headers with the route's session headers added.
func withRouteHeaders(headers map[string]string, route copilot.AutoRoute) map[string]string {
	out := maps.Clone(headers)
	if out == nil {
		out = map[string]string{}
	}
	maps.Copy(out, route.Headers)
	return out
}
