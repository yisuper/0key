package nativehost

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/agent-0key/agent-0key/internal/store"
)

const (
	// HostName is the registered Native Messaging host identifier.
	HostName = "dev.zerokey.host"

	// MaxMessageSize caps incoming/outgoing Native Messaging frames at 1 MiB.
	MaxMessageSize = 1024 * 1024
)

// ImportPayload mirrors the provider/key fields imported from browser extensions.
type ImportPayload struct {
	Type    string `json:"_type,omitempty"`
	Text    string `json:"text,omitempty"`
	URL     string `json:"url"`
	SiteURL string `json:"site_url,omitempty"`
	IconURL string `json:"icon_url,omitempty"`
	Key     string `json:"key"`
	Name    string `json:"name,omitempty"`
	KeyName string `json:"key_name,omitempty"`
	Group   string `json:"group,omitempty"`
}

// Request is a Native Messaging command sent by the browser extension.
type Request struct {
	Action   string          `json:"action"`
	Payload  *ImportPayload  `json:"payload,omitempty"`
	Payloads []ImportPayload `json:"payloads,omitempty"`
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

// ImportNotice is sent to a running local 0key gateway/GUI after a successful import
// so the UI refreshes immediately and displays a notification.
type ImportNotice struct {
	ProviderName string `json:"provider_name"`
	KeyName      string `json:"key_name,omitempty"`
	KeyGroup     string `json:"key_group,omitempty"`
	KeyMerged    bool   `json:"key_merged,omitempty"`
	ModelsAdded  int    `json:"models_added,omitempty"`
	ModelsTotal  int    `json:"models_total,omitempty"`
	BatchCount   int    `json:"batch_count,omitempty"`
}

// ImportFunc imports a single key and returns a sanitized ImportSummary.
type ImportFunc func(ctx context.Context, st *store.Store, payload ImportPayload) (*ImportSummary, error)

// NotifyFunc notifies a running local 0key instance after import; optional.
type NotifyFunc func(ctx context.Context, port int, notice ImportNotice)

// ForwardFunc attempts to forward a Native Messaging request to a running local
// 0key gateway/GUI so it uses the running process's unlocked vault and serialized
// store state. Returning (resp, true) means the running gateway handled the request;
// returning (nil, false) means no running gateway was reachable and Serve should
// fall back to local ImportFn.
type ForwardFunc func(ctx context.Context, port int, req Request) (*Response, bool)

// Options configures Serve.
type Options struct {
	Version   string
	Store     *store.Store
	ImportFn  ImportFunc
	NotifyFn  NotifyFunc
	ForwardFn ForwardFunc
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
	gwPort := store.DefaultGatewayPort
	if d, err := st.Load(); err == nil && d != nil && d.GatewayPort > 0 {
		gwPort = d.GatewayPort
	}

	notifyFn := opts.NotifyFn
	if notifyFn == nil {
		notifyFn = defaultNotifyRunningGateway
	}
	forwardFn := opts.ForwardFn
	if forwardFn == nil {
		forwardFn = defaultForwardToGateway
	}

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

		resp := handleRequest(ctx, st, opts.ImportFn, notifyFn, forwardFn, gwPort, opts.Version, req)
		if err := WriteMessage(w, resp); err != nil {
			return err
		}
	}
}

func handleRequest(ctx context.Context, st *store.Store, importFn ImportFunc, notifyFn NotifyFunc, forwardFn ForwardFunc, gwPort int, version string, req Request) Response {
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
		if forwardFn != nil {
			if resp, ok := forwardFn(ctx, gwPort, req); ok && resp != nil {
				return *resp
			}
		}
		if importFn == nil {
			return Response{OK: false, Action: "import_key", Error: "import handler not configured"}
		}
		summary, err := importFn(ctx, st, *req.Payload)
		if err != nil {
			return Response{OK: false, Action: "import_key", Error: err.Error()}
		}
		if summary != nil && notifyFn != nil {
			notifyFn(ctx, gwPort, ImportNotice{
				ProviderName: summary.ProviderName,
				KeyName:      summary.KeyName,
				KeyGroup:     summary.KeyGroup,
				KeyMerged:    summary.KeyMerged,
				ModelsAdded:  summary.ModelsAdded,
				ModelsTotal:  summary.ModelsTotal,
			})
		}
		return Response{
			OK:     true,
			Action: "import_key",
			Result: summary,
		}

	case "import_batch":
		if len(req.Payloads) == 0 {
			return Response{OK: false, Action: "import_batch", Error: "payloads list is empty"}
		}
		if forwardFn != nil {
			if resp, ok := forwardFn(ctx, gwPort, req); ok && resp != nil {
				return *resp
			}
		}
		if importFn == nil {
			return Response{OK: false, Action: "import_batch", Error: "import handler not configured"}
		}
		results := make([]BatchItemResult, 0, len(req.Payloads))
		summary := &BatchSummary{Total: len(req.Payloads)}
		var lastSuccess *ImportSummary
		for i, p := range req.Payloads {
			itemSummary, err := importFn(ctx, st, p)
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
			lastSuccess = itemSummary
			if itemSummary != nil && itemSummary.KeyMerged {
				summary.Merged++
			} else {
				summary.Imported++
			}
			keyName := p.KeyName
			if itemSummary != nil && itemSummary.KeyName != "" {
				keyName = itemSummary.KeyName
			}
			results = append(results, BatchItemResult{
				Index:   i,
				KeyName: keyName,
				OK:      true,
				Result:  itemSummary,
			})
		}
		if lastSuccess != nil && notifyFn != nil {
			notifyFn(ctx, gwPort, ImportNotice{
				ProviderName: lastSuccess.ProviderName,
				KeyName:      lastSuccess.KeyName,
				KeyGroup:     lastSuccess.KeyGroup,
				BatchCount:   summary.Imported + summary.Merged,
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

func loopbackHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
			DialContext: (&net.Dialer{
				Timeout: 1 * time.Second,
			}).DialContext,
		},
		Timeout: timeout,
	}
}

func defaultForwardToGateway(ctx context.Context, port int, req Request) (*Response, bool) {
	if port <= 0 {
		port = store.DefaultGatewayPort
	}
	origin := FirstAllowedOrigin(os.Args[1:])
	if origin == "" {
		return nil, false
	}
	return forwardToGatewayURL(ctx, fmt.Sprintf("http://127.0.0.1:%d", port), origin, req)
}

func forwardToGatewayURL(ctx context.Context, baseURL, origin string, req Request) (*Response, bool) {
	var (
		endpoint string
		body     []byte
		err      error
	)
	action := strings.TrimSpace(req.Action)
	switch action {
	case "import_key":
		if req.Payload == nil {
			return nil, false
		}
		endpoint = "/0key/api/extension/bridge/import"
		body, err = json.Marshal(req.Payload)
	case "import_batch":
		if len(req.Payloads) == 0 {
			return nil, false
		}
		endpoint = "/0key/api/extension/bridge/import-batch"
		body, err = json.Marshal(struct {
			Payloads []ImportPayload `json:"payloads"`
		}{Payloads: req.Payloads})
	default:
		return nil, false
	}
	if err != nil {
		return nil, false
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if origin != "" {
		httpReq.Header.Set("Origin", origin)
	}

	client := loopbackHTTPClient(5 * time.Minute)
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, false
	}

	var out Response
	if err := json.NewDecoder(io.LimitReader(resp.Body, MaxMessageSize)).Decode(&out); err != nil {
		return nil, false
	}
	if out.Action == "" {
		out.Action = action
	}
	return &out, true
}

func defaultNotifyRunningGateway(ctx context.Context, port int, notice ImportNotice) {
	if port <= 0 {
		port = store.DefaultGatewayPort
	}
	body, err := json.Marshal(notice)
	if err != nil {
		return
	}
	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/0key/api/extension/notify", port), bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	client := loopbackHTTPClient(1500 * time.Millisecond)
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}
