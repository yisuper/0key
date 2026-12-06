package netproxy

import (
	"net/http"
	"testing"
)

func TestValidateProxyURL(t *testing.T) {
	valid := []string{
		"",
		"http://127.0.0.1:7890",
		"https://proxy.example.com:8443",
		"socks5://127.0.0.1:1080",
		"socks5h://user:pass@127.0.0.1:1080",
	}
	for _, v := range valid {
		if _, err := ValidateProxyURL(v); err != nil {
			t.Fatalf("ValidateProxyURL(%q) unexpected error: %v", v, err)
		}
	}
	invalid := []string{
		"ftp://127.0.0.1:21",
		"not-a-url",
		"http://",
	}
	for _, v := range invalid {
		if _, err := ValidateProxyURL(v); err == nil {
			t.Fatalf("ValidateProxyURL(%q) expected error, got nil", v)
		}
	}
}

func TestProxyFuncDynamicAndLoopbackBypass(t *testing.T) {
	defer SetProxyURL("")

	SetProxyURL("socks5://127.0.0.1:1080")
	req, _ := http.NewRequest("GET", "https://api.example.com/v1/models", nil)
	u, err := ProxyFunc(req)
	if err != nil || u == nil || u.String() != "socks5://127.0.0.1:1080" {
		t.Fatalf("expected socks5 proxy, got %v (err=%v)", u, err)
	}

	localReq, _ := http.NewRequest("GET", "http://127.0.0.1:4100/0key/health", nil)
	if u, err := ProxyFunc(localReq); err != nil || u != nil {
		t.Fatalf("expected loopback to bypass proxy, got %v (err=%v)", u, err)
	}

	SetProxyURL("")
	if GetProxyURL() != "" {
		t.Fatalf("expected empty proxy URL after reset")
	}
}
