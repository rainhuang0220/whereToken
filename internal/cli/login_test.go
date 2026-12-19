package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/community"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

type memCreds struct {
	m map[string]string
}

func (m *memCreds) Get(k string) (string, error) {
	v, ok := m.m[k]
	if !ok {
		return "", credstore.ErrNotFound
	}
	return v, nil
}
func (m *memCreds) Set(k, v string) error { m.m[k] = v; return nil }
func (m *memCreds) Delete(k string) error { delete(m.m, k); return nil }

func jsonRes(code int, v any) (*http.Response, error) {
	var raw []byte
	if v != nil {
		raw, _ = json.Marshal(v)
	}
	return &http.Response{
		StatusCode: code,
		Body:       io.NopCloser(bytes.NewReader(raw)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}, nil
}

func TestLoginStoresDeviceTokenAndDoesNotPrintSecret(t *testing.T) {
	creds := &memCreds{m: map[string]string{}}
	n := 0
	app, out, errb := testApp([]string{"login"})
	app.Home = testhome.New(t.TempDir())
	app.Creds = creds
	app.GOOS, app.GOARCH = "darwin", "arm64"
	app.Version = "0.7.0"
	app.LookupEnv = func(k string) string {
		if k == "WHERETOKEN_HOSTED_URL" {
			return "https://wheretoken.plainlist.space"
		}
		return ""
	}
	app.OpenURL = func(string) error { return nil }
	app.Sleep = func(time.Duration) {}
	app.HTTPDo = func(req *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/pair/start"):
			return jsonRes(200, map[string]any{
				"display_code":     "ABCD-EFGH",
				"device_secret":    "sekrit",
				"verification_url": "https://wheretoken.plainlist.space/pair/ABCD-EFGH",
			})
		case strings.HasSuffix(req.URL.Path, "/pair/status"):
			n++
			if n == 1 {
				return jsonRes(200, map[string]any{"status": "pending"})
			}
			return jsonRes(200, map[string]any{
				"status":          "approved",
				"device_token":    "wtd_1.tok",
				"user_login":      "rainhuang0220",
				"device_id":       "dev-uuid",
				"source_hmac_key": base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
			})
		case req.Method == http.MethodPut && strings.HasSuffix(req.URL.Path, "/sync/batch"):
			return jsonRes(200, map[string]any{"ok": true})
		default:
			return jsonRes(404, nil)
		}
	}
	if code := app.Run(); code != 0 {
		t.Fatalf("exit %d err=%s", code, errb.String())
	}
	if creds.m[credstore.KeyDeviceToken] != "wtd_1.tok" {
		t.Fatalf("token %v", creds.m)
	}
	s := out.String()
	if !strings.Contains(s, "https://wheretoken.plainlist.space/pair/ABCD-EFGH") {
		t.Fatalf("url: %s", s)
	}
	if strings.Contains(s, "sekrit") || strings.Contains(s, "wtd_1.tok") {
		t.Fatalf("secret printed: %s", s)
	}
	if !strings.Contains(s, "rainhuang0220") {
		t.Fatalf("login: %s", s)
	}
	if !strings.Contains(s, "Synced") || !strings.Contains(s, "Open:") {
		t.Fatalf("auto-sync: %s", s)
	}
}

func TestLoginNoSyncSkipsUpload(t *testing.T) {
	creds := &memCreds{m: map[string]string{}}
	var put bool
	app, out, errb := testApp([]string{"login", "--no-sync"})
	app.Home = testhome.New(t.TempDir())
	app.Creds = creds
	app.OpenURL = func(string) error { return nil }
	app.Sleep = func(time.Duration) {}
	app.LookupEnv = func(k string) string {
		if k == "WHERETOKEN_HOSTED_URL" {
			return "https://wheretoken.plainlist.space"
		}
		return ""
	}
	app.HTTPDo = func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/pair/start") {
			return jsonRes(200, map[string]any{
				"display_code": "ABCD-EFGH", "device_secret": "sekrit",
				"verification_url": "https://wheretoken.plainlist.space/pair/ABCD-EFGH",
			})
		}
		if strings.HasSuffix(req.URL.Path, "/pair/status") {
			return jsonRes(200, map[string]any{
				"status": "approved", "device_token": "wtd_1.tok",
				"user_login": "rainhuang0220", "device_id": "dev-uuid",
				"source_hmac_key": base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
			})
		}
		if req.Method == http.MethodPut {
			put = true
			return jsonRes(200, map[string]any{"ok": true})
		}
		return jsonRes(404, nil)
	}
	if code := app.Run(); code != 0 {
		t.Fatalf("exit %d %s", code, errb.String())
	}
	if put {
		t.Fatal("login --no-sync uploaded a batch")
	}
	if creds.m[credstore.KeyDeviceToken] != "wtd_1.tok" {
		t.Fatal("token missing")
	}
	if strings.Contains(out.String(), "Synced") {
		t.Fatalf("%s", out.String())
	}
}

func TestLoginKeepsCredsIfInitialSyncFails(t *testing.T) {
	creds := &memCreds{m: map[string]string{}}
	app, _, errb := testApp([]string{"login"})
	app.Home = testhome.New(t.TempDir())
	app.Creds = creds
	app.OpenURL = func(string) error { return nil }
	app.Sleep = func(time.Duration) {}
	app.LookupEnv = func(k string) string {
		if k == "WHERETOKEN_HOSTED_URL" {
			return "https://wheretoken.plainlist.space"
		}
		return ""
	}
	app.HTTPDo = func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/pair/start") {
			return jsonRes(200, map[string]any{
				"display_code": "ABCD-EFGH", "device_secret": "sekrit",
				"verification_url": "https://wheretoken.plainlist.space/pair/X",
			})
		}
		if strings.HasSuffix(req.URL.Path, "/pair/status") {
			return jsonRes(200, map[string]any{
				"status": "approved", "device_token": "wtd_1.tok",
				"user_login": "rainhuang0220", "device_id": "dev-uuid",
				"source_hmac_key": base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
			})
		}
		if req.Method == http.MethodPut {
			return jsonRes(503, map[string]any{"error": "down"})
		}
		return jsonRes(404, nil)
	}
	if code := app.Run(); code == 0 {
		t.Fatal("expected sync failure")
	}
	if creds.m[credstore.KeyDeviceToken] != "wtd_1.tok" {
		t.Fatal("pairing was rolled back")
	}
	if !strings.Contains(errb.String(), "Initial sync failed") || !strings.Contains(errb.String(), "wheretoken sync") {
		t.Fatalf("%s", errb.String())
	}
}

func TestLogoutRequiresRemoteRevokeBeforeDeleting(t *testing.T) {
	creds := &memCreds{m: map[string]string{credstore.KeyDeviceToken: "wtd_1.tok"}}
	app, _, errb := testApp([]string{"logout"})
	app.Home = testhome.New(t.TempDir())
	app.Creds = creds
	creds.m[credstore.KeyService] = serviceID("https://example.test")
	app.LookupEnv = func(k string) string {
		if k == "WHERETOKEN_HOSTED_URL" {
			return "https://example.test"
		}
		return ""
	}
	app.HTTPDo = func(req *http.Request) (*http.Response, error) {
		return nil, io.EOF
	}
	if app.Run() == 0 {
		t.Fatal("logout succeeded while offline")
	}
	if creds.m[credstore.KeyDeviceToken] != "wtd_1.tok" {
		t.Fatal("deleted local token after network failure")
	}
	if !strings.Contains(errb.String(), "not deleted") {
		t.Fatalf("%s", errb.String())
	}
}

func TestSyncUploadsAllowlistPayload(t *testing.T) {
	hmacKey := make([]byte, 32)
	creds := &memCreds{m: map[string]string{
		credstore.KeyDeviceToken: "wtd_1.tok",
		credstore.KeyDeviceID:    "dev-1",
		credstore.KeyHMAC:        base64.RawURLEncoding.EncodeToString(hmacKey),
	}}
	var gotBody []byte
	var profileBody []byte
	app, _, errb := testApp([]string{"sync"})
	app.Creds = creds
	app.Home = testhome.New(t.TempDir())
	app.LookupEnv = func(k string) string {
		if k == "WHERETOKEN_HOSTED_URL" {
			return "https://wheretoken.plainlist.space"
		}
		return ""
	}
	app.Scan = func(adapter.Home) scan.Result {
		ev := event.UsageEvent{
			Source: "claude", Vendor: "anthropic", Model: "claude-opus-4.6",
			SourceRoot: "/Users/rainhuang/.claude", Workspace: "/Users/rainhuang/proj",
			SessionID: "sess", Timestamp: time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC),
			Miss: 1000, Quality: event.QualityAuthoritative, Derivation: event.DeriveRaw,
		}
		return scan.Result{Events: []event.UsageEvent{ev}, Summary: metric.Aggregate([]event.UsageEvent{ev}, nil)}
	}
	app.HTTPDo = func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPut && strings.HasSuffix(req.URL.Path, "/sync/batch") {
			gotBody, _ = io.ReadAll(req.Body)
			return jsonRes(200, map[string]any{"ok": true})
		}
		if req.Method == http.MethodPut && strings.HasSuffix(req.URL.Path, "/sync/public-profile") {
			profileBody, _ = io.ReadAll(req.Body)
			return jsonRes(200, map[string]any{"ok": true, "readme": "coalesced"})
		}
		return jsonRes(404, nil)
	}
	if code := app.Run(); code != 0 {
		t.Fatalf("exit %d %s", code, errb.String())
	}
	low := strings.ToLower(string(gotBody))
	for _, bad := range []string{"prompt", "workspace", "/users/rainhuang", "sess", "source_root"} {
		if strings.Contains(low, bad) {
			t.Fatalf("payload contains %q: %s", bad, gotBody)
		}
	}
	if len(profileBody) == 0 {
		t.Fatal("sync did not upload a public profile")
	}
	profileText := strings.ToLower(string(profileBody))
	for _, bad := range []string{"/users/rainhuang", "source_root", "access_token", "device_token"} {
		if strings.Contains(profileText, bad) {
			t.Fatalf("public profile contains %q", bad)
		}
	}
	if !strings.Contains(profileText, "wheretoken.public-profile") || !strings.Contains(profileText, `"live_sync": false`) {
		t.Fatalf("public profile shape: %s", profileBody)
	}
}

func TestReportDoesNotRequireLogin(t *testing.T) {
	app, _, errb := testApp(nil)
	app.Scan = func(adapter.Home) scan.Result {
		return scan.Result{Errors: []string{}}
	}
	if code := app.Run(); code != 0 {
		t.Fatalf("report exit %d %s", code, errb.String())
	}
}

func TestDoHTTPRefusesProductionFromATest(t *testing.T) {
	app, _, _ := testApp(nil)
	app.HTTPDo = nil
	req, err := http.NewRequest(http.MethodGet, "https://wheretoken.plainlist.space/api/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.doHTTP(req); err == nil || !strings.Contains(err.Error(), "refusing to dial") {
		t.Fatalf("production dial err=%v", err)
	}
	req, err = http.NewRequest(http.MethodGet, "http://127.0.0.1:1/api/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = app.doHTTP(req)
	if err != nil && strings.Contains(err.Error(), "refusing to dial") {
		t.Fatal("loopback was treated as production")
	}
}

// A failed Set can partially replace a file, and an OS-backed store may
// acknowledge an operation while reads still return the old value.
type faultPairing struct {
	memCreds
	failSet, failDelete, stale, failRead string
	mixed                                bool
}

func (s *faultPairing) Get(k string) (string, error) {
	if s.failRead == k {
		return "", errors.New("private-fixture")
	}
	return s.memCreds.Get(k)
}

func (s *faultPairing) Set(k, v string) error {
	if s.stale == k {
		return nil
	}
	if (k == credstore.KeyLogin || k == credstore.KeyDeviceID || k == credstore.KeyHMAC) && s.m[credstore.KeyDeviceToken] != "" && s.m[k] != v {
		s.mixed = true
	}
	if s.failSet == k {
		s.failSet = ""
		s.m[k] = "partial"
		return errors.New("private-fixture")
	}
	return s.memCreds.Set(k, v)
}

func (s *faultPairing) Delete(k string) error {
	if s.failDelete == k {
		s.failDelete = ""
		return errors.New("private-fixture")
	}
	if s.stale == k {
		return nil
	}
	return s.memCreds.Delete(k)
}

func priorPairing() map[string]string {
	return map[string]string{
		credstore.KeyLogin:       "prior",
		credstore.KeyDeviceID:    "prior-id",
		credstore.KeyHMAC:        base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)),
		credstore.KeyDeviceToken: "prior-token",
	}
}

func TestLoginPairingFailuresDoNotSync(t *testing.T) {
	keys := []string{credstore.KeyLogin, credstore.KeyDeviceID, credstore.KeyHMAC, credstore.KeyDeviceToken}
	for _, key := range keys {
		for _, fault := range []string{"initial", "replace", "read", "stale", "missing"} {
			t.Run(fault+"/"+key, func(t *testing.T) {
				cs := &faultPairing{memCreds: memCreds{m: priorPairing()}}
				approved := map[string]string{"status": "approved", "user_login": "new", "device_id": "new-id", "source_hmac_key": base64.RawURLEncoding.EncodeToString(make([]byte, 32)), "device_token": "new-token"}
				switch fault {
				case "initial":
					clear(cs.m)
					cs.failSet = key
				case "replace":
					cs.failSet = key
				case "stale":
					cs.stale = key
				case "read":
					cs.failRead = key
				case "missing":
					delete(approved, strings.ReplaceAll(key, "-", "_"))
				}
				before := maps.Clone(cs.m)
				app, out, errb := testApp([]string{"login"})
				app.Home = testhome.New(t.TempDir())
				app.Creds = cs
				app.Sleep = func(time.Duration) {}
				app.OpenURL = func(string) error { return nil }
				scanned, uploaded := false, false
				app.Scan = func(adapter.Home) scan.Result { scanned = true; return scan.Result{} }
				app.HTTPDo = func(req *http.Request) (*http.Response, error) {
					switch req.URL.Path {
					case "/api/v1/pair/start":
						return jsonRes(200, map[string]string{"display_code": "TEST", "device_secret": "private-fixture", "verification_url": "https://example.test/pair/TEST"})
					case "/api/v1/pair/status":
						return jsonRes(200, approved)
					default:
						uploaded = true
						return jsonRes(200, nil)
					}
				}
				if app.Run() != ExitFail || scanned || uploaded || strings.Contains(out.String(), "Signed in") {
					t.Error("pairing failure reported success or started sync")
				}
				if cs.mixed || !maps.Equal(cs.m, before) {
					t.Error("mixed device contexts or failed to restore prior credentials")
				}
				if errb.Len() == 0 || strings.Contains(out.String()+errb.String(), "private-fixture") || strings.Contains(errb.String(), "new-token") {
					t.Error("missing or unsafe pairing diagnostic")
				}
			})
		}
	}
}

func TestLogoutCleanupCanRetry(t *testing.T) {
	for _, key := range []string{credstore.KeyLogin, credstore.KeyDeviceID, credstore.KeyHMAC, credstore.KeyDeviceToken} {
		for _, fault := range []string{"error", "silent"} {
			t.Run(fault+"/"+key, func(t *testing.T) {
				cs := &faultPairing{memCreds: memCreds{m: priorPairing()}}
				if fault == "error" {
					cs.failDelete = key
				} else {
					cs.stale = key
				}
				app, out, errb := testApp([]string{"logout"})
				app.Creds = cs
				app.Home = testhome.New(t.TempDir())
				revoked := false
				app.HTTPDo = func(req *http.Request) (*http.Response, error) {
					if req.URL.Path != "/api/v1/devices/self/revoke" || req.Header.Get("Authorization") != "Bearer prior-token" {
						t.Fatal("revoked wrong pairing")
					}
					if revoked {
						return jsonRes(401, nil)
					}
					revoked = true
					return jsonRes(204, nil)
				}
				if app.Run() != ExitFail || !revoked || !strings.Contains(errb.String(), "wheretoken logout") || strings.Contains(out.String(), "logged out") || strings.Contains(errb.String(), "private-fixture") {
					t.Fatal("local deletion failure must be visible, redacted and retryable")
				}
				cs.stale = ""
				if app.Run() != ExitOK || len(cs.m) != 0 || !strings.Contains(out.String(), "logged out") {
					t.Fatal("second logout did not complete cleanup")
				}
			})
		}
	}
}

func TestLoginDoesNotUploadIfPairingChangesDuringScan(t *testing.T) {
	cs := &faultPairing{memCreds: memCreds{m: priorPairing()}}
	app, _, errb := testApp([]string{"login"})
	app.Creds = cs
	app.Home = testhome.New(t.TempDir())
	app.Sleep = func(time.Duration) {}
	app.OpenURL = func(string) error { return nil }
	scanned := false
	app.Scan = func(adapter.Home) scan.Result {
		if cs.mixed || cs.m[credstore.KeyDeviceToken] != "new-token" || cs.m[credstore.KeyDeviceID] != "new-id" {
			t.Fatal("new pairing was not committed safely")
		}
		scanned = true
		cs.m = priorPairing()
		return scan.Result{}
	}
	app.HTTPDo = func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v1/pair/start":
			return jsonRes(200, map[string]string{"display_code": "TEST", "device_secret": "private-fixture", "verification_url": "https://example.test/pair/TEST"})
		case "/api/v1/pair/status":
			return jsonRes(200, map[string]string{
				"status": "approved", "user_login": "new", "device_id": "new-id", "device_token": "new-token",
				"source_hmac_key": base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
			})
		default:
			t.Fatal("uploaded after the active account changed")
			return nil, io.EOF
		}
	}
	if app.Run() != ExitFail || !scanned || !maps.Equal(cs.m, priorPairing()) || errb.Len() == 0 {
		t.Fatal("account change was not handled safely")
	}
}

func TestLogoutPreservesPairingChangedDuringRevoke(t *testing.T) {
	cs := &memCreds{m: priorPairing()}
	app, out, errb := testApp([]string{"logout"})
	app.Creds = cs
	app.Home = testhome.New(t.TempDir())
	replacement := priorPairing()
	replacement[credstore.KeyDeviceToken] = "new-token"
	replacement[credstore.KeyDeviceID] = "new-id"
	app.HTTPDo = func(req *http.Request) (*http.Response, error) {
		cs.m = maps.Clone(replacement)
		return jsonRes(204, nil)
	}
	if app.Run() != ExitFail || !maps.Equal(cs.m, replacement) || errb.Len() == 0 || strings.Contains(out.String(), "logged out") {
		t.Fatal("logout cleared a different pairing")
	}
}

func TestSyncRejectsPairingChangeWhileScanning(t *testing.T) {
	app, _, _ := testApp([]string{"sync"})
	cs := &memCreds{m: priorPairing()}
	app.Home = testhome.New(t.TempDir())
	app.Creds = cs
	app.Scan = func(adapter.Home) scan.Result { cs.m[credstore.KeyDeviceToken] = "other"; return fixtureResult() }
	calls := 0
	app.HTTPDo = func(*http.Request) (*http.Response, error) { calls++; return jsonRes(200, nil) }
	if code := app.Run(); code != ExitFail || calls != 0 {
		t.Fatalf("changed account exit=%d calls=%d", code, calls)
	}
}

func TestNoUploadAcrossPairingOrCountingChanges(t *testing.T) {
	for _, cmd := range []string{"sync", "scan", "profile refresh --quiet"} {
		for _, key := range []string{credstore.KeyDeviceID, credstore.KeyHMAC, credstore.KeyLogin, "unresolved"} {
			t.Run(cmd+"/"+key, func(t *testing.T) {
				app, _, _ := testApp(strings.Fields(cmd))
				cs := &memCreds{m: priorPairing()}
				app.Home = testhome.New(t.TempDir())
				app.Creds = cs
				scanned, uploads := false, 0
				app.Scan = func(adapter.Home) scan.Result {
					scanned = true
					res := fixtureResult()
					if key == "unresolved" {
						res.Errors = append(res.Errors, "codex: MIXED_COUNTERS_UNRESOLVED")
					} else {
						cs.m[key] = "replacement"
					}
					return res
				}
				app.HTTPDo = func(req *http.Request) (*http.Response, error) {
					if req.Method != http.MethodGet {
						uploads++
					}
					return jsonRes(404, nil)
				}
				code := app.Run()
				if !scanned || uploads != 0 || cmd == "sync" && code == ExitOK {
					t.Fatalf("scanned=%t uploads=%d exit=%d", scanned, uploads, code)
				}
			})
		}
	}
}

func TestPairingIsBoundToService(t *testing.T) {
	for _, command := range []string{"sync", "sync reconcile --dry-run", "profile refresh --quiet", "logout"} {
		t.Run(command, func(t *testing.T) {
			a, _, _ := testApp(strings.Fields(command))
			a.Home = testhome.New(t.TempDir())
			a.Creds = &memCreds{m: priorPairing()}
			a.LookupEnv = func(k string) string {
				if k == "WHERETOKEN_HOSTED_URL" {
					return "https://changed.invalid"
				}
				return ""
			}
			a.HTTPDo = func(*http.Request) (*http.Response, error) {
				t.Fatal("sent data to a different service")
				return nil, io.EOF
			}
			a.Run()
		})
	}
}

func TestHostedRedirectDoesNotReplayRequest(t *testing.T) {
	var leaked atomic.Bool
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer dst.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dst.URL, 307) }))
	defer src.Close()
	a, _, _ := testApp(nil)
	for _, do := range []func(*http.Request) (*http.Response, error){a.doHTTP, a.refreshDo} {
		req, _ := http.NewRequest(http.MethodPut, src.URL, strings.NewReader("private-usage"))
		req.Header.Set("Authorization", "Bearer fake-test-token")
		resp, _ := do(req)
		if resp != nil {
			resp.Body.Close()
		}
		if leaked.Load() {
			t.Fatal("followed hosted redirect")
		}
	}
}

func TestLateApprovalCannotReplaceMoreRecentLogin(t *testing.T) {
	a, _, _ := testApp([]string{"login", "--no-sync"})
	a.Home = testhome.New(t.TempDir())
	cs := &memCreds{m: priorPairing()}
	a.Creds = cs
	a.Sleep = func(time.Duration) {}
	a.OpenURL = func(string) error { return nil }
	winner := priorPairing()
	winner[credstore.KeyDeviceToken] = "already-committed"
	a.HTTPDo = func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/start") {
			return jsonRes(200, map[string]string{"display_code": "A", "device_secret": "local", "verification_url": "https://example.test/"})
		}
		cs.m = maps.Clone(winner)
		return jsonRes(200, map[string]string{"status": "approved", "device_token": "stale", "user_login": "other", "device_id": "device", "source_hmac_key": winner[credstore.KeyHMAC]})
	}
	if a.Run() != ExitFail || !maps.Equal(cs.m, winner) {
		t.Fatal("late approval overwrote a newer pairing")
	}
}

func TestCustomServiceRequiresMatchingBinding(t *testing.T) {
	for _, base := range []string{"http://outside.invalid", "https://name@example.test", "https://example.test/?q=1", "https://example.test/#fragment"} {
		if validHostedBase(base) {
			t.Fatal("unsafe endpoint")
		}
	}
	for _, base := range []string{"https://example.test", "https://example.test/custom", "http://127.0.0.1:5323", "http://[::1]:5323"} {
		pair := credstore.Pairing{Service: serviceID(base)}
		if checkPairingService(pair, base) != nil || checkPairingService(pair, HostedWebURL) == nil {
			t.Fatal("service binding mismatch")
		}
	}
}

func TestOpportunisticScanSkipsBusyPairing(t *testing.T) {
	home := testhome.New(t.TempDir())
	a, out, _ := testApp([]string{"scan"})
	a.Home = home
	a.Creds = &memCreds{m: priorPairing()}
	a.HTTPDo = func(*http.Request) (*http.Response, error) { t.Fatal("sync ran on busy pairing"); return nil, io.EOF }
	path := filepath.Join(filepath.Dir(community.ConfigPath(home)), "hosted", "pairing.lock")
	unlock, err := proclock.Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(3*time.Second, unlock)
	defer func() {
		if timer.Stop() {
			unlock()
		}
	}()
	started := time.Now()
	if a.Run() != ExitOK || out.Len() == 0 || time.Since(started) > time.Second {
		t.Fatal("optional upload blocked the local scan")
	}
}
