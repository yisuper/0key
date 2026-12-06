package provider

import (
	"slices"
	"strings"
	"time"

	"github.com/agent-0key/agent-0key/internal/catalog"
	"github.com/agent-0key/agent-0key/internal/store"
)

const (
	defaultContextWindow = 128000
	defaultMaxTokens     = 8192
)

// InferModel builds a store.Model from a fetched upstream model entry.
//
// Resolution order:
//  1. Local models.dev catalog (exact or vendor-stripped ID) for accurate
//     native protocol, context window, max output, reasoning, and modalities.
//  2. Upstream endpoint hints (e.g. New API's supported_endpoint_types) when
//     the model is not in models.dev (such as custom aliases).
//  3. Minimal fallback defaults so unknown models still work.
func InferModel(f FetchedModel, cat *catalog.Catalog) store.Model {
	if entry, ok := cat.Lookup(f.ID); ok {
		ctxWin := entry.ContextWindow
		if ctxWin <= 0 {
			ctxWin = defaultContextWindow
		}
		maxTok := entry.MaxTokens
		if maxTok <= 0 {
			maxTok = defaultMaxTokens
		}
		return store.Model{
			ID:            f.ID,
			Protocols:     []store.Protocol{entry.Protocol},
			ContextWindow: ctxWin,
			MaxTokens:     maxTok,
			Reasoning:     entry.Reasoning,
			Input:         slices.Clone(entry.Input),
		}
	}

	proto := fallbackProtocol(f.ID, f.SupportedEndpointTypes)
	return store.Model{
		ID:            f.ID,
		Protocols:     []store.Protocol{proto},
		ContextWindow: defaultContextWindow,
		MaxTokens:     defaultMaxTokens,
		Input:         []string{"text"},
	}
}

// fallbackProtocol is used only when a model is absent from models.dev.
func fallbackProtocol(id string, hints []string) store.Protocol {
	var hasAnthropic, hasResponses bool
	for _, h := range hints {
		switch strings.ToLower(strings.TrimSpace(h)) {
		case "anthropic":
			hasAnthropic = true
		case "openai-response", "responses":
			hasResponses = true
		}
	}
	if hasAnthropic {
		return store.ProtoAnthropic
	}
	if hasResponses {
		return store.ProtoResponses
	}
	if strings.HasPrefix(strings.ToLower(id), "claude-") {
		return store.ProtoAnthropic
	}
	return store.ProtoChat
}

// isDefaultEnabled reports whether a model should be enabled automatically on
// a key's very first sync, driven by models.dev metadata (non-deprecated,
// recent release, and has a real text context window).
func isDefaultEnabled(id string, cat *catalog.Catalog, now time.Time) bool {
	entry, ok := cat.Lookup(id)
	if !ok || entry.Deprecated || entry.ContextWindow <= 0 {
		return false
	}
	if entry.ReleaseDate == "" {
		return true
	}
	released, err := time.Parse("2006-01-02", entry.ReleaseDate)
	if err != nil {
		return false
	}
	// Enable models released within the last 18 months by default.
	return now.Sub(released) <= 18*30*24*time.Hour
}

// ApplyCatalogMetadata refreshes a model's metadata from models.dev while
// preserving any fields explicitly overridden by the user.
func ApplyCatalogMetadata(m *store.Model, cat *catalog.Catalog) bool {
	if m == nil || cat == nil {
		return false
	}
	entry, ok := cat.Lookup(m.ID)
	if !ok {
		return false
	}
	changed := false
	if !m.IsUserOverride(store.FieldProtocols) && entry.Protocol != "" {
		want := []store.Protocol{entry.Protocol}
		if !slices.Equal(m.Protocols, want) {
			m.Protocols = want
			changed = true
		}
	}
	if !m.IsUserOverride(store.FieldContextWindow) && entry.ContextWindow > 0 && m.ContextWindow != entry.ContextWindow {
		m.ContextWindow = entry.ContextWindow
		changed = true
	}
	if !m.IsUserOverride(store.FieldMaxTokens) && entry.MaxTokens > 0 && m.MaxTokens != entry.MaxTokens {
		m.MaxTokens = entry.MaxTokens
		changed = true
	}
	if !m.IsUserOverride(store.FieldReasoning) && m.Reasoning != entry.Reasoning {
		m.Reasoning = entry.Reasoning
		changed = true
	}
	if !m.IsUserOverride(store.FieldInput) && len(entry.Input) > 0 && !slices.Equal(m.Input, entry.Input) {
		m.Input = slices.Clone(entry.Input)
		changed = true
	}
	return changed
}

// MergeModels reconciles freshly fetched models with a key's existing models:
//   - Existing models keep their Enabled state and all UserOverrides.
//   - Non-overridden metadata fields are refreshed from models.dev when available.
//   - Newly discovered models are populated from models.dev (or fallback hints).
//   - On a first sync (existing is empty), recent non-deprecated models in
//     models.dev are enabled by default.
//   - Duplicates are removed and the result is sorted by ID.
func MergeModels(existing []store.Model, fetched []FetchedModel, cat *catalog.Catalog) []store.Model {
	firstSync := len(existing) == 0
	now := time.Now()

	byID := make(map[string]store.Model, len(existing))
	for _, m := range existing {
		byID[m.ID] = m
	}

	seen := make(map[string]struct{}, len(fetched))
	merged := make([]store.Model, 0, len(fetched))

	for _, f := range fetched {
		if _, dup := seen[f.ID]; dup {
			continue
		}
		seen[f.ID] = struct{}{}

		if prev, ok := byID[f.ID]; ok {
			ApplyCatalogMetadata(&prev, cat)
			merged = append(merged, prev)
			continue
		}

		m := InferModel(f, cat)
		if firstSync {
			m.Enabled = isDefaultEnabled(f.ID, cat, now)
		}
		merged = append(merged, m)
	}

	slices.SortFunc(merged, func(a, b store.Model) int {
		return strings.Compare(a.ID, b.ID)
	})
	return merged
}
