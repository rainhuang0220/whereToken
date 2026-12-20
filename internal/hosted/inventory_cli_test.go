package hosted

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/cli"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

// Exercise the production CLI and HTTP handlers with a local SQLite ledger,
// an isolated MySQL account, in-memory credentials and a simulated scheduler.
// No source discovery, network access or operating-system registration.
func TestPrivateInventoryClientRoundTrip(t *testing.T) {
	t.Setenv("WHERETOKEN_LEDGER", "")
	t.Setenv("WHERETOKEN_INDEX", "")
	root := t.TempDir()
	home := testhome.New(root)
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	f := reconciliationDevice(t, User{})
	ix, err := index.Open(index.PathFor(home))
	if err != nil {
		t.Fatal(err)
	}
	ix.Close()
	path, err := ledger.PathFor(home)
	if err != nil {
		t.Fatal(err)
	}
	lg, err := ledger.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const base = "http://localhost"
	service := fmt.Sprintf("%x", sha256.Sum256([]byte(base)))
	nonce, err := lg.EnsureHostedSourceNonce()
	if err != nil {
		t.Fatal(err)
	}
	f.binding, err = syncagg.SourceKeyHash(f.user.SourceHMACKey, "ledger", syncagg.ScopeDeviceLocal, service+"/"+nonce)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.st.bindSource(t.Context(), f.dev, f.binding, ""); err != nil {
		t.Fatal(err)
	}

	const gap = int64(5_401_234_567)
	if err = lg.CommitUsage([]event.UsageEvent{{Source: "claude", RequestID: "private-id", SessionID: "private-session", Model: "test", Vendor: "anthropic", Miss: 27, Timestamp: now, Quality: event.QualityAuthoritative, Derivation: event.DeriveRaw}}); err != nil {
		t.Fatal(err)
	}
	events := []event.UsageEvent{
		{Source: "cursor", Vendor: "openai", Model: "gpt-5", Derivation: event.DeriveProviderAPI, Timestamp: now.AddDate(0, 0, -2), Miss: 50, SkipRequest: true},
		{Source: "cursor", Vendor: "openai", Model: "gpt-5", Derivation: event.DeriveProviderAPI, Timestamp: now.AddDate(0, 0, -1), Miss: gap, SkipRequest: true},
	}
	if err = lg.SaveObservation("cursor", "api", "complete", now, events); err != nil {
		t.Fatal(err)
	}
	if err = lg.CommitCursorLink(ledger.CursorLink{Decision: "confirmed", Subject: "fake-subject", At: now}); err != nil {
		t.Fatal(err)
	}
	lg.Close()
	overlap := f.row("cursor", "gpt-5", 50, 1, syncagg.ScopeAccountGlobal)
	overlap.Derivation = event.DeriveProviderAPI
	prefix := overlap
	prefix.Date = "2026-10-01"
	prefix.Miss = 20
	f.send("PUT", "batch", f.batch(prefix, overlap), 200)

	var stdout, stderr bytes.Buffer
	var reads, advances, reviews int
	app := cli.App{
		Home: home, Loc: time.UTC, Stdout: &stdout, Stderr: &stderr, Version: "test",
		Creds: testCredentials{
			credstore.KeyDeviceID:    f.dev.PublicID,
			credstore.KeyDeviceToken: f.token,
			credstore.KeyHMAC:        base64.RawURLEncoding.EncodeToString(f.user.SourceHMACKey),
			credstore.KeyService:     service,
			credstore.KeyLogin:       "test",
		},
		Now: func() time.Time { return now },
		LookupEnv: func(k string) string {
			if k == "WHERETOKEN_HOSTED_URL" {
				return base
			}
			return ""
		},
		GOOS:     "darwin",
		UserHome: func() (string, error) { return root, nil },
		Uid:      func() int { return 505 }, Euid: func() int { return 505 },
		Executable: func() (string, error) { return filepath.Join(root, "wheretoken"), nil },
		RunCmd:     func(string, ...string) error { return nil },
		Scan:       func(adapter.Home) scan.Result { t.Fatal("private sync scanned a provider"); return scan.Result{} },
		HTTPDo: func(r *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(r.Body)
			if err != nil || bytes.Contains(body, []byte("private-")) || bytes.Contains(body, []byte("fake-subject")) || bytes.Contains(body, []byte(nonce)) {
				t.Fatal("unsafe private request")
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			switch r.URL.Path {
			case "/api/v1/sync/inventory":
				reads++
			case "/api/v1/sync/advance":
				advances++
			case "/api/v1/sync/reconcile":
				reviews++
				var req syncagg.ReconcileRequest
				if json.Unmarshal(body, &req) != nil || !req.CursorHistory || !syncagg.ValidReviewID(req.InventoryVersion) {
					t.Fatal("unbound repair")
				}
			default:
				t.Fatal("unexpected route", r.URL.Path)
			}
			w := httptest.NewRecorder()
			f.h.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Fatalf("%s returned HTTP %d", r.URL.Path, w.Code)
			}
			return w.Result(), nil
		},
	}
	run := func(action string) {
		t.Helper()
		app.Args = []string{"sync", "auto", action}
		if code := app.Run(); code != 0 {
			t.Fatalf("%s exit %d: %s", action, code, stderr.String())
		}
	}
	run("on")
	run("tick")
	if reads != 2 || advances != 1 || reviews != 2 {
		t.Fatalf("reads %d advances %d reviews %d", reads, advances, reviews)
	}
	now = now.Add(2 * time.Hour)
	run("tick")
	if reads != 3 || advances != 1 || reviews != 2 {
		t.Fatalf("second tick replayed work: %d %d %d", reads, advances, reviews)
	}
	total, err := f.st.SumUsage(t.Context(), f.user.ID, "2026-10-01", "2026-11-04")
	if err != nil || total["claude"] != 27 || total["cursor"] != gap+70 {
		t.Fatal("wrong cloud totals", total, err)
	}
	lg, err = ledger.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	retained, ok, err := lg.ChainedRetainedEvents("cursor")
	if err != nil || !ok || len(retained) != 3 || retained[0].Miss != 20 || retained[1].Miss != 50 || retained[2].Miss != gap {
		t.Fatal("incorrect prefix or duplicated observation", len(retained), err)
	}
	run("off")
}
