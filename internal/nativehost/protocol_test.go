package nativehost

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/agent-0key/agent-0key/internal/store"
)

func encodeFrame(t *testing.T, v any) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteMessage(&buf, v); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}
	return buf.Bytes()
}

func decodeResponse(t *testing.T, r *bytes.Reader) Response {
	t.Helper()
	raw, err := ReadMessage(r)
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	var resp Response
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	return resp
}

func TestServePingAndImport(t *testing.T) {
	tmp := t.TempDir()
	st := &store.Store{Dir: tmp, BackupDir: tmp}

	var in bytes.Buffer
	in.Write(encodeFrame(t, Request{Action: "ping"}))
	in.Write(encodeFrame(t, Request{
		Action: "import_key",
		Payload: &ImportPayload{
			Name:    "Demo NewAPI",
			URL:     "https://api.example.com",
			KeyName: "prod",
			Group:   "claude",
			Key:     "sk-secret-value-should-never-echo-back",
		},
	}))
	in.Write(encodeFrame(t, Request{
		Action: "import_batch",
		Payloads: []ImportPayload{
			{Name: "Demo", URL: "https://api.example.com", KeyName: "k1", Group: "default", Key: "sk-111"},
			{Name: "Demo", URL: "https://api.example.com", KeyName: "k2", Group: "vip", Key: "sk-222"},
			{Name: "Demo", URL: "https://api.example.com", KeyName: "bad", Group: "default", Key: "sk-bad"},
		},
	}))

	var notices []ImportNotice
	mockImport := func(_ context.Context, _ *store.Store, p ImportPayload) (*ImportSummary, error) {
		if p.Key == "sk-bad" {
			return nil, errors.New("401 unauthorized")
		}
		return &ImportSummary{
			ProviderID:     "prv_1",
			ProviderName:   p.Name,
			ProviderURL:    p.URL,
			KeyID:          "key_1",
			KeyName:        p.KeyName,
			KeyGroup:       p.Group,
			ProviderMerged: p.KeyName == "k2",
			KeyMerged:      p.KeyName == "k2",
			ModelsAdded:    5,
			ModelsTotal:    10,
		}, nil
	}

	var out bytes.Buffer
	err := Serve(context.Background(), &in, &out, Options{
		Version:  "0.9.0-test",
		Store:    st,
		ImportFn: mockImport,
		NotifyFn: func(_ context.Context, _ int, n ImportNotice) {
			notices = append(notices, n)
		},
	})
	if err != nil {
		t.Fatalf("Serve returned error: %v", err)
	}
	if len(notices) != 2 {
		t.Fatalf("expected 2 import notices (single + batch), got %d", len(notices))
	}

	// Ensure plaintext secret is NEVER present anywhere in stdout response stream.
	if bytes.Contains(out.Bytes(), []byte("sk-secret-value-should-never-echo-back")) {
		t.Fatalf("stdout response leaked plaintext secret!")
	}

	reader := bytes.NewReader(out.Bytes())

	// 1. ping
	r1 := decodeResponse(t, reader)
	if !r1.OK || r1.Action != "ping" || r1.Version != "0.9.0-test" || r1.Host != HostName {
		t.Fatalf("unexpected ping response: %+v", r1)
	}

	// 2. import_key
	r2 := decodeResponse(t, reader)
	if !r2.OK || r2.Result == nil || r2.Result.ProviderName != "Demo NewAPI" || r2.Result.KeyName != "prod" || r2.Result.KeyGroup != "claude" || r2.Result.ModelsTotal != 10 {
		t.Fatalf("unexpected import_key response: %+v", r2)
	}

	// 3. import_batch
	r3 := decodeResponse(t, reader)
	if r3.OK {
		t.Fatalf("expected OK=false when one batch item failed, got %+v", r3)
	}
	if r3.Summary == nil || r3.Summary.Total != 3 || r3.Summary.Imported != 1 || r3.Summary.Merged != 1 || r3.Summary.Failed != 1 {
		t.Fatalf("unexpected batch summary: %+v", r3.Summary)
	}
	if len(r3.Results) != 3 || r3.Results[2].OK || !strings.Contains(r3.Results[2].Error, "401") {
		t.Fatalf("unexpected batch item results: %+v", r3.Results)
	}
}

func TestReadMessageRejectsOversized(t *testing.T) {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint32(MaxMessageSize+1))
	if _, err := ReadMessage(&buf); err == nil {
		t.Fatalf("expected error for oversized message")
	}
}

func TestValidateExtensionID(t *testing.T) {
	valid := "abcdefghijklmnopabcdefghijklmnop"
	got, err := ValidateExtensionID("chrome-extension://" + strings.ToUpper(valid) + "/")
	if err != nil || got != valid {
		t.Fatalf("expected %q, got %q (err=%v)", valid, got, err)
	}

	for _, bad := range []string{"", "short", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", "12345678901234567890123456789012"} {
		if _, err := ValidateExtensionID(bad); err == nil {
			t.Fatalf("expected error for invalid extension ID %q", bad)
		}
	}
}

func TestWriteLauncher(t *testing.T) {
	tmp := t.TempDir()
	launcher, err := WriteLauncher(tmp, "/usr/local/bin/0key")
	if err != nil {
		t.Fatalf("WriteLauncher: %v", err)
	}
	data, err := os.ReadFile(launcher)
	if err != nil {
		t.Fatalf("read launcher: %v", err)
	}
	if !strings.Contains(string(data), "native-host") || !strings.Contains(string(data), "/usr/local/bin/0key") {
		t.Fatalf("unexpected launcher content: %s", string(data))
	}
}
