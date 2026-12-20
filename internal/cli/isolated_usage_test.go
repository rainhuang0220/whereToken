package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestIsolatedUsageStaysLocal(t *testing.T) {
	var rankCalls atomic.Int64
	rank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		rankCalls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer rank.Close()

	for _, source := range []string{"--home", "WHERETOKEN_HOME", "WHERETOKEN_LEDGER", "WHERETOKEN_NO_LEDGER", "WHERETOKEN_INDEX", "WHERETOKEN_EXTRA_ROOTS"} {
		for _, cmd := range []string{"scan", "--json", "rebuild"} {
			t.Run(source+"/"+cmd, func(t *testing.T) {
				dir := t.TempDir()
				args := []string{cmd, "--quiet"}
				if source == "--home" {
					args = append(args, "--home", dir)
				}
				app, out, _ := testApp(args)
				app.Home = testhome.New(dir)
				pair := &trackedPairing{memCreds: memCreds{m: priorPairing()}}
				app.Creds = pair
				scans, calls := 0, 0
				rankCalls.Store(0)
				app.Scan = func(adapter.Home) scan.Result { scans++; return fixtureResult() }
				app.HTTPDo = func(*http.Request) (*http.Response, error) { calls++; return jsonRes(200, nil) }
				app.LookupEnv = func(k string) string {
					if k == "WHERETOKEN_COMMUNITY_URL" {
						return rank.URL
					}
					if k == source {
						if k == "WHERETOKEN_NO_LEDGER" {
							return "1"
						}
						return dir
					}
					return ""
				}
				if code := app.Run(); code != ExitOK || scans != 1 || out.Len() == 0 || (cmd != "rebuild" && !json.Valid(out.Bytes())) {
					t.Fatalf("local output missing: exit=%d scans=%d", code, scans)
				}
				if pair.reads != 0 || calls != 0 || rankCalls.Load() != 0 {
					t.Fatalf("pairing reads=%d hosted calls=%d community calls=%d", pair.reads, calls, rankCalls.Load())
				}
			})
		}
	}
}

func TestInjectedDataDoesNotUseMachinePairing(t *testing.T) {
	app, _, _ := testApp(nil)
	app.Creds = nil
	if !app.alternateUsage(Flags{}) {
		t.Fatal("injected scan allowed ambient pairing")
	}
	app.Scan = nil
	app.Home = testhome.New(t.TempDir())
	if !app.alternateUsage(Flags{}) {
		t.Fatal("injected home allowed ambient pairing")
	}
}

func TestOnlyExplicitSyncUploads(t *testing.T) {
	for _, cmd := range []string{"scan", "sync", "sync reconcile --dry-run"} {
		t.Run(cmd, func(t *testing.T) {
			dir := t.TempDir()
			args := strings.Fields(cmd)
			if cmd != "scan" {
				args = append([]string{"--home", dir}, args...)
			}
			app, _, _ := testApp(args)
			app.Home = testhome.New(dir)
			app.Creds = &memCreds{m: priorPairing()}
			var calls []string
			app.HTTPDo = func(req *http.Request) (*http.Response, error) {
				if (req.Header.Get("X-WhereToken-Sync") == "manual") != (cmd == "sync" && req.URL.Path == "/api/v1/sync/batch") {
					t.Fatal("incorrect manual resume marker")
				}
				calls = append(calls, req.URL.Path)
				if req.URL.Path == "/api/v1/sync/reconcile" {
					var in syncagg.ReconcileRequest
					if err := json.NewDecoder(req.Body).Decode(&in); err != nil || in.Action != "plan" {
						t.Fatal("expected a review plan")
					}
					return jsonRes(200, syncagg.ReconcileResult{Status: "unchanged", BatchHash: in.ReviewHash(), Changes: []syncagg.ReconcileChange{}})
				}
				return jsonRes(200, map[string]any{"ok": true, "readme": "coalesced"})
			}
			want := "/api/v1/sync/batch,/api/v1/sync/public-profile"
			if cmd == "scan" {
				want = ""
			}
			if strings.Contains(cmd, "reconcile") {
				want = "/api/v1/sync/reconcile"
			}
			if code := app.Run(); code != ExitOK || strings.Join(calls, ",") != want {
				t.Fatalf("exit=%d endpoints=%v", code, calls)
			}
		})
	}
}

func TestServeDoesNotStartImplicitUploads(t *testing.T) {
	for _, isolated := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			args := []string{"serve"}
			if isolated {
				args = append(args, "--home", dir)
			}
			app, _, _ := testApp(args)
			app.Home = testhome.New(dir)
			// The old 15-minute timer must never access a pairing.
			pair := &trackedPairing{}
			app.Creds = pair
			served := false
			app.Serve = func(_ string, _ adapter.Home, offline bool) error {
				served = true
				if offline {
					t.Fatal("fixture isolation changed scanner connectivity")
				}
				time.Sleep(16 * time.Minute)
				synctest.Wait()
				return nil
			}
			if code := app.Run(); code != ExitOK || !served || pair.reads != 0 {
				t.Fatalf("isolated=%v served=%v exit=%d reads=%d", isolated, served, code, pair.reads)
			}
		})
	}
}
