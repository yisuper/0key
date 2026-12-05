package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agent-0key/agent-0key/internal/store"
)

const sampleModelsDevJSON = `{
  "openrouter": {
    "id": "openrouter",
    "npm": "@ai-sdk/openai-compatible",
    "models": {
      "claude-opus-5": {
        "id": "claude-opus-5",
        "reasoning": true,
        "modalities": {"input": ["text", "image", "pdf"]},
        "limit": {"context": 1000000, "output": 128000}
      }
    }
  },
  "anthropic": {
    "id": "anthropic",
    "npm": "@ai-sdk/anthropic",
    "models": {
      "claude-opus-5": {
        "id": "claude-opus-5",
        "release_date": "2026-07-24",
        "reasoning": true,
        "modalities": {"input": ["text", "image", "pdf"]},
        "limit": {"context": 1000000, "output": 128000}
      }
    }
  },
  "openai": {
    "id": "openai",
    "npm": "@ai-sdk/openai",
    "models": {
      "gpt-6.1-sol": {
        "id": "gpt-6.1-sol",
        "release_date": "2026-09-22",
        "reasoning": true,
        "modalities": {"input": ["text", "image"]},
        "limit": {"context": 1050000, "output": 128000}
      }
    }
  },
  "deepseek": {
    "id": "deepseek",
    "npm": "@ai-sdk/openai-compatible",
    "models": {
      "deepseek-v4": {
        "id": "deepseek-v4",
        "release_date": "2026-10-17",
        "reasoning": true,
        "modalities": {"input": ["text"]},
        "limit": {"context": 1048576, "output": 65536}
      }
    }
  }
}`

func TestParseAndLookupCanonicalWins(t *testing.T) {
	cat, err := Parse([]byte(sampleModelsDevJSON))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// Even though openrouter also lists claude-opus-5 as openai-compatible,
	// canonical provider "anthropic" must win.
	e, ok := cat.Lookup("claude-opus-5")
	if !ok {
		t.Fatal("claude-opus-5 not found")
	}
	if e.ProviderID != "anthropic" || e.Protocol != store.ProtoAnthropic {
		t.Fatalf("got provider=%q proto=%q, want anthropic/anthropic", e.ProviderID, e.Protocol)
	}
	if e.ContextWindow != 1000000 || e.MaxTokens != 128000 || !e.Reasoning {
		t.Fatalf("unexpected limits/reasoning: %+v", e)
	}
	// "pdf" must be filtered out, keeping only "text" and "image".
	if !slices.Equal(e.Input, []string{"text", "image"}) {
		t.Fatalf("Input = %v, want [text image]", e.Input)
	}

	// Vendor-prefixed IDs should also resolve.
	if e2, ok := cat.Lookup("anthropic/claude-opus-5"); !ok || e2.ID != "claude-opus-5" {
		t.Fatalf("prefixed lookup failed: ok=%v entry=%+v", ok, e2)
	}

	// OpenAI -> responses, DeepSeek -> chat.
	if gpt, ok := cat.Lookup("gpt-6.1-sol"); !ok || gpt.Protocol != store.ProtoResponses {
		t.Fatalf("gpt-6.1-sol = %+v, ok=%v", gpt, ok)
	}
	if ds, ok := cat.Lookup("deepseek-v4"); !ok || ds.Protocol != store.ProtoChat {
		t.Fatalf("deepseek-v4 = %+v, ok=%v", ds, ok)
	}
}

func TestEnsureFreshCachingAndFallback(t *testing.T) {
	var hits atomic.Int32
	var fail atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(sampleModelsDevJSON))
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "models.dev.json")
	opts := Options{URL: srv.URL, TTL: time.Hour, HTTP: srv.Client()}

	// 1. Cold start: downloads and caches.
	cat, err := EnsureFresh(context.Background(), cachePath, opts)
	if err != nil {
		t.Fatalf("cold EnsureFresh: %v", err)
	}
	if cat.Size() != 3 || hits.Load() != 1 {
		t.Fatalf("size=%d hits=%d, want 3 and 1", cat.Size(), hits.Load())
	}

	// 2. Warm cache within TTL: does NOT hit network again.
	cat2, err := EnsureFresh(context.Background(), cachePath, opts)
	if err != nil {
		t.Fatalf("warm EnsureFresh: %v", err)
	}
	if cat2.Size() != 3 || hits.Load() != 1 {
		t.Fatalf("expected cache hit without network call; size=%d hits=%d", cat2.Size(), hits.Load())
	}

	// 3. Stale cache + network failure: falls back to stale cache gracefully.
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(cachePath, old, old); err != nil {
		t.Fatal(err)
	}
	fail.Store(true)

	cat3, err := EnsureFresh(context.Background(), cachePath, opts)
	if err == nil {
		t.Fatal("expected refresh error when server returns 502")
	}
	if cat3 == nil || cat3.Size() != 3 {
		t.Fatalf("expected fallback to stale catalog, got %+v", cat3)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2", hits.Load())
	}
}

func TestSyncSchemaChangeDoesNotOverwriteCache(t *testing.T) {
	// Upstream returns valid JSON, but with an unexpected schema (0 models).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version":2,"providers":[]}`))
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "models.dev.json")
	if err := os.WriteFile(cachePath, []byte(sampleModelsDevJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(cachePath, old, old); err != nil {
		t.Fatal(err)
	}

	cat, err := EnsureFresh(context.Background(), cachePath, Options{
		URL:  srv.URL,
		TTL:  time.Hour,
		HTTP: srv.Client(),
	})
	if err == nil {
		t.Fatal("expected error when upstream schema yields 0 models")
	}
	if cat == nil || cat.Size() != 3 {
		t.Fatalf("expected fallback to intact cache, got %+v", cat)
	}
	// Verify the file on disk was NOT overwritten.
	disk, err := LoadFile(cachePath)
	if err != nil || disk.Size() != 3 {
		t.Fatalf("cache file on disk was corrupted: err=%v size=%d", err, disk.Size())
	}
}

func TestNilCatalogSafe(t *testing.T) {
	var cat *Catalog
	if _, ok := cat.Lookup("claude-opus-5"); ok {
		t.Fatal("nil catalog should return miss")
	}
	if cat.Size() != 0 {
		t.Fatalf("nil catalog size = %d, want 0", cat.Size())
	}
}
