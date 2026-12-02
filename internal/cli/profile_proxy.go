package cli

import (
	"bufio"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
)

// profileRefreshProxy prefers the process environment, then the proxy URL
// captured from the shell that enabled refresh, then the macOS system proxy.
// Nothing here is a fixed port or host.
func profileRefreshProxy(req *http.Request) (*url.URL, error) {
	if req != nil {
		if proxy, err := http.ProxyFromEnvironment(req); proxy != nil || err != nil {
			return proxy, err
		}
	}
	if proxy := proxyFromFile(profileProxyFilePath()); proxy != nil {
		return proxy, nil
	}
	if runtime.GOOS == "darwin" {
		if proxy := systemProxy(req); proxy != nil {
			return proxy, nil
		}
	}
	return nil, nil
}

func profileProxyFilePath() string {
	if v := strings.TrimSpace(os.Getenv("WHERETOKEN_PROXY_FILE")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(home, "AppData", "Roaming", "whereToken", "profile-proxy-url")
	}
	dir := filepath.Join(home, ".config", "wheretoken")
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		dir = filepath.Join(xdg, "wheretoken")
	}
	return filepath.Join(dir, "profile-proxy-url")
}

func profileProxyFile(home adapter.Home) string {
	return filepath.Join(filepath.Dir(publicprofile.ConfigPathIn(home)), "profile-proxy-url")
}

func writeProfileProxyFile(path string) error {
	raw := firstProxyEnv()
	if raw == "" || path == "" {
		return nil
	}
	proxy, err := parseProxyLine(raw)
	if err != nil || proxy == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".profile-proxy-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.WriteString(proxy.String() + "\n"); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

func firstProxyEnv() string {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

func proxyFromFile(path string) *url.URL {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadString('\n')
	if err != nil && line == "" {
		return nil
	}
	proxy, err := parseProxyLine(line)
	if err != nil {
		return nil
	}
	return proxy
}

func parseProxyLine(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\r\n") {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return nil, err
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return u, nil
	default:
		return nil, nil
	}
}

var (
	systemProxyMu   sync.Mutex
	systemProxyText string
	systemProxyAt   time.Time
)

func systemProxy(req *http.Request) *url.URL {
	text := cachedSystemProxy()
	if text == "" || req == nil || req.URL == nil {
		return nil
	}
	return parseSCUtilProxy(text, req.URL.Scheme == "https")
}

func cachedSystemProxy() string {
	systemProxyMu.Lock()
	defer systemProxyMu.Unlock()
	if time.Since(systemProxyAt) < 30*time.Second {
		return systemProxyText
	}
	systemProxyAt = time.Now()
	systemProxyText = readSystemProxy()
	return systemProxyText
}

func parseSCUtilProxy(text string, https bool) *url.URL {
	values := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		values[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	prefix := "HTTP"
	if https {
		prefix = "HTTPS"
	}
	if values[prefix+"Enable"] != "1" {
		return nil
	}
	host := values[prefix+"Proxy"]
	port := values[prefix+"Port"]
	if host == "" || port == "" {
		return nil
	}
	if _, err := strconv.Atoi(port); err != nil {
		return nil
	}
	u, err := url.Parse("http://" + host + ":" + port)
	if err != nil || u.Host == "" {
		return nil
	}
	return u
}
