package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func autoFixture(t *testing.T) (*App, credstore.Pairing) {
	t.Helper()
	t.Setenv("WHERETOKEN_LEDGER", "")
	t.Setenv("WHERETOKEN_INDEX", "")
	a, _, _ := fakeAutoScheduler(t, "darwin")
	a.Scan = func(adapter.Home) scan.Result { t.Fatal("read providers"); return scan.Result{} }
	a.Creds = &memCreds{m: priorPairing()}
	pair, err := a.syncCreds(a.Home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.usageBinding(a.Home, pair, a.hostedBase()); err != nil {
		t.Fatal(err)
	}
	ix, err := index.Open(index.PathFor(a.Home))
	if err != nil {
		t.Fatal(err)
	}
	ix.Close()
	p, _ := ledger.PathFor(a.Home)
	lg, err := ledger.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	if err = lg.CommitUsage([]event.UsageEvent{{Source: "claude", SessionID: "secret-id", RequestID: "secret-request", Model: "private-model", Vendor: "v", Timestamp: a.Now(), Miss: 5678901234, Output: 2, Quality: event.QualityAuthoritative, Derivation: event.DeriveRaw}}); err != nil {
		t.Fatal(err)
	}
	return a, pair
}
func TestPrivateAutoDelta(t *testing.T) {
	a, pair := autoFixture(t)
	var reads, writes int
	inv := syncagg.Inventory{Sources: []syncagg.SourceDigest{}}
	a.HTTPDo = func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer prior-token" || !syncagg.ValidReviewID(r.Header.Get("X-WhereToken-Usage-Source")) || bytes.Contains(raw, []byte("secret-")) || bytes.Contains(raw, []byte("prior-token")) {
			t.Fatal("unbound or leaked request")
		}
		switch r.URL.Path {
		case "/api/v1/sync/inventory":
			reads++
			if bytes.Contains(raw, []byte("private-model")) {
				t.Fatal("inventory contained model data")
			}
		case "/api/v1/sync/advance":
			writes++
			var v syncagg.AdvanceRequest
			if json.Unmarshal(raw, &v) != nil || v.Version != syncagg.EmptyVersion || len(v.Batch.DailyModelUsage) != 1 || v.Batch.DailyModelUsage[0].Miss != 5678901234 || v.Batch.Validate() != nil {
				t.Fatal("bad delta")
			}
			row := v.Batch.DailyModelUsage[0]
			inv.Sources = []syncagg.SourceDigest{{Tool: row.Tool, Scope: row.SourceScope, SourceKeyHash: row.SourceKeyHash, Version: strings.Repeat("b", 64), Days: []syncagg.DayDigest{{Date: row.Date, Hash: syncagg.DayHash(v.Batch.DailyModelUsage)}}}}
		default:
			t.Fatal("public or unexpected call", r.URL.Path)
		}
		response, _ := json.Marshal(inv)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(response))}, nil
	}
	a.Args = []string{"sync", "auto", "tick"}
	if a.Run() != 0 || reads != 0 {
		t.Fatal("legacy user opted in silently")
	}
	if err := a.enableAutoSync(a.Home, pair); err != nil {
		t.Fatal(err)
	}
	if a.Run() != 0 || reads != 2 || writes != 1 {
		t.Fatal("missing post-write confirmation", reads, writes, a.Stderr)
	}
	if a.Run() != 0 || reads != 2 || writes != 1 {
		t.Fatal("unchanged wake did work", reads, writes)
	}
	now := a.Now()
	a.Now = func() time.Time { return now.Add(6 * time.Hour) }
	if a.Run() != 0 || reads != 3 || writes != 1 {
		t.Fatal("periodic remote verification wrong", reads, writes)
	}
	a.Creds.(*memCreds).m[credstore.KeyDeviceToken] = "changed"
	a.Now = func() time.Time { return now.Add(12 * time.Hour) }
	a.Run()
	if reads != 3 || writes != 1 {
		t.Fatal("authorization followed rotated credential")
	}
	if err := a.disableAutoSync(a.Home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(autoFile(a.Home, "grant")); !os.IsNotExist(err) {
		t.Fatal("consent still present")
	}
}
