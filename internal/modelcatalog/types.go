// Package modelcatalog implements Atlas Agent's live model catalog: a
// versioned, validated overlay of provider model metadata that can be
// distributed to running clients without a new application release, plus
// discovery of new models straight from provider API endpoints.
package modelcatalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

const (
	// CurrentSchemaVersion is the catalog document schema this binary reads.
	CurrentSchemaVersion = 1
	// MaxDocumentBytes bounds a catalog document read from disk or network.
	MaxDocumentBytes = 8 << 20

	maxProvidersPerDocument = 1000
	maxModelsPerProvider    = 5000
	maxTotalModels          = 50000
	maxModelIDLength        = 200
	maxCostPer1M            = 100000
	maxContextWindow        = 100_000_000
	maxDefaultMaxTokens     = 10_000_000
)

// Document is a complete or partial snapshot of the curated model catalog.
// Providers are keyed by provider ID; a model present in a document replaces
// the embedded entry with the same ID and a model absent from embedded is
// appended. A document can never add providers, endpoints or credentials:
// unknown provider IDs are ignored during merge, so a catalog can only enrich
// providers whose adapter this binary already ships.
type Document struct {
	SchemaVersion int                 `json:"schema_version"`
	Revision      string              `json:"revision,omitempty"`
	GeneratedAt   string              `json:"generated_at,omitempty"`
	Source        string              `json:"source,omitempty"`
	Providers     map[string]Provider `json:"providers"`
}

// Provider is one provider's catalog overlay.
type Provider struct {
	DefaultLargeModelID string          `json:"default_large_model_id,omitempty"`
	DefaultSmallModelID string          `json:"default_small_model_id,omitempty"`
	Models              []catwalk.Model `json:"models,omitempty"`
	// DisabledModels is a kill-switch: listed model IDs are removed from the
	// effective catalog even though an embedded or cached copy still has them.
	DisabledModels []string `json:"disabled_models,omitempty"`
}

// MergeStats summarizes what a Merge changed.
type MergeStats struct {
	AppliedProviders int
	IgnoredProviders int
	AddedModels      int
	UpdatedModels    int
	DisabledModels   int
}

// Changed reports whether the merge changed anything in the effective catalog.
func (s MergeStats) Changed() bool {
	return s.AddedModels > 0 || s.UpdatedModels > 0 || s.DisabledModels > 0
}

// DecodeDocument strictly decodes and validates a catalog document. Unknown
// fields are rejected so a typo or an attempt to smuggle unsupported fields
// (for example an endpoint override) fails instead of being silently dropped.
func DecodeDocument(data []byte) (Document, error) {
	// Files edited on Windows by PowerShell or Notepad may carry a UTF-8 BOM.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var doc Document
	if len(data) > MaxDocumentBytes {
		return doc, fmt.Errorf("catalog document is %d bytes, more than the limit of %d", len(data), MaxDocumentBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return doc, fmt.Errorf("invalid catalog JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return doc, errors.New("invalid catalog JSON: trailing data after document")
	}
	if err := ValidateDocument(doc); err != nil {
		return doc, err
	}
	return doc, nil
}

// ValidateDocument checks the schema version, bounds and model metadata of a
// catalog document before it can affect the provider list.
func ValidateDocument(doc Document) error {
	if doc.SchemaVersion != CurrentSchemaVersion {
		return fmt.Errorf("unsupported catalog schema_version %d (this build reads version %d)", doc.SchemaVersion, CurrentSchemaVersion)
	}
	if len(doc.Providers) == 0 {
		return errors.New("catalog has no providers")
	}
	if len(doc.Providers) > maxProvidersPerDocument {
		return fmt.Errorf("catalog has %d providers, more than the limit of %d", len(doc.Providers), maxProvidersPerDocument)
	}
	total := 0
	for providerID, provider := range doc.Providers {
		if err := validateProviderID(providerID); err != nil {
			return err
		}
		if len(provider.Models) > maxModelsPerProvider {
			return fmt.Errorf("provider %q lists %d models, more than the limit of %d", providerID, len(provider.Models), maxModelsPerProvider)
		}
		total += len(provider.Models)
		if total > maxTotalModels {
			return fmt.Errorf("catalog lists more than %d models", maxTotalModels)
		}
		seen := make(map[string]bool, len(provider.Models))
		for _, model := range provider.Models {
			if err := validateModel(providerID, model); err != nil {
				return err
			}
			if seen[model.ID] {
				return fmt.Errorf("provider %q lists duplicate model %q", providerID, model.ID)
			}
			seen[model.ID] = true
		}
		seenDisabled := make(map[string]bool, len(provider.DisabledModels))
		for _, id := range provider.DisabledModels {
			if strings.TrimSpace(id) == "" || len(id) > maxModelIDLength {
				return fmt.Errorf("provider %q has an invalid disabled model id", providerID)
			}
			if seenDisabled[id] {
				return fmt.Errorf("provider %q disables model %q more than once", providerID, id)
			}
			seenDisabled[id] = true
		}
	}
	return nil
}

func validateProviderID(id string) error {
	if id == "" || len(id) > 80 {
		return fmt.Errorf("invalid provider id %q", id)
	}
	for i, r := range id {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.'
		if !ok || (i == 0 && (r == '-' || r == '_' || r == '.')) {
			return fmt.Errorf("invalid provider id %q", id)
		}
	}
	return nil
}

func validateModel(providerID string, model catwalk.Model) error {
	if err := validateModelID(model.ID); err != nil {
		return fmt.Errorf("provider %q: %w", providerID, err)
	}
	for _, cost := range []float64{
		model.CostPer1MIn, model.CostPer1MOut, model.CostPer1MInCached, model.CostPer1MOutCached,
	} {
		if cost < 0 || cost > maxCostPer1M {
			return fmt.Errorf("provider %q model %q has an out-of-range cost", providerID, model.ID)
		}
	}
	if model.ContextWindow < 0 || model.ContextWindow > maxContextWindow {
		return fmt.Errorf("provider %q model %q has an out-of-range context_window", providerID, model.ID)
	}
	if model.DefaultMaxTokens < 0 || model.DefaultMaxTokens > maxDefaultMaxTokens {
		return fmt.Errorf("provider %q model %q has an out-of-range default_max_tokens", providerID, model.ID)
	}
	if len(model.ReasoningLevels) > 16 {
		return fmt.Errorf("provider %q model %q lists too many reasoning levels", providerID, model.ID)
	}
	for _, level := range model.ReasoningLevels {
		if len(level) > 32 {
			return fmt.Errorf("provider %q model %q has an overlong reasoning level", providerID, model.ID)
		}
	}
	if len(model.DefaultReasoningEffort) > 32 {
		return fmt.Errorf("provider %q model %q has an overlong default reasoning effort", providerID, model.ID)
	}
	return nil
}

func validateModelID(id string) error {
	if id == "" {
		return errors.New("model id is empty")
	}
	if len(id) > maxModelIDLength {
		return fmt.Errorf("model id is longer than %d bytes", maxModelIDLength)
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return fmt.Errorf("model id %q contains whitespace or control characters", id)
		}
	}
	return nil
}

// Merge applies a catalog document on top of a base provider list. It never
// mutates base. Unknown provider IDs are ignored and counted rather than
// failing the whole document, so a catalog produced for a newer binary keeps
// working on an older one.
func Merge(base []catwalk.Provider, doc Document) ([]catwalk.Provider, MergeStats) {
	var stats MergeStats
	out := make([]catwalk.Provider, len(base))
	index := make(map[string]int, len(base))
	for i, p := range base {
		p.Models = append([]catwalk.Model(nil), p.Models...)
		out[i] = p
		index[string(p.ID)] = i
	}
	for providerID, overlay := range doc.Providers {
		idx, ok := index[providerID]
		if !ok {
			stats.IgnoredProviders++
			continue
		}
		stats.AppliedProviders++
		target := &out[idx]
		if overlay.DefaultLargeModelID != "" {
			target.DefaultLargeModelID = overlay.DefaultLargeModelID
		}
		if overlay.DefaultSmallModelID != "" {
			target.DefaultSmallModelID = overlay.DefaultSmallModelID
		}

		disabled := make(map[string]bool, len(overlay.DisabledModels))
		for _, id := range overlay.DisabledModels {
			disabled[id] = true
		}
		modelIndex := make(map[string]int, len(target.Models))
		for i, m := range target.Models {
			modelIndex[m.ID] = i
		}
		for _, overlayModel := range overlay.Models {
			overlayModel = normalizedCatalogModel(overlayModel)
			if disabled[overlayModel.ID] {
				continue
			}
			if i, exists := modelIndex[overlayModel.ID]; exists {
				// A remote catalog cannot silently clear a sourced lifecycle
				// rule unless it supplies its own; that keeps retirements safe.
				if overlayModel.Lifecycle == nil {
					overlayModel.Lifecycle = target.Models[i].Lifecycle
				}
				// A catalog document often carries only can_reason. Keep the
				// curated effort levels rather than wiping them on update.
				if overlayModel.CanReason && len(overlayModel.ReasoningLevels) == 0 && len(target.Models[i].ReasoningLevels) > 0 {
					overlayModel.ReasoningLevels = append([]string(nil), target.Models[i].ReasoningLevels...)
					if overlayModel.DefaultReasoningEffort == "" {
						overlayModel.DefaultReasoningEffort = target.Models[i].DefaultReasoningEffort
					}
				}
				if !modelsEqual(target.Models[i], overlayModel) {
					target.Models[i] = overlayModel
					stats.UpdatedModels++
				}
				continue
			}
			modelIndex[overlayModel.ID] = len(target.Models)
			target.Models = append(target.Models, overlayModel)
			stats.AddedModels++
		}
		if len(disabled) > 0 {
			kept := target.Models[:0]
			for _, m := range target.Models {
				if disabled[m.ID] {
					stats.DisabledModels++
					continue
				}
				kept = append(kept, m)
			}
			target.Models = kept
		}
	}
	return out, stats
}

func normalizedCatalogModel(m catwalk.Model) catwalk.Model {
	if m.Name == "" {
		m.Name = m.ID
	}
	return m
}

func modelsEqual(a, b catwalk.Model) bool {
	return reflect.DeepEqual(a, b)
}

// BuildDocument snapshots a provider list as a catalog document with a
// deterministic revision derived from its content.
func BuildDocument(providers []catwalk.Provider, source string, now time.Time) Document {
	doc := Document{
		SchemaVersion: CurrentSchemaVersion,
		Source:        source,
		Providers:     make(map[string]Provider, len(providers)),
	}
	for _, p := range providers {
		models := make([]catwalk.Model, len(p.Models))
		copy(models, p.Models)
		doc.Providers[string(p.ID)] = Provider{
			DefaultLargeModelID: p.DefaultLargeModelID,
			DefaultSmallModelID: p.DefaultSmallModelID,
			Models:              models,
		}
	}
	doc.Revision = DocumentRevision(doc)
	if !now.IsZero() {
		doc.GeneratedAt = now.UTC().Format(time.RFC3339)
	}
	return doc
}

// DocumentRevision returns the content hash of a document, independent of its
// revision and generated_at fields.
func DocumentRevision(doc Document) string {
	key := contentKey(doc)
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

// SameContent reports whether two documents contain the same catalog entries,
// ignoring revision, generated_at and source metadata.
func SameContent(a, b Document) bool {
	return contentKey(a) == contentKey(b)
}

func contentKey(doc Document) string {
	type keyDoc struct {
		SchemaVersion int                 `json:"schema_version"`
		Providers     map[string]Provider `json:"providers"`
	}
	data, err := json.Marshal(keyDoc{SchemaVersion: doc.SchemaVersion, Providers: doc.Providers})
	if err != nil {
		return ""
	}
	return string(data)
}

// ModelChange is one difference between two effective provider lists.
type ModelChange struct {
	Provider string
	ModelID  string
	Kind     string // "added", "updated" or "disabled"
}

// DiffProviders compares two effective provider lists and returns model-level
// differences ordered by provider and model ID.
func DiffProviders(base, effective []catwalk.Provider) []ModelChange {
	baseByProvider := make(map[string]map[string]catwalk.Model, len(base))
	for _, p := range base {
		models := make(map[string]catwalk.Model, len(p.Models))
		for _, m := range p.Models {
			models[m.ID] = m
		}
		baseByProvider[string(p.ID)] = models
	}
	var changes []ModelChange
	for _, p := range effective {
		providerID := string(p.ID)
		baseModels := baseByProvider[providerID]
		if baseModels == nil {
			continue
		}
		effectiveModels := make(map[string]bool, len(p.Models))
		for _, m := range p.Models {
			effectiveModels[m.ID] = true
			prev, existed := baseModels[m.ID]
			switch {
			case !existed:
				changes = append(changes, ModelChange{Provider: providerID, ModelID: m.ID, Kind: "added"})
			case !modelsEqual(prev, m):
				changes = append(changes, ModelChange{Provider: providerID, ModelID: m.ID, Kind: "updated"})
			}
		}
		for id := range baseModels {
			if !effectiveModels[id] {
				changes = append(changes, ModelChange{Provider: providerID, ModelID: id, Kind: "disabled"})
			}
		}
	}
	sortModelChanges(changes)
	return changes
}

func sortModelChanges(changes []ModelChange) {
	for i := 1; i < len(changes); i++ {
		for j := i; j > 0; j-- {
			a, b := changes[j-1], changes[j]
			if a.Provider < b.Provider || (a.Provider == b.Provider && (a.ModelID < b.ModelID || (a.ModelID == b.ModelID && a.Kind <= b.Kind))) {
				break
			}
			changes[j-1], changes[j] = changes[j], changes[j-1]
		}
	}
}
