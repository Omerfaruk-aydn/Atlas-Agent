package styles

import "testing"

func TestThemeRegistry(t *testing.T) {
	t.Parallel()

	names := ThemeNames()
	if len(names) != 4 {
		t.Fatalf("expected 4 themes, got %d: %v", len(names), names)
	}
	if names[0] != "atlas" {
		t.Fatalf("default theme must be atlas, got %q", names[0])
	}
	for _, name := range names {
		if _, ok := ThemeByName(name); !ok {
			t.Fatalf("ThemeByName(%q) should succeed", name)
		}
	}
	if _, ok := ThemeByName("Ember"); !ok {
		t.Fatal("labels must be accepted")
	}
	if _, ok := ThemeByName("does-not-exist"); ok {
		t.Fatal("unknown theme should fail")
	}
}
