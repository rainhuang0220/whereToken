package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func repairFixture(t *testing.T) (*App, credstore.Pairing, *ledger.Ledger) {
	t.Helper()
	t.Setenv("WHERETOKEN_LEDGER", "")
	a, out, errs := testApp(nil)
	a.Home = testhome.New(t.TempDir())
	a.Loc = time.UTC
	a.Creds = &memCreds{m: priorPairing()}
	a.HTTPDo = func(*http.Request) (*http.Response, error) { t.Fatal("unexpected request"); return nil, nil }
	pair, err := a.syncCreds(a.Home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.usageBinding(a.Home, pair, a.hostedBase()); err != nil {
		t.Fatal(err)
	}
	path, err := ledger.PathFor(a.Home)
	if err != nil {
		t.Fatal(err)
	}
	lg, err := ledger.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		lg.Close()
		if out.Len()+errs.Len() != 0 {
			t.Fatal("background review produced terminal output")
		}
	})
	return a, pair, lg
}

func readPrivatePlan(t *testing.T, r *http.Request, sensitive ...string) syncagg.ReconcileRequest {
	t.Helper()
	if r.Method != "POST" || r.URL.Path != "/api/v1/sync/reconcile" || !syncagg.ValidReviewID(r.Header.Get("X-WhereToken-Usage-Source")) || r.Header.Get("Authorization") != "Bearer prior-token" {
		t.Fatal("unbound or public request")
	}
	raw, err := io.ReadAll(r.Body)
	var req syncagg.ReconcileRequest
	if err != nil || json.Unmarshal(raw, &req) != nil {
		t.Fatal("invalid review")
	}
	for _, s := range append(sensitive, "private-fixture", "prior-token", "private-account") {
		if bytes.Contains(raw, []byte(s)) {
			t.Fatal("sensitive data in private review")
		}
	}
	return req
}

func repairReply(t *testing.T, in syncagg.ReconcileRequest, c ...syncagg.ReconcileChange) (*http.Response, error) {
	t.Helper()
	res := syncagg.ReconcileResult{Status: "ready", BatchHash: in.ReviewHash(), Changes: c}
	res.PlanID = res.ExpectedID(in.Batch.DeviceID)
	if in.Action == "apply" {
		if in.PlanID != res.PlanID {
			t.Fatal("applied a different plan")
		}
		res.Status = "applied"
	}
	return jsonRes(200, res)
}

func TestPrivateRepairRequiresLosslessModelVectorsAndCurrentAuthorization(t *testing.T) {
	for _, kind := range []string{"rename", "redistributed", "same-total-different-turns", "new-scan", "new-pair", "busy", "bad-input"} {
		t.Run(kind, func(t *testing.T) {
			a, pair, _ := repairFixture(t)
			events := []event.UsageEvent{
				{Timestamp: a.Now(), Source: "claude", Model: "now", Vendor: "anthropic", RequestID: "private-fixture", Miss: 70, Output: 30},
				{Timestamp: a.Now(), Source: "claude", Model: "second", Vendor: "anthropic", RequestID: "private-fixture-2", Miss: 80, Output: 20},
			}
			b, err := a.syncBatch(Flags{}, scan.Result{Events: events}, pair)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "bad-input" {
				b.DailyModelUsage[1].Tool = "other"
			}
			if kind == "busy" {
				release, ok, err := proclock.TryLock(a.scanLockPath(a.Home))
				if err != nil || !ok {
					t.Fatal(err)
				}
				defer release()
			}
			calls := 0
			a.HTTPDo = func(r *http.Request) (*http.Response, error) {
				calls++
				in := readPrivatePlan(t, r)
				rows := in.Batch.DailyModelUsage
				old := slices.Clone(rows)
				for i := range old {
					old[i].Model += "old"
					old[i].Revision--
				}
				switch kind {
				case "redistributed":
					old[0].Miss++
					old[1].Miss--
				case "same-total-different-turns":
					old[0].UserTurns = 1
				case "new-pair":
					a.Creds.(*memCreds).m[credstore.KeyDeviceToken] = "replacement"
				}
				return repairReply(t, in, syncagg.ReconcileChange{Tool: "claude", Date: old[0].Date, Reason: "model_rekey", Before: old, After: rows})
			}
			if kind == "same-total-different-turns" {
				for i := range b.DailyModelUsage {
					b.DailyModelUsage[i].UserTurns = 2
				}
			}
			id, err := a.repairPrivateSource(a.Home, pair, b, syncagg.EmptyVersion, func() bool { return kind != "new-scan" || calls == 0 })
			if kind == "rename" {
				if err != nil || !validPlanID(id) || calls != 2 {
					t.Fatalf("rename %v calls=%d", err, calls)
				}
				if _, err := os.Stat(reviewPath(a.Home, id)); !os.IsNotExist(err) {
					t.Fatal("persisted automatic review")
				}
				return
			}
			expected := 1
			if kind == "busy" || kind == "bad-input" {
				expected = 0
			}
			if err == nil || id != "" || calls != expected {
				t.Fatalf("unsafe repair %v calls=%d", err, calls)
			}
		})
	}
}

func TestPrivateRepairCursorConfirmsPrefixAndPushBeforeImport(t *testing.T) {
	for _, kind := range []string{"prefix-and-push", "unconfirmed", "partial", "new-pair", "new-scan", "bad-prefix", "conflict"} {
		t.Run(kind, func(t *testing.T) {
			a, pair, lg := repairFixture(t)
			now := a.Now()
			rows := []event.UsageEvent{
				{Source: "cursor", Model: "gpt-5", Vendor: "openai", Derivation: event.DeriveProviderAPI, Timestamp: now.AddDate(0, 0, -2), Miss: 50, SkipRequest: true},
				{Source: "cursor", Model: "gpt-5", Vendor: "openai", Derivation: event.DeriveProviderAPI, Timestamp: now.AddDate(0, 0, -1), Miss: 90, SkipRequest: true},
			}
			if err := lg.SaveObservation("cursor", "api", "complete", now, rows); err != nil {
				t.Fatal(err)
			}
			if kind != "unconfirmed" {
				if err := lg.CommitCursorLink(ledger.CursorLink{Decision: "confirmed", Subject: "private-account", At: now}); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "partial" {
				rows = rows[1:]
			}
			key, _ := base64.RawURLEncoding.DecodeString(pair.HMAC)
			b, err := syncagg.Build(syncagg.BuildInput{DeviceID: pair.DeviceID, Loc: a.Loc, Timezone: a.Loc.String(), UserHashKey: key, AccountStableID: map[string]string{"cursor": "private-account"}, GeneratedAt: now, Revision: now.Unix(), IdempotencyKey: "cursor-test", Events: rows})
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			a.HTTPDo = func(r *http.Request) (*http.Response, error) {
				calls++
				in := readPrivatePlan(t, r)
				if in.CursorSource() == "" || len(in.Batch.DailyModelUsage) != 2 {
					t.Fatal("unconfirmed history sent")
				}
				older := in.Batch.DailyModelUsage[0]
				older.Date = "2025-01-01"
				older.Revision = 1
				older.Miss = 20
				if kind == "bad-prefix" {
					older.Model = "../bad-label"
				}
				if kind == "new-pair" && in.Action == "apply" {
					a.Creds.(*memCreds).m[credstore.KeyDeviceToken] = "replacement"
				}
				if kind == "conflict" && in.Action == "apply" {
					return jsonRes(409, nil)
				}
				return repairReply(t, in,
					syncagg.ReconcileChange{Date: older.Date, Tool: "cursor", Reason: "cursor_prefix", Before: []syncagg.DailyModel{older}, After: []syncagg.DailyModel{older}},
					syncagg.ReconcileChange{Date: in.Batch.DailyModelUsage[1].Date, Tool: "cursor", Reason: "cursor_push", After: in.Batch.DailyModelUsage[1:]})
			}
			id, err := a.repairPrivateSource(a.Home, pair, b, syncagg.EmptyVersion, func() bool { return kind != "new-scan" || calls < 2 })
			want := 2
			switch kind {
			case "partial", "unconfirmed":
				want = 0
			case "bad-prefix":
				want = 1
			}
			if calls != want || (err == nil) != (kind == "prefix-and-push") || validPlanID(id) != (kind == "prefix-and-push" || kind == "new-pair" || kind == "new-scan") {
				t.Fatalf("unexpected outcome calls=%d receipt=%t err=%v", calls, id != "", err)
			}
			got, ok, err := lg.ChainedRetainedEvents("cursor")
			if err != nil || !ok {
				t.Fatal(err)
			}
			if kind == "prefix-and-push" {
				if len(got) != 3 || got[0].Miss != 20 || got[1].Miss != 50 || got[2].Miss != 90 {
					t.Fatal("incorrect restored history")
				}
				if _, err := a.repairPrivateSource(a.Home, pair, b, syncagg.EmptyVersion, func() bool { return true }); err == nil || calls != 2 {
					t.Fatal("accepted replay against a different ledger")
				}
			} else if len(got) != 2 {
				t.Fatal("imported without current authorization")
			}
		})
	}
}

func TestPrivateRepairCodexRequiresActiveDeidentifiedWitness(t *testing.T) {
	for _, kind := range []string{"exact", "withdraw", "unknown-remainder", "reverted"} {
		t.Run(kind, func(t *testing.T) {
			a, pair, lg := repairFixture(t)
			rows := make([]event.UsageEvent, 3)
			for i, n := range []int64{100, 20, 20} {
				rows[i] = event.UsageEvent{Source: "codex", Vendor: "openai", Model: "gpt", SessionID: "private-fixture", RequestID: []string{"1", "2", "3"}[i], Miss: n, Timestamp: time.Unix(int64(100+i), 0), Quality: event.QualityAuthoritative, Derivation: event.DeriveDerived}
			}
			if kind == "withdraw" {
				rows[2].Timestamp = rows[2].Timestamp.Add(24 * time.Hour)
			}
			if err := lg.CommitUsage(rows); err != nil {
				t.Fatal(err)
			}
			for i := range rows {
				rows[i].Codex = &event.CodexProof{Format: event.CodexFormat, First: i == 0, Standalone: i == 1, Total: event.CodexCounts{InputTokens: []int64{100, 0, 120}[i]}, Delta: event.CodexCounts{InputTokens: rows[i].Miss}}
			}
			rows[2].Miss, rows[2].SkipRequest, rows[2].Derivation, rows[2].Codex.Mixed = 0, true, event.CodexReplay, 1
			if err := lg.ReconcileCodex(rows, true); err != nil {
				t.Fatal(err)
			}
			items, err := lg.ActiveCodexCorrections(time.UTC)
			if err != nil || len(items) != 1 {
				t.Fatal("missing proof", err)
			}
			b, err := a.syncBatch(Flags{}, scan.Result{Events: rows[:2]}, pair)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			a.HTTPDo = func(r *http.Request) (*http.Response, error) {
				calls++
				in := readPrivatePlan(t, r, items[0].ID)
				next := in.Batch.DailyModelUsage
				old := next[0]
				old.Miss, old.Requests, old.Revision = 140, 3, 1
				switch kind {
				case "withdraw":
					old.Date, old.Miss, old.Requests = "1970-01-02", 20, 1
					next = nil
					if len(in.Withdraw) != 1 {
						t.Fatal("missing explicit withdrawal")
					}
				case "unknown-remainder":
					old.Miss++
				case "reverted":
					if calls == 2 {
						if ok, err := lg.UndoMixedCorrection(items[0].ID); err != nil || !ok {
							t.Fatal(err)
						}
					}
				}
				c := syncagg.ReconcileChange{Tool: "codex", Date: old.Date, Reason: "insufficient_evidence", Before: []syncagg.DailyModel{old}, After: next}
				if calls == 1 {
					if len(in.Codex) != 0 || len(in.Batch.CodexReceipts) != 1 {
						t.Fatal("disclosed witness before conflict")
					}
					return jsonRes(200, syncagg.ReconcileResult{Status: "blocked", BatchHash: in.ReviewHash(), Changes: []syncagg.ReconcileChange{c}})
				}
				if len(in.Codex) != 1 {
					t.Fatal("missing bound proof")
				}
				c.Codex, c.Reason = in.Codex, "codex_ledger_correction"
				return repairReply(t, in, c)
			}
			id, err := a.repairPrivateSource(a.Home, pair, b, syncagg.EmptyVersion, func() bool { return true })
			want := map[string]int{"exact": 3, "withdraw": 3, "unknown-remainder": 1, "reverted": 2}[kind]
			if calls != want || validPlanID(id) != (want == 3) || (err == nil) != (want == 3) {
				t.Fatalf("unexpected result calls=%d receipt=%t err=%v", calls, id != "", err)
			}
		})
	}
}
