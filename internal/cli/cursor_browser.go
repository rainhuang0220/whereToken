package cli

import (
	"embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
)

//go:embed cursorbrowser/manifest.json cursorbrowser/worker.js
var extensionFiles embed.FS

const browserHost = "io.github.wheretoken.cursor"

func browserDir(h adapter.Home) string {
	return filepath.Join(h.XDGConfig("wheretoken"), "cursor-browser")
}
func browserEnabled(h adapter.Home) bool {
	data, err := os.ReadFile(filepath.Join(browserDir(h), "enabled"))
	return err == nil && string(data) == browserOrigin
}
func browserManifestDirs(h adapter.Home, platform string) []string {
	switch platform {
	case "windows":
		return []string{browserDir(h)}
	case "darwin":
		return []string{h.AppSupport("Google/Chrome/NativeMessagingHosts"), h.AppSupport("Microsoft Edge/NativeMessagingHosts"), h.AppSupport("Chromium/NativeMessagingHosts")}
	default:
		return []string{h.XDGConfig("google-chrome/NativeMessagingHosts"), h.XDGConfig("microsoft-edge/NativeMessagingHosts"), h.XDGConfig("chromium/NativeMessagingHosts")}
	}
}
func writePrivateFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".wheretoken-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
func installBrowser(h adapter.Home, platform, exe string, register func(string) error) error {
	dir := browserDir(h)
	for _, name := range []string{"manifest.json", "worker.js"} {
		data, err := extensionFiles.ReadFile("cursorbrowser/" + name)
		if err != nil {
			return err
		}
		if err := writePrivateFile(filepath.Join(dir, "extension", name), data); err != nil {
			return err
		}
	}
	manifest, err := json.Marshal(map[string]any{"name": browserHost, "description": "whereToken local usage import", "path": exe, "type": "stdio", "allowed_origins": []string{browserOrigin}})
	if err != nil {
		return err
	}
	for _, base := range browserManifestDirs(h, platform) {
		path := filepath.Join(base, browserHost+".json")
		if err := writePrivateFile(path, manifest); err != nil {
			return err
		}
		if platform == "windows" {
			if err := register(path); err != nil {
				return err
			}
		}
	}
	return writePrivateFile(filepath.Join(dir, "enabled"), []byte(browserOrigin))
}
func (a *App) cursorBrowser(h adapter.Home, f Flags) int {
	if f.Home != "" || a.LookupEnv("WHERETOKEN_HOME") != "" || a.LookupEnv("WHERETOKEN_LEDGER") != "" || a.wantOffline(f) {
		fmt.Fprintln(a.Stderr, "cursor browser requires the default home and ledger in online mode")
		return ExitFail
	}
	exe, err := a.refreshProgramPath()
	if err != nil || installBrowser(h, a.GOOS, exe, registerBrowserManifest) != nil {
		fmt.Fprintln(a.Stderr, "cursor browser: registration unavailable")
		return ExitFail
	}
	fmt.Fprintln(a.Stdout, "Chrome / Edge → 扩展程序 → 开发者模式 → 加载已解压的扩展程序")
	fmt.Fprintln(a.Stdout, filepath.Join(browserDir(h), "extension"))
	fmt.Fprintln(a.Stdout, "登录 Cursor，点击 whereToken 扩展图标同步最近 31 个 UTC 日期。断档时最多回查 366 个 UTC 日期。浏览器运行时每小时同步。使用 wheretoken cursor disconnect 停止。")
	return ExitOK
}

type browserRequest struct {
	Action string   `json:"action"`
	Reason string   `json:"reason"`
	CSV    string   `json:"csv"`
	Plan   *float64 `json:"plan"`
}
type browserResponse struct {
	Status string `json:"status"`
	Added  int    `json:"added"`
	Since  string `json:"since,omitempty"`
}

// Chromium starts one native host per sendNativeMessage. Only a bounded CSV
// and optional plan percentage are accepted. No URL, path, ledger key or command is controlled by the sender.
func (a *App) browserMessage(h adapter.Home, r browserRequest) (reply browserResponse) {
	reply = browserResponse{Status: "off"}
	if !browserEnabled(h) || a.envOffline() || a.LookupEnv("WHERETOKEN_NO_LEDGER") == "1" {
		return reply
	}
	switch r.Action {
	case "status":
		reply.Status = "ready"
		if path, err := ledger.PathFor(h); err == nil {
			if lg, err := ledger.OpenReadOnly(path); err == nil {
				reply.Since, _ = lg.BrowserOverlapDay()
				lg.Close()
			}
		}
		return reply
	case "failure":
		if browserFailure(r.Reason) {
			writeBrowserAttempt(h, r.Reason, a.Now())
			return browserResponse{Status: "recorded"}
		}
		return reply
	case "connect", "sync":
		defer func() {
			if reply.Status != "off" {
				writeBrowserAttempt(h, reply.Status, a.Now())
			}
		}()
	default:
		return reply
	}
	now := a.Now()
	reply.Status = "invalid"
	events, _, err := cursor.ReadExport(strings.NewReader(r.CSV), now)
	if err != nil {
		return reply
	}
	if len(events) == 0 {
		reply.Status = "empty"
		return reply
	}
	reply.Status = "busy"
	release, ok, err := proclock.TryLock(a.scanLockPath(h))
	if err != nil || !ok {
		return reply
	}
	defer release()
	if !browserEnabled(h) {
		return browserResponse{Status: "off"}
	}
	reply.Status = "storage"
	path, err := ledger.PathFor(h)
	if err != nil {
		return reply
	}
	lg, err := ledger.Open(path)
	if err != nil {
		return reply
	}
	defer lg.Close()
	result, err := lg.ImportBrowserExport(events, now, r.Action == "connect")
	if err != nil {
		if errors.Is(err, ledger.ErrExportMismatch) || errors.Is(err, ledger.ErrObservationRegression) {
			reply.Status = "mismatch"
		}
		return reply
	}
	if r.Plan != nil && *r.Plan >= 0 && *r.Plan <= 100 {
		_ = lg.SetMeta(cursor.PlanQuotaMeta, fmt.Sprintf("%s %.4f", now.UTC().Format(time.RFC3339), *r.Plan))
	}
	if lg.SetMeta("cursor_browser_last_sync", now.UTC().Format(time.RFC3339)) != nil {
		return reply
	}
	return browserResponse{Status: "ok", Added: result.Added}
}
func (a *App) runNativeBrowser(h adapter.Home) int {
	in := a.Stdin
	if in == nil {
		in = os.Stdin
	}
	var size uint32
	if binary.Read(in, binary.NativeEndian, &size) != nil || size == 0 || size > 48<<20 {
		return ExitFail
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(in, buf); err != nil {
		return ExitFail
	}
	var r browserRequest
	if json.Unmarshal(buf, &r) != nil {
		return ExitFail
	}
	b, err := json.Marshal(a.browserMessage(h, r))
	if err != nil {
		return ExitFail
	}
	if binary.Write(a.Stdout, binary.NativeEndian, uint32(len(b))) != nil {
		return ExitFail
	}
	if _, err := a.Stdout.Write(b); err != nil {
		return ExitFail
	}
	return ExitOK
}

func browserFailure(code string) bool {
	switch code {
	case "network", "invalid", "forbidden", "unauthorized", "redirect", "rate_limited":
		return true
	}
	return false
}
func writeBrowserAttempt(h adapter.Home, code string, now time.Time) {
	_ = writePrivateFile(filepath.Join(browserDir(h), "last-attempt"), []byte(code+" "+now.UTC().Format(time.RFC3339)))
}
func readBrowserAttempt(h adapter.Home) (string, string) {
	data, err := os.ReadFile(filepath.Join(browserDir(h), "last-attempt"))
	code, stamp, _ := strings.Cut(string(data), " ")
	_, errTime := time.Parse(time.RFC3339, stamp)
	if err != nil || errTime != nil || (!browserFailure(code) && code != "ok" && code != "busy" && code != "empty" && code != "mismatch" && code != "storage") {
		return "unavailable", ""
	}
	return code, stamp
}
