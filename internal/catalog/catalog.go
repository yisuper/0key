package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agent-0key/agent-0key/internal/netproxy"
	"github.com/agent-0key/agent-0key/internal/store"
)

const (
	// DefaultURL is the upstream models.dev catalog JSON endpoint.
	DefaultURL = "https://models.dev/api.json"
	// DefaultTTL controls how long the cached catalog is considered fresh.
	DefaultTTL = 24 * time.Hour

	fetchTimeout = 30 * time.Second
	maxBodyBytes = 32 << 20 // 32 MiB
)

// Entry holds normalized metadata for one model from models.dev.
type Entry struct {
	ID            string
	ProviderID    string
	Protocol      store.Protocol
	ContextWindow int
	MaxTokens     int
	Reasoning     bool
	Input         []string
	ReleaseDate   string
	Deprecated    bool
}

// Catalog is an in-memory index built from models.dev/api.json.
// A nil *Catalog is safe to query and simply returns misses.
type Catalog struct {
	byID map[string]Entry
}

// Options configures how the catalog is fetched and cached.
type Options struct {
	URL  string
	TTL  time.Duration
	HTTP *http.Client
}

// canonicalProviders are first-party model makers. When the same model ID
// appears under both a maker and an aggregator (e.g. openrouter), the maker's
// entry wins so its native protocol (npm) and limits are preserved.
var canonicalProviders = map[string]int{
	"anthropic":  1,
	"openai":     1,
	"deepseek":   1,
	"google":     1,
	"xai":        1,
	"mistral":    1,
	"alibaba":    1,
	"zhipuai":    1,
	"moonshotai": 1,
	"minimax":    1,
}

type rawProvider struct {
	ID     string              `json:"id"`
	NPM    string              `json:"npm"`
	Models map[string]rawModel `json:"models"`
}

type rawModel struct {
	ID          string `json:"id"`
	ReleaseDate string `json:"release_date"`
	Status      string `json:"status"`
	Reasoning   bool   `json:"reasoning"`
	Provider    *struct {
		NPM string `json:"npm"`
	} `json:"provider"`
	Modalities struct {
		Input []string `json:"input"`
	} `json:"modalities"`
	Limit struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
}

// EnsureFresh loads the catalog from cachePath if it is still within TTL;
// otherwise it downloads a fresh copy from models.dev and updates the cache.
// If the download fails while an older cache exists, it falls back to the
// stale cache and returns both the catalog and the refresh error.
func EnsureFresh(ctx context.Context, cachePath string, opts Options) (*Catalog, error) {
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = DefaultTTL
	}

	if info, err := os.Stat(cachePath); err == nil && time.Since(info.ModTime()) < ttl {
		if cat, err := LoadFile(cachePath); err == nil {
			return cat, nil
		}
	}

	cat, fetchErr := Sync(ctx, cachePath, opts)
	if fetchErr == nil {
		return cat, nil
	}

	// Graceful fallback: use stale cache if available.
	if stale, err := LoadFile(cachePath); err == nil {
		return stale, fetchErr
	}
	return nil, fetchErr
}

// Sync downloads models.dev/api.json, parses it, and atomically writes it to cachePath.
func Sync(ctx context.Context, cachePath string, opts Options) (*Catalog, error) {
	url := opts.URL
	if url == "" {
		url = DefaultURL
	}
	httpClient := opts.HTTP
	if httpClient == nil {
		httpClient = netproxy.NewClient(fetchTimeout)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build models.dev request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch models.dev: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch models.dev: HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read models.dev response: %w", err)
	}
	if len(body) > maxBodyBytes {
		return nil, fmt.Errorf("models.dev response exceeds %d bytes", maxBodyBytes)
	}

	cat, err := Parse(body)
	if err != nil {
		return nil, err
	}

	if cachePath != "" {
		if err := writeAtomic(cachePath, body); err != nil {
			return cat, fmt.Errorf("cache models.dev: %w", err)
		}
	}
	return cat, nil
}

// LoadFile reads and parses a cached models.dev JSON file from disk.
func LoadFile(path string) (*Catalog, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Parse decodes raw models.dev/api.json bytes into an indexed Catalog.
func Parse(data []byte) (*Catalog, error) {
	var raw map[string]rawProvider
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse models.dev json: %w", err)
	}

	byID := make(map[string]Entry, 1024)
	prio := make(map[string]int, 1024)

	for pid, p := range raw {
		pRank := canonicalProviders[pid]
		for mid, m := range p.Models {
			id := strings.TrimSpace(m.ID)
			if id == "" {
				id = strings.TrimSpace(mid)
			}
			if id == "" {
				continue
			}

			npm := p.NPM
			if m.Provider != nil && m.Provider.NPM != "" {
				npm = m.Provider.NPM
			}

			entry := Entry{
				ID:            id,
				ProviderID:    pid,
				Protocol:      protocolFromNPM(npm),
				ContextWindow: m.Limit.Context,
				MaxTokens:     m.Limit.Output,
				Reasoning:     m.Reasoning,
				Input:         filterModalities(m.Modalities.Input),
				ReleaseDate:   m.ReleaseDate,
				Deprecated:    strings.EqualFold(m.Status, "deprecated"),
			}

			key := strings.ToLower(id)
			if existing, ok := byID[key]; !ok || shouldReplace(existing, prio[key], entry, pRank) {
				byID[key] = entry
				prio[key] = pRank
			}
		}
	}

	if len(byID) == 0 {
		return nil, errors.New("parse models.dev json: no models found (schema may have changed)")
	}

	return &Catalog{byID: byID}, nil
}

// Lookup finds model metadata by exact ID, or by stripping a "vendor/" prefix
// (e.g. "anthropic/claude-sonnet-5-5" -> "claude-sonnet-5-5").
func (c *Catalog) Lookup(modelID string) (Entry, bool) {
	if c == nil || len(c.byID) == 0 {
		return Entry{}, false
	}
	key := strings.ToLower(strings.TrimSpace(modelID))
	if e, ok := c.byID[key]; ok {
		return e, true
	}
	if _, bare, ok := strings.Cut(key, "/"); ok {
		if e, ok := c.byID[bare]; ok {
			return e, true
		}
	}
	return Entry{}, false
}

// Size returns the number of unique model IDs indexed in the catalog.
func (c *Catalog) Size() int {
	if c == nil {
		return 0
	}
	return len(c.byID)
}

func shouldReplace(cur Entry, curRank int, cand Entry, candRank int) bool {
	if candRank != curRank {
		return candRank > curRank
	}
	// Prefer entries that actually carry context window limits.
	if cur.ContextWindow == 0 && cand.ContextWindow > 0 {
		return true
	}
	return false
}

func protocolFromNPM(npm string) store.Protocol {
	switch strings.ToLower(strings.TrimSpace(npm)) {
	case "@ai-sdk/anthropic":
		return store.ProtoAnthropic
	case "@ai-sdk/openai":
		return store.ProtoResponses
	default:
		return store.ProtoChat
	}
}

// filterModalities keeps only "text" and "image" (some agents such as dsh
// reject unknown modalities like "pdf" or "audio").
func filterModalities(in []string) []string {
	var out []string
	for _, m := range in {
		switch strings.ToLower(strings.TrimSpace(m)) {
		case "text", "image":
			out = append(out, strings.ToLower(strings.TrimSpace(m)))
		}
	}
	if len(out) == 0 {
		return []string{"text"}
	}
	return out
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// IsNotFound reports whether an error came from a missing cache file.
func IsNotFound(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}
