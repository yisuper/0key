package nativehost

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/agent-0key/agent-0key/internal/api"
	"github.com/agent-0key/agent-0key/internal/store"
)

const (
	// HostName is the registered Native Messaging host identifier.
	HostName = "dev.zerokey.host"

	// MaxMessageSize caps incoming/outgoing Native Messaging frames at 1 MiB.
	MaxMessageSize = 1024 * 1024
)

// Request is a Native Messaging command sent by the browser extension.
type Request struct {
	Action   string              `json:"action"`
	Payload  *api.ImportPayload  `json:"payload,omitempty"`
	Payloads []api.ImportPayload `json:"payloads,omitempty"`
}

// ImportSummary is the sanitized import result returned to the browser extension.
// Plaintext secrets are never echoed back.
type ImportSummary struct {
	ProviderID     string `json:"provider_id"`
	ProviderName   string `json:"provider_name"`
	ProviderURL    string `json:"provider_url"`
	ProviderMerged bool   `json:"provider_merged"`
	KeyID          string `json:"key_id"`
	KeyName        string `json:"key_name"`
	KeyGroup       string `json:"key_group"`
	KeyMerged      bool   `json:"key_merged"`
	ModelsAdded    int    `json:"models_added"`
	ModelsTotal    int    `json:"models_total"`
}

// BatchItemResult reports the outcome for a single key in import_batch.
type BatchItemResult struct {
	Index   int            `json:"index"`
	KeyName string         `json:"key_name,omitempty"`
	OK      bool           `json:"ok"`
	Result  *ImportSummary `json:"result,omitempty"`
	Error   string         `json:"error,omitempty"`
}

// BatchSummary aggregates counts for import_batch.
type BatchSummary struct {
	Total    int `json:"total"`
	Imported int `json:"imported"`
	Merged   int `json:"merged"`
	Failed   int `json:"failed"`
}

// Response is a Native Messaging reply returned to the browser extension.
type Response struct {
	OK      bool              `json:"ok"`
	Action  string            `json:"action,omitempty"`
	Host    string            `json:"host,omitempty"`
	Version string            `json:"version,omitempty"`
	Result  *ImportSummary    `json:"result,omitempty"`
	Results []BatchItemResult `json:"results,omitempty"`
	Summary *BatchSummary     `json:"summary,omitempty"`
	Error   string            `json:"error,omitempty"`
}

// ImportFunc abstracts key import for unit testing; defaults to api.ImportKeyWithResult.
type ImportFunc func(ctx context.Context, st *store.Store, payload api.ImportPayload) (*api.ImportResult, error)

// Options configures Serve.
type Options struct {
	Version  string
	Store    *store.Store
	ImportFn ImportFunc
}

// ReadMessage reads a single length-prefixed Native Messaging JSON frame.
func ReadMessage(r io.Reader) ([]byte, error) {
	var length uint32
	if err := binary.Read(r, binary.LittleEndian, &length); err != nil {
		return nil, err
	}
	if length == 0 {
		return nil, fmt.Errorf("empty native message")
	}
	if length > MaxMessageSize {
		return nil, fmt.Errorf("native message too large (%d bytes > %d)", length, MaxMessageSize)
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// WriteMessage writes a single length-prefixed Native Messaging JSON frame.
func WriteMessage(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(data) > MaxMessageSize {
		return fmt.Errorf("response exceeds max native message size (%d bytes)", len(data))
	}
	if err := binary.Write(w, binary.LittleEndian, uint32(len(data))); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// Serve processes Native Messaging requests from r and writes responses to w until EOF.
func Serve(ctx context.Context, r io.Reader, w io.Writer, opts Options) error {
	importFn := opts.ImportFn
	if importFn == nil {
		importFn = api.ImportKeyWithResult
	}

	st := opts.Store
	if st == nil {
		var err error
		st, err = store.Open()
		if err != nil {
			_ = WriteMessage(w, Response{OK: false, Error: fmt.Sprintf("failed to open store: %v", err)})
			return err
		}
	}

	// Preload store once so outbound proxy configuration is applied before upstream requests.
	_, _ = st.Load()

	for {
		raw, err := ReadMessage(r)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			_ = WriteMessage(w, Response{OK: false, Error: err.Error()})
			return err
		}

		var req Request
		if err := json.Unmarshal(raw, &req); err != nil {
			if wErr := WriteMessage(w, Response{OK: false, Error: fmt.Sprintf("invalid JSON request: %v", err)}); wErr != nil {
				return wErr
			}
			continue
		}

		resp := handleRequest(ctx, st, importFn, opts.Version, req)
		if err := WriteMessage(w, resp); err != nil {
			return err
		}
	}
}

func handleRequest(ctx context.Context, st *store.Store, importFn ImportFunc, version string, req Request) Response {
	action := strings.TrimSpace(req.Action)
	switch action {
	case "ping":
		return Response{
			OK:      true,
			Action:  "ping",
			Host:    HostName,
			Version: version,
		}

	case "import_key":
		if req.Payload == nil {
			return Response{OK: false, Action: "import_key", Error: "missing payload"}
		}
		res, err := importFn(ctx, st, *req.Payload)
		if err != nil {
			return Response{OK: false, Action: "import_key", Error: err.Error()}
		}
		return Response{
			OK:     true,
			Action: "import_key",
			Result: summarizeImport(res),
		}

	case "import_batch":
		if len(req.Payloads) == 0 {
			return Response{OK: false, Action: "import_batch", Error: "payloads list is empty"}
		}
		results := make([]BatchItemResult, 0, len(req.Payloads))
		summary := &BatchSummary{Total: len(req.Payloads)}
		for i, p := range req.Payloads {
			res, err := importFn(ctx, st, p)
			if err != nil {
				summary.Failed++
				results = append(results, BatchItemResult{
					Index:   i,
					KeyName: p.KeyName,
					OK:      false,
					Error:   err.Error(),
				})
				continue
			}
			itemSummary := summarizeImport(res)
			if itemSummary.KeyMerged {
				summary.Merged++
			} else {
				summary.Imported++
			}
			results = append(results, BatchItemResult{
				Index:   i,
				KeyName: itemSummary.KeyName,
				OK:      true,
				Result:  itemSummary,
			})
		}
		return Response{
			OK:      summary.Failed == 0,
			Action:  "import_batch",
			Results: results,
			Summary: summary,
		}

	default:
		return Response{
			OK:     false,
			Action: action,
			Error:  fmt.Sprintf("unsupported action %q", action),
		}
	}
}

func summarizeImport(res *api.ImportResult) *ImportSummary {
	if res == nil {
		return nil
	}
	s := &ImportSummary{
		ProviderMerged: res.ProviderMerged,
		KeyMerged:      res.KeyMerged,
		ModelsAdded:    res.ModelsAdded,
		ModelsTotal:    res.ModelsTotal,
	}
	if res.Provider != nil {
		s.ProviderID = res.Provider.ID
		s.ProviderName = res.Provider.Name
		s.ProviderURL = res.Provider.URL
	}
	if res.Key != nil {
		s.KeyID = res.Key.ID
		s.KeyName = res.Key.Name
		s.KeyGroup = res.Key.Group
	}
	return s
}
