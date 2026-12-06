package config

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

func TestStripRoleReference(t *testing.T) {
	cases := map[string]string{
		"@research": "research",
		"research":  "research",
		"  @slow ":  "slow",
		"":          "",
	}
	for in, want := range cases {
		if got := StripRoleReference(in); got != want {
			t.Errorf("StripRoleReference(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveRoleEmptyName(t *testing.T) {
	c := &Config{}
	if _, ok := c.ResolveRole(""); ok {
		t.Error("expected ResolveRole(\"\") to report not found")
	}
	if _, ok := c.ResolveRole("@"); ok {
		t.Error("expected ResolveRole(\"@\") to report not found")
	}
}

func TestResolveRoleLargeAndSmall(t *testing.T) {
	c := &Config{
		Models: map[SelectedModelType]SelectedModel{
			SelectedModelTypeLarge: {Model: "gpt-5", Provider: "openai"},
			SelectedModelTypeSmall: {Model: "gpt-5-mini", Provider: "openai"},
		},
	}

	got, ok := c.ResolveRole("large")
	if !ok || got.Model != "gpt-5" {
		t.Errorf("ResolveRole(\"large\") = %+v, %v", got, ok)
	}

	got, ok = c.ResolveRole("@small")
	if !ok || got.Model != "gpt-5-mini" {
		t.Errorf("ResolveRole(\"@small\") = %+v, %v", got, ok)
	}
}

func TestResolveRoleCustom(t *testing.T) {
	c := &Config{
		Options: &Options{
			ModelRoles: map[string]SelectedModel{
				"research": {Model: "o3", Provider: "openai"},
			},
		},
	}

	got, ok := c.ResolveRole("@research")
	if !ok || got.Model != "o3" || got.Provider != "openai" {
		t.Errorf("ResolveRole(\"@research\") = %+v, %v", got, ok)
	}

	if _, ok := c.ResolveRole("frontend"); ok {
		t.Error("expected an unconfigured role to report not found")
	}
}

func TestResolveRoleNoOptions(t *testing.T) {
	c := &Config{}
	if _, ok := c.ResolveRole("research"); ok {
		t.Error("expected ResolveRole to report not found when Options is nil")
	}
}

// A role saved with display names, as "Chatgpt" and "GPT-6 Luna", resolves to
// the provider and model IDs instead of failing with "provider is not
// configured".
func TestResolveRoleAcceptsDisplayNames(t *testing.T) {
	c := &Config{
		Options: &Options{
			ModelRoles: map[string]SelectedModel{
				"compact": {Provider: "Chatgpt", Model: "GPT-6 Luna"},
				"exact":   {Provider: "chatgpt", Model: "gpt-6-luna"},
				"unknown": {Provider: "nowhere", Model: "x"},
			},
		},
		Providers: csync.NewMapFrom(map[string]ProviderConfig{
			"chatgpt": {ID: "chatgpt", Name: "ChatGPT", Models: []catwalk.Model{{ID: "gpt-6-luna", Name: "GPT-6 Luna"}}},
		}),
	}

	got, ok := c.ResolveRole("compact")
	if !ok || got.Provider != "chatgpt" || got.Model != "gpt-6-luna" {
		t.Errorf("ResolveRole(\"compact\") = %+v, %v", got, ok)
	}
	if got, _ := c.ResolveRole("exact"); got.Provider != "chatgpt" || got.Model != "gpt-6-luna" {
		t.Errorf("an exact selection changed: %+v", got)
	}
	if got, _ := c.ResolveRole("unknown"); got.Provider != "nowhere" || got.Model != "x" {
		t.Errorf("an unknown selection changed: %+v", got)
	}
}

func TestResolveRoleDirectProviderModel(t *testing.T) {
	providers := csync.NewMap[string, ProviderConfig]()
	providers.Set("openai", ProviderConfig{ID: "openai", Models: []catwalk.Model{{ID: "o3"}}})
	providers.Set("off", ProviderConfig{ID: "off", Disable: true, Models: []catwalk.Model{{ID: "m"}}})
	c := &Config{Providers: providers}

	got, ok := c.ResolveRole("openai/o3")
	if !ok || got.Provider != "openai" || got.Model != "o3" {
		t.Errorf("ResolveRole(\"openai/o3\") = %+v, %v", got, ok)
	}
	for _, ref := range []string{"openai/missing", "nope/o3", "off/m", "openai/", "/o3"} {
		if _, ok := c.ResolveRole(ref); ok {
			t.Errorf("ResolveRole(%q) resolved, want not found", ref)
		}
	}
}
