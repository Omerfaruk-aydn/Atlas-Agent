package harnesstune

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/stretchr/testify/require"
)

// jsonFieldType follows a JSON path through a struct type by its json tags.
func jsonFieldType(t reflect.Type, path []string) (reflect.Type, bool) {
	for _, seg := range path {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return nil, false
		}
		found := false
		for i := range t.NumField() {
			tag, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
			if tag == seg {
				t, found = t.Field(i).Type, true
				break
			}
		}
		if !found {
			return nil, false
		}
	}
	return t, true
}

func TestCatalogPathsExist(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, k := range Catalog() {
		require.False(t, seen[k.ID], "duplicate knob %s", k.ID)
		seen[k.ID] = true
		if k.Gate != "" {
			require.Equal(t, "gate."+k.Gate, k.ID)
			require.NoError(t, (&config.Harness{DisabledGates: []string{k.Gate}}).ValidateAblation(), k.ID)
			continue
		}
		typ, ok := jsonFieldType(reflect.TypeFor[config.Options](), k.Path)
		require.True(t, ok, "knob %s has no field in config.Options", k.ID)
		for _, v := range k.Values {
			want := typ
			for want.Kind() == reflect.Pointer {
				want = want.Elem()
			}
			switch v.(type) {
			case bool:
				require.Equal(t, reflect.Bool, want.Kind(), k.ID)
			case int:
				require.Contains(t, []reflect.Kind{reflect.Int, reflect.Int64}, want.Kind(), k.ID)
			}
		}
		require.True(t, slices.ContainsFunc(k.Values, func(v any) bool { return reflect.DeepEqual(v, k.Default) }), "%s must include its default so a tuned value can be reset", k.ID)
	}
}

func TestEveryVariantFragmentIsValidConfig(t *testing.T) {
	t.Parallel()
	space := SearchSpace{Capabilities: Capabilities{CapRouter: true, CapAdvisor: true, CapEscalator: true}}
	for _, v := range SingleFactor(nil, space, 1000) {
		frag, err := v.Apply(nil).Fragment()
		require.NoError(t, err, v.ID)
		require.NoError(t, ValidateFragment(frag), "%s: %s", v.ID, frag)
	}
}

func TestFragmentShape(t *testing.T) {
	t.Parallel()
	frag, err := Overrides{"harness.red_green": true, "gate.evaluator": true, "gate.contract": true, "gate.advisor": false, "router.min_dwell_steps": 6}.Fragment()
	require.NoError(t, err)
	require.JSONEq(t, `{"options":{"harness":{"red_green":true,"disabled_gates":["contract","evaluator"]},"router":{"min_dwell_steps":6}}}`, string(frag))
	empty, err := Overrides{}.Fragment()
	require.NoError(t, err)
	require.JSONEq(t, `{}`, string(empty))
}

func TestOverridesRejectUnknownAndInvalid(t *testing.T) {
	t.Parallel()
	require.ErrorContains(t, Overrides{"harness.nope": true}.Validate(), "unknown tuning knob")
	require.ErrorContains(t, Overrides{"harness.no_progress_steps": 7}.Validate(), "not allowed")
	require.ErrorContains(t, Overrides{"harness.red_green": "yes"}.Validate(), "not allowed")
	require.NoError(t, Overrides{"harness.no_progress_steps": float64(16)}.Validate(), "decoded JSON numbers are accepted")
}

func TestValidateFragmentRejectsUnknownKeys(t *testing.T) {
	t.Parallel()
	require.Error(t, ValidateFragment(json.RawMessage(`{"options":{"harness":{"not_a_field":true}}}`)))
	require.Error(t, ValidateFragment(json.RawMessage(`{"options":{"harness":{"disabled_gates":["bogus"]}}}`)))
	require.NoError(t, ValidateFragment(json.RawMessage(`{"options":{"harness":{"red_green":true}}}`)))
}

func TestDiff(t *testing.T) {
	t.Parallel()
	diff := Diff(Overrides{"harness.red_green": true}, Overrides{"harness.victory_audit": true})
	require.Equal(t, []Change{{Knob: "harness.red_green", From: true, To: false}, {Knob: "harness.victory_audit", From: false, To: true}}, diff)
	require.Empty(t, Diff(Overrides{"harness.red_green": false}, Overrides{}), "an override equal to the default is no change")
}
