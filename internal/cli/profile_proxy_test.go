package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseProxyLineAcceptsLocalProxySchemesOnly(t *testing.T) {
	u, err := parseProxyLine("http://127.0.0.1:9")
	if err != nil || u == nil || u.Port() != "9" {
		t.Fatalf("proxy %v %v", u, err)
	}
	if u, err := parseProxyLine("ftp://127.0.0.1:9"); err != nil || u != nil {
		t.Fatalf("ftp %v %v", u, err)
	}
	if u, _ := parseProxyLine("http://127.0.0.1:9\nhttp://evil"); u != nil {
		t.Fatal("newline accepted")
	}
}

func TestProxyFileIsReadWithoutAHardcodedPort(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile-proxy-url")
	if err := os.WriteFile(path, []byte("http://127.0.0.1:9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := proxyFromFile(path)
	if got == nil || got.Host != "127.0.0.1:9" {
		t.Fatalf("file proxy %v", got)
	}
	if proxyFromFile(filepath.Join(dir, "missing")) != nil {
		t.Fatal("missing file produced a proxy")
	}
}

func TestParseSCUtilProxyIgnoresADisabledSystemProxy(t *testing.T) {
	off := "HTTPEnable : 0\nHTTPSEnable : 0\nHTTPSProxy : 127.0.0.1\nHTTPSPort : 9\n"
	if parseSCUtilProxy(off, true) != nil {
		t.Fatal("disabled proxy was used")
	}
	on := "HTTPSEnable : 1\nHTTPSProxy : 127.0.0.1\nHTTPSPort : 9\n"
	got := parseSCUtilProxy(on, true)
	if got == nil || got.Host != "127.0.0.1:9" {
		t.Fatalf("system proxy %v", got)
	}
}
