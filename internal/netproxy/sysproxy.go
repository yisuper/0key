package netproxy

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// SystemProxyInfo describes a proxy detected from OS network settings or environment.
type SystemProxyInfo struct {
	URL      string `json:"url"`
	Username string `json:"username,omitempty"`
	Source   string `json:"source"`
}

// DetectSystemProxy inspects the OS network proxy configuration (macOS scutil,
// Windows Internet Settings registry, or environment variables) and returns the
// detected proxy, or nil if none is active.
func DetectSystemProxy() *SystemProxyInfo {
	switch runtime.GOOS {
	case "darwin":
		if info := detectDarwinProxy(); info != nil {
			return info
		}
	case "windows":
		if info := detectWindowsProxy(); info != nil {
			return info
		}
	}
	return detectEnvProxy()
}

func detectDarwinProxy() *SystemProxyInfo {
	out, err := exec.Command("scutil", "--proxy").Output()
	if err != nil {
		return nil
	}
	return parseScutilProxy(string(out))
}

func parseScutilProxy(text string) *SystemProxyInfo {
	kv := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	if kv["HTTPSEnable"] == "1" && kv["HTTPSProxy"] != "" {
		return &SystemProxyInfo{
			URL:    formatHostPort("http", kv["HTTPSProxy"], kv["HTTPSPort"]),
			Source: "macOS",
		}
	}
	if kv["HTTPEnable"] == "1" && kv["HTTPProxy"] != "" {
		return &SystemProxyInfo{
			URL:    formatHostPort("http", kv["HTTPProxy"], kv["HTTPPort"]),
			Source: "macOS",
		}
	}
	if kv["SOCKSEnable"] == "1" && kv["SOCKSProxy"] != "" {
		return &SystemProxyInfo{
			URL:    formatHostPort("socks5", kv["SOCKSProxy"], kv["SOCKSPort"]),
			Source: "macOS",
		}
	}
	return nil
}

func detectWindowsProxy() *SystemProxyInfo {
	cmd := exec.Command("reg", "query", `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`)
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseWindowsRegProxy(string(out))
}

func parseWindowsRegProxy(text string) *SystemProxyInfo {
	enabled := false
	var server string
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		switch fields[0] {
		case "ProxyEnable":
			enabled = fields[2] == "0x1" || fields[2] == "1"
		case "ProxyServer":
			server = strings.Join(fields[2:], " ")
		}
	}
	if !enabled || strings.TrimSpace(server) == "" {
		return nil
	}
	server = strings.TrimSpace(server)
	if strings.Contains(server, "=") {
		parts := map[string]string{}
		for _, seg := range strings.Split(server, ";") {
			if k, v, ok := strings.Cut(seg, "="); ok {
				parts[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
			}
		}
		if v := parts["https"]; v != "" {
			return &SystemProxyInfo{URL: ensureScheme("http", v), Source: "Windows"}
		}
		if v := parts["http"]; v != "" {
			return &SystemProxyInfo{URL: ensureScheme("http", v), Source: "Windows"}
		}
		if v := parts["socks"]; v != "" {
			return &SystemProxyInfo{URL: ensureScheme("socks5", v), Source: "Windows"}
		}
		return nil
	}
	return &SystemProxyInfo{URL: ensureScheme("http", server), Source: "Windows"}
}

func detectEnvProxy() *SystemProxyInfo {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		raw := strings.TrimSpace(os.Getenv(key))
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			continue
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "socks5", "socks5h":
			info := &SystemProxyInfo{Source: key}
			if u.User != nil {
				info.Username = u.User.Username()
				uCopy := *u
				uCopy.User = nil
				info.URL = uCopy.String()
			} else {
				info.URL = raw
			}
			return info
		}
	}
	return nil
}

func formatHostPort(scheme, host, port string) string {
	host = strings.TrimSpace(host)
	port = strings.TrimSpace(port)
	if port != "" && port != "0" {
		return fmt.Sprintf("%s://%s:%s", scheme, host, port)
	}
	return fmt.Sprintf("%s://%s", scheme, host)
}

func ensureScheme(defaultScheme, raw string) string {
	if strings.Contains(raw, "://") {
		return raw
	}
	return defaultScheme + "://" + raw
}
