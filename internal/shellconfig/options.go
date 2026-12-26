package shellconfig

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/i18n"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speech"
)

// handleOption implements the `option` builtin.
//
// Usage: option <key> <value>
//
// Sets a single option field. The key is a kebab-case name; for list fields
// (context-path, disable-skill, etc.) each call appends to the list.
//
// "option reset <list-key>" wipes a list back to empty, dropping values set
// earlier in the script or via source. Values added after the reset are kept.
//
// Some config fields are phrased negatively (disable_metrics). Those are
// exposed positively — the user sets "metrics false" and it is stored as
// "disable_metrics true".
//
// Examples:
//
//	option data-directory .atlas
//	option context-path .cursorrules
//	option reset skill-path
//	option metrics false
//	option debug true
//	option auto-lsp false
//	option notifications sound
//	option notification-sound finished ~/sounds/done.wav
//
// Boolean shortcuts: for boolean fields, omitting the value sets it to true.
func handleOption(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	b := configBuilderFromCtx(ctx)
	if b == nil {
		return nil
	}
	if len(args) < 2 {
		return usage(stderr, "usage: option <key> [value]")
	}

	key := args[1]
	o := b.section("options")

	if key == "ui" {
		return optionUI(o, args, stderr)
	}
	if key == "voice" {
		if len(args) != 4 {
			return usage(stderr, "usage: option voice <backend|model-dir|runtime-dir|language|max-seconds> <value>")
		}
		voice := childMap(o, "voice")
		switch args[2] {
		case "backend":
			if err := (speech.DictationOptions{Backend: args[3]}).Validate(); err != nil {
				return usage(stderr, err.Error())
			}
			voice["backend"] = args[3]
		case "model-dir", "runtime-dir":
			voice[strings.ReplaceAll(args[2], "-", "_")] = args[3]
		case "language":
			if err := (speech.DictationOptions{Language: args[3]}).Validate(); err != nil {
				return usage(stderr, err.Error())
			}
			voice["language"] = args[3]
		case "max-seconds":
			n, err := strconv.Atoi(args[3])
			if err != nil || n < 1 || n > 180 {
				return usage(stderr, "option voice max-seconds expects an integer between 1 and 180")
			}
			voice["max_seconds"] = n
		default:
			return usage(stderr, "unknown voice option; expected backend, model-dir, runtime-dir, language or max-seconds")
		}
		return nil
	}
	if key == "execution" {
		return optionExecution(ctx, o, args, stderr)
	}
	if key == "notification-sound" {
		if len(args) != 4 {
			return usage(stderr, "usage: option notification-sound <permission|question|finished> <file.wav>")
		}
		switch args[2] {
		case "permission", "question", "finished":
		default:
			return usage(stderr, "option notification-sound expects permission, question or finished")
		}
		childMap(o, "notification_sounds")[args[2]] = args[3]
		slog.Info("Option set in shell config", "key", key, "event", args[2], "value", args[3])
		return nil
	}

	// "option reset <key>" wipes a list back to empty. Because the builder
	// applies operations in execution order, this is just an assignment:
	// values added after the reset are kept, earlier ones are dropped.
	if key == "reset" {
		if len(args) < 3 {
			return usage(stderr, "usage: option reset <list-key>")
		}
		target := args[2]
		spec, ok := optionSpecs[target]
		if !ok {
			return usage(stderr, fmt.Sprintf("option: unknown key %q", target))
		}
		if spec.kind != optList {
			return usage(stderr, fmt.Sprintf("option: reset only applies to list options, %q is not one", target))
		}
		o[spec.jsonKey] = []any{}
		slog.Info("Option list reset in shell config", "key", target)
		return nil
	}

	// Determine the value.
	var val string
	if len(args) >= 3 {
		val = args[2]
	}

	if key == "attribution-trailer-style" {
		if val == "" {
			return usage(stderr, "option: attribution-trailer-style requires a value")
		}
		switch val {
		case "none", "co-authored-by", "assisted-by":
		default:
			return usage(stderr, fmt.Sprintf("option: attribution-trailer-style expects none, co-authored-by, or assisted-by, got %q", val))
		}
		attribution := childMap(o, "attribution")
		if _, ok := attribution["generated_with"]; !ok {
			attribution["generated_with"] = true
		}
		attribution["trailer_style"] = val
		slog.Info("Option set in shell config", "key", key, "value", val)
		return nil
	}

	if key == "audit-mode" {
		switch val {
		case "off", "normal", "strict":
		default:
			return usage(stderr, "option: audit-mode expects off, normal, or strict")
		}
		o["audit_mode"] = val
		slog.Info("Option set in shell config", "key", key, "value", val)
		return nil
	}

	if key == "harness-disable-gate" {
		if val != "evaluator" && val != "contract" && val != "advisor" && val != "goal_judge" && val != "escalator" && val != "lint_fix" && val != "mutation" {
			return usage(stderr, "unsupported harness gate ablation")
		}
		harness := childMap(o, "harness")
		harness["disabled_gates"] = appendArr(harness, "disabled_gates", val)
		return nil
	}

	if key == "harness-trace" || key == "harness-lint-fix" || key == "harness-mutation" || key == "harness-red-green" || key == "harness-fuzz-hints" || key == "harness-stall-oracle" || key == "harness-evaluator-repair" {
		enabled := true
		if val != "" {
			parsed, err := parseBool(val)
			if err != nil {
				return usage(stderr, "option harness-trace expects true/false")
			}
			enabled = parsed
		}
		childMap(o, "harness")[strings.ReplaceAll(strings.TrimPrefix(key, "harness-"), "-", "_")] = enabled
		return nil
	}
	if key == "harness-lint-command" || key == "harness-mutation-command" || key == "harness-completion-command" {
		name := strings.ReplaceAll(strings.TrimPrefix(key, "harness-"), "-", "_")
		h := childMap(o, "harness")
		if key == "harness-completion-command" {
			h["completion_commands"] = appendArr(h, "completion_commands", val)
		} else {
			h[name] = val
		}
		return nil
	}
	if key == "harness-lint-timeout-seconds" || key == "harness-completion-timeout-seconds" || key == "harness-mutation-max" || key == "harness-mutation-timeout-seconds" || key == "harness-no-progress-steps" || key == "harness-attachment-reference-bytes" || key == "harness-idle-compact-minutes" || key == "harness-idle-compact-tokens" || key == "harness-max-gate-continuations" {
		n, err := strconv.Atoi(val)
		minimum := 0
		if key == "harness-attachment-reference-bytes" || key == "harness-max-gate-continuations" {
			minimum = -1
		}
		if err != nil || n < minimum {
			return usage(stderr, "harness budget expects an integer within the configured limit")
		}
		childMap(o, "harness")[strings.ReplaceAll(strings.TrimPrefix(key, "harness-"), "-", "_")] = n
		return nil
	}

	if key == "attribution-generated-with" {
		bv := true
		if val != "" {
			parsed, err := parseBool(val)
			if err != nil {
				return usage(stderr, fmt.Sprintf("option: attribution-generated-with expects true/false, got %q", val))
			}
			bv = parsed
		}
		childMap(o, "attribution")["generated_with"] = bv
		slog.Info("Option set in shell config", "key", key, "value", bv)
		return nil
	}

	spec, ok := optionSpecs[key]
	if !ok {
		return usage(stderr, fmt.Sprintf("option: unknown key %q", key))
	}

	switch spec.kind {
	case optList:
		if val == "" {
			return usage(stderr, fmt.Sprintf("option: %s requires a value", key))
		}
		o[spec.jsonKey] = appendArr(o, spec.jsonKey, val)
		slog.Info("Option set in shell config", "key", key, "value", val)
		return nil

	case optBool:
		// If no value, default to true. Inverted keys store the negation,
		// so a positive key like "metrics" maps onto "disable_metrics".
		bv := true
		if val != "" {
			parsed, err := parseBool(val)
			if err != nil {
				return usage(stderr, fmt.Sprintf("option: %s expects true/false, got %q", key, val))
			}
			bv = parsed
		}
		if spec.inverted {
			bv = !bv
		}
		o[spec.jsonKey] = bv
		slog.Info("Option set in shell config", "key", key, "value", o[spec.jsonKey])
		return nil

	default: // optString
		if val == "" {
			return usage(stderr, fmt.Sprintf("option: %s requires a value", key))
		}
		o[spec.jsonKey] = val
		slog.Info("Option set in shell config", "key", key, "value", val)
		return nil
	}
}

// optionKind is the value type of a user-facing option key.
type optionKind int

const (
	optString optionKind = iota
	optBool
	optList
)

// optionSpec describes one user-facing option key: the JSON field it writes,
// its value type, and (for booleans) whether the stored value is the inverse
// of what the user typed. Several config fields are phrased negatively
// (disable_metrics) but exposed positively (metrics), so "metrics false"
// stores "disable_metrics true".
type optionSpec struct {
	jsonKey  string
	kind     optionKind
	inverted bool
}

// optionSpecs maps user-facing kebab-case keys to their JSON field and type.
// This is the single source of truth for option key handling; the kind field
// drives parsing so there is no separate bool/list enumeration to drift out
// of sync.
//
// Not exhaustive by design: options with nested structure (option ui ...) or
// conditional logic (option attribution-...) are handled as special cases in
// handleOption above and do not appear here.
var optionSpecs = map[string]optionSpec{
	"usage-profile": {jsonKey: "usage_profile", kind: optString},
	"work-budget":   {jsonKey: "work_budget", kind: optString},
	// Boolean fields (stored as-is).
	"debug":     {jsonKey: "debug", kind: optBool},
	"debug-lsp": {jsonKey: "debug_lsp", kind: optBool},
	"auto-lsp":  {jsonKey: "auto_lsp", kind: optBool},
	"progress":  {jsonKey: "progress", kind: optBool},

	"defer-tool-schemas": {jsonKey: "defer_tool_schemas", kind: optBool},

	// Boolean fields exposed positively but stored as their negation.
	"metrics":              {jsonKey: "disable_metrics", kind: optBool, inverted: true},
	"auto-summarize":       {jsonKey: "disable_auto_summarize", kind: optBool, inverted: true},
	"provider-auto-update": {jsonKey: "disable_provider_auto_update", kind: optBool, inverted: true},
	"default-providers":    {jsonKey: "disable_default_providers", kind: optBool, inverted: true},

	// String fields.
	"notifications":  {jsonKey: "notifications", kind: optString},
	"data-directory": {jsonKey: "data_directory", kind: optString},
	"initialize-as":  {jsonKey: "initialize_as", kind: optString},

	// List fields. Keys are singular because each call appends one value.
	"context-path":        {jsonKey: "context_paths", kind: optList},
	"global-context-path": {jsonKey: "global_context_paths", kind: optList},
	"skill-path":          {jsonKey: "skills_paths", kind: optList},
	"workflow-path":       {jsonKey: "workflow_paths", kind: optList},
	"disable-skill":       {jsonKey: "disabled_skills", kind: optList},
}

// optionUI implements "option ui <key> <value>" for TUI-specific settings
// that live under options.tui rather than as top-level options.
func optionUI(options map[string]any, args []string, stderr io.Writer) error {
	if len(args) != 4 {
		return usage(stderr, "usage: option ui <language|compact|diff|transparent|scrollbar|completions-max-depth|completions-max-items|exit-banner> <value>")
	}

	key := args[2]
	value := args[3]
	ui := childMap(options, "tui")

	switch key {
	case "language":
		if !i18n.Supported(value) {
			return usage(stderr, "option ui language expects en, tr, de, fr, it or ar")
		}
		ui["language"] = value
	case "compact", "transparent":
		parsed, err := parseBool(value)
		if err != nil {
			return usage(stderr, fmt.Sprintf("option ui %s expects true/false, got %q", key, value))
		}
		jsonKey := "compact_mode"
		if key == "transparent" {
			jsonKey = "transparent"
		}
		ui[jsonKey] = parsed
	case "diff":
		if value != "unified" && value != "split" {
			return usage(stderr, fmt.Sprintf("option ui diff expects unified or split, got %q", value))
		}
		ui["diff_mode"] = value
	case "scrollbar":
		if value != "default" && value != "always" && value != "never" {
			return usage(stderr, fmt.Sprintf("option ui scrollbar expects default, always, or never, got %q", value))
		}
		ui["scrollbar"] = value
	case "exit-banner":
		if value != "default" && value != "compact" && value != "none" {
			return usage(stderr, fmt.Sprintf("option ui exit-banner expects default, compact, or none, got %q", value))
		}
		ui["exit_banner"] = value
	case "completions-max-depth", "completions-max-items":
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 0 {
			return usage(stderr, fmt.Sprintf("option ui %s expects a non-negative integer, got %q", key, value))
		}
		jsonKey := "max_depth"
		if key == "completions-max-items" {
			jsonKey = "max_items"
		}
		childMap(ui, "completions")[jsonKey] = parsed
	default:
		return usage(stderr, fmt.Sprintf("option ui: unknown key %q", key))
	}

	slog.Info("UI option set in shell config", "key", key, "value", value)
	return nil
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q", s)
	}
}
