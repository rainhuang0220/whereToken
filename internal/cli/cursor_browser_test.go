package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowserBridge(t *testing.T) {
	dir := t.TempDir()
	home := testhome.New(dir)
	app, _, _ := testApp(nil)
	app.Now = func() time.Time { return time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC) }
	app.Loc = time.UTC
	app.LookupEnv = func(string) string { return "" }
	send := func(action, csv string) browserResponse {
		var in, out bytes.Buffer
		plan := 60.5
		data, _ := json.Marshal(browserRequest{Action: action, CSV: csv, Plan: &plan})
		binary.Write(&in, binary.NativeEndian, uint32(len(data)))
		in.Write(data)
		app.Stdin = &in
		app.Stdout = &out
		if app.runNativeBrowser(home) != ExitOK || out.Len() < 4 || int(binary.NativeEndian.Uint32(out.Bytes())) != out.Len()-4 {
			t.Fatal("framing")
		}
		var reply browserResponse
		if err := json.Unmarshal(out.Bytes()[4:], &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	if send("status", "").Status != "off" {
		t.Fatal("silent registration")
	}
	for _, platform := range []string{"linux", "windows", "darwin"} {
		if err := installBrowser(home, platform, "test path", func(string) error { return nil }); err != nil {
			t.Fatal(err)
		}
		for _, d := range browserManifestDirs(home, platform) {
			b, err := os.ReadFile(filepath.Join(d, browserHost+".json"))
			if err != nil || !bytes.Contains(b, []byte(browserOrigin)) {
				t.Fatal("native allowlist")
			}
		}
	}
	manifest, _ := extensionFiles.ReadFile("cursorbrowser/manifest.json")
	var info struct {
		Key         string
		Permissions []string
	}
	json.Unmarshal(manifest, &info)
	key, _ := base64.StdEncoding.DecodeString(info.Key)
	id := strings.Map(func(r rune) rune { return 'a' + rune(strings.IndexRune("0123456789abcdef", r)) }, fmt.Sprintf("%x", sha256.Sum256(key))[:32])
	if !strings.Contains(browserOrigin, id) || strings.Contains(strings.Join(info.Permissions, ","), "cookies") {
		t.Fatal("wrong extension identity or permissions")
	}
	csv := "Date,Model,Input (w/o Cache Write),Cache Read,Input (w/ Cache Write),Output Tokens,Total Tokens\n"
	for i := 1; i < 5; i++ {
		csv += fmt.Sprintf("2026-12-0%dT00:01:00Z,grok-bot-default,1,2,3,4,10\n", i)
	}
	if send("sync", csv).Status != "mismatch" {
		t.Fatal("unattended bootstrap")
	}
	if r := send("connect", csv); r.Status != "ok" || r.Added != 4 {
		t.Fatal(r)
	}
	if r := send("sync", csv); r.Status != "ok" || r.Added != 0 {
		t.Fatal(r)
	}
	if send("connect", strings.ReplaceAll(csv, "default", "other")).Status != "mismatch" {
		t.Fatal("cross-account merge")
	}
	var res scan.Result
	restoreBoundCursorHistoryForReport(home, &res)
	if len(res.Events) != 4 {
		t.Fatal("browser-only history not visible")
	}
	path, _ := ledger.PathFor(home)
	lg, err := ledger.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := lg.AuditedWindows("cursor", ""); len(w) != 0 {
		t.Fatal("CSV certified")
	}
	lg.Close()
	if d := app.formatDayDiagnosis(home, "2026-12-02"); !strings.Contains(d, "latest_cursor_plan_percent: 60.50%") || !strings.Contains(d, "zone_subset: source=grok_bot tokens=10") {
		t.Fatal(d)
	}
	if app.cursorDisconnect(home) != ExitOK || send("sync", csv).Status != "off" {
		t.Fatal("disconnect")
	}
}

func TestBrowserReachesBackToOverlapAfterAbsence(t *testing.T) {
	home := testhome.New(t.TempDir())
	app, _, _ := testApp(nil)
	if err := installBrowser(home, "linux", "/example", nil); err != nil {
		t.Fatal(err)
	}
	csv := "Date,Model,Input (w/o Cache Write),Cache Read,Input (w/ Cache Write),Output Tokens,Total Tokens\n"
	for i := 1; i <= 4; i++ {
		csv += fmt.Sprintf("2026-05-0%dT00:01:00Z,grok-bot-default,1,2,3,4,10\n", i)
	}
	if r := app.browserMessage(home, browserRequest{Action: "connect", CSV: csv}); r.Added != 4 {
		t.Fatal(r)
	}
	request, _ := json.Marshal(app.browserMessage(home, browserRequest{Action: "status"}))
	var hint struct{ Since string }
	json.Unmarshal(request, &hint)
	if hint.Since != "2026-05-02" {
		t.Errorf("need third latest distinct reading for catch-up, got %q", hint.Since)
	}
	csv += "2026-08-15T00:01:00Z,grok-bot-default,1,2,3,4,10\n"
	if r := app.browserMessage(home, browserRequest{Action: "sync", CSV: csv}); r.Added != 1 {
		t.Fatal(r)
	}
	if r := app.browserMessage(home, browserRequest{Action: "sync", CSV: csv}); r.Added != 0 || r.Status != "ok" {
		t.Fatal(r)
	}
}

func TestBrowserFailureVisibleAndSanitized(t *testing.T) {
	home := testhome.New(t.TempDir())
	app, _, _ := testApp(nil)
	if err := installBrowser(home, "linux", "/example", nil); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"forbidden", "private-body"} {
		var req browserRequest
		json.Unmarshal([]byte(`{"action":"failure","reason":"`+reason+`"}`), &req)
		app.browserMessage(home, req)
		d := app.formatDayDiagnosis(home, "2026-08-16")
		if !strings.Contains(d, "cursor_browser_attempt: forbidden") || strings.Contains(d, "private-body") {
			t.Fatal(d)
		}
	}
}
