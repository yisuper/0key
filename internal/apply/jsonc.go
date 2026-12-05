package apply

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tailscale/hujson"
)

// setJSONCPath sets a nested JSON path (e.g. "providers", "0key") in a JSON/JSONC
// document while preserving existing comments and unrelated entries.
func setJSONCPath(src string, value any, path ...string) (string, error) {
	if strings.TrimSpace(src) == "" {
		src = "{}\n"
	}
	v, err := hujson.Parse([]byte(src))
	if err != nil {
		return "", fmt.Errorf("parse JSONC: %w", err)
	}

	// Ensure intermediate objects exist so RFC 6902 "add" succeeds.
	for i := 1; i < len(path); i++ {
		ptr := jsonPointer(path[:i]...)
		if v.Find(ptr) == nil {
			patch, _ := json.Marshal([]map[string]any{{
				"op":    "add",
				"path":  ptr,
				"value": map[string]any{},
			}})
			if err := v.Patch(patch); err != nil {
				return "", fmt.Errorf("create %s: %w", ptr, err)
			}
		}
	}

	ptr := jsonPointer(path...)
	op := "add"
	if v.Find(ptr) != nil {
		op = "replace"
	}
	patch, err := json.Marshal([]map[string]any{{
		"op":    op,
		"path":  ptr,
		"value": value,
	}})
	if err != nil {
		return "", err
	}
	if err := v.Patch(patch); err != nil {
		return "", fmt.Errorf("patch %s: %w", ptr, err)
	}
	v.Format()
	return ensureTrailingNewline(v.Pack()), nil
}

func jsonPointer(segments ...string) string {
	var b strings.Builder
	for _, s := range segments {
		b.WriteByte('/')
		s = strings.ReplaceAll(s, "~", "~0")
		s = strings.ReplaceAll(s, "/", "~1")
		b.WriteString(s)
	}
	return b.String()
}
