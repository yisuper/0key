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

func TestSetConfigWithAuth(t *testing.T) {
	defer SetConfig(Config{})

	SetConfig(Config{
		Enabled:  true,
		URL:      "http://127.0.0.1:7890",
		Username: "alice",
		Password: "secret",
	})
	req, _ := http.NewRequest("GET", "https://api.example.com/v1/models", nil)
	u, err := ProxyFunc(req)
	if err != nil || u == nil {
		t.Fatalf("expected proxy URL, got %v (err=%v)", u, err)
	}
	if u.User == nil || u.User.Username() != "alice" {
		t.Fatalf("expected username alice, got %v", u.User)
	}
	if pw, ok := u.User.Password(); !ok || pw != "secret" {
		t.Fatalf("expected password secret, got %q (ok=%v)", pw, ok)
	}

	// Disabled proxy should not return custom URL.
	SetConfig(Config{
		Enabled:  false,
		URL:      "http://127.0.0.1:7890",
		Username: "alice",
		Password: "secret",
	})
	if GetProxyURL() != "" {
		t.Fatalf("expected empty active proxy URL when disabled")
	}
}

func TestParseScutilAndWindowsProxy(t *testing.T) {
	scutilOut := `<dictionary> {
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7890
  HTTPSProxy : 127.0.0.1
}`
	info := parseScutilProxy(scutilOut)
	if info == nil || info.URL != "http://127.0.0.1:7890" || info.Source != "macOS" {
		t.Fatalf("unexpected scutil parse: %+v", info)
	}

	socksOut := `<dictionary> {
  HTTPEnable : 0
  SOCKSEnable : 1
  SOCKSPort : 1080
  SOCKSProxy : 127.0.0.1
}`
	info2 := parseScutilProxy(socksOut)
	if info2 == nil || info2.URL != "socks5://127.0.0.1:1080" {
		t.Fatalf("unexpected socks scutil parse: %+v", info2)
	}

	winOut := `HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Internet Settings
    ProxyEnable    REG_DWORD    0x1
    ProxyServer    REG_SZ    127.0.0.1:7890
`
	info3 := parseWindowsRegProxy(winOut)
	if info3 == nil || info3.URL != "http://127.0.0.1:7890" || info3.Source != "Windows" {
		t.Fatalf("unexpected windows parse: %+v", info3)
	}
}
