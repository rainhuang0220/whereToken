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
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestReconcileChecksLiveCodexRevisionBeforeUpload(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		t.Setenv("WHERETOKEN_LEDGER", "")
		home := testhome.New(t.TempDir())
		path, err := ledger.PathFor(home)
		if err != nil {
			t.Fatal(err)
		}
		lg, err := ledger.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer lg.Close()
		rows := make([]event.UsageEvent, 3)
		for i, n := range []int64{100, 20, 20} {
			rows[i] = event.UsageEvent{Source: "codex", Vendor: "openai", Model: "gpt", SessionID: "private-fixture", RequestID: []string{"1", "2", "3"}[i], Miss: n, Timestamp: time.Unix(int64(100+i), 0), Quality: event.QualityAuthoritative, Derivation: event.DeriveDerived}
		}
		if withdraw {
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
			t.Fatalf("no active revision %v", err)
		}
		app, out, errs := testApp([]string{"sync", "reconcile", "--dry-run"})
		app.Home, app.Loc = home, time.UTC
		app.Creds = &memCreds{m: priorPairing()}
		app.Scan = func(adapter.Home) scan.Result { return scan.Result{Events: rows[:2]} }
		id := ""
		calls := 0
		app.HTTPDo = func(r *http.Request) (*http.Response, error) {
			calls++
			raw, err := io.ReadAll(r.Body)
			if err != nil || bytes.Contains(raw, []byte("private-fixture")) || bytes.Contains(raw, []byte(items[0].ID)) {
				t.Fatal("sensitive proof fields sent")
			}
			var req syncagg.ReconcileRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				t.Fatal(err)
			}
			fresh := req.Batch.DailyModelUsage[0]
			old := fresh
			old.Revision, old.Miss, old.Requests = 1, 140, 3
			next := []syncagg.DailyModel{fresh}
			if withdraw {
				old.Date, old.Miss, old.Requests = "1970-01-02", 20, 1
				next = nil
				if len(req.Withdraw) != 1 {
					t.Fatal("missing explicit absent key")
				}
			}
			change := syncagg.ReconcileChange{Date: old.Date, Tool: old.Tool, Before: []syncagg.DailyModel{old}, After: next, Reason: "insufficient_evidence"}
			res := syncagg.ReconcileResult{Status: "blocked", BatchHash: req.ReviewHash(), Changes: []syncagg.ReconcileChange{change}}
			if calls == 1 {
				if len(req.Codex) > 0 || len(req.Batch.CodexReceipts) != 1 {
					t.Fatal("first preview sent unnecessary proof")
				}
				return jsonRes(200, res)
			}
			if len(req.Codex) != 1 {
				t.Fatal("missing current proof")
			}
			res.Changes[0].Reason = "codex_ledger_correction"
			res.Changes[0].Codex = req.Codex
			res.Status = "ready"
			id = res.ExpectedID(req.Batch.DeviceID)
			res.PlanID = id
			if req.Action == "apply" {
				res.Status = "applied"
			}
			return jsonRes(200, res)
		}
		if app.Run() != ExitOK || calls != 2 || id == "" || withdraw && !strings.Contains(out.String(), "withdraw fully duplicated row") {
			t.Fatalf("preview: %s %s", errs, out)
		}
		raw, err := os.ReadFile(reviewPath(home, id))
		if err != nil || bytes.Contains(raw, []byte(items[0].ID)) {
			t.Fatal("unsafe review file")
		}
		app.Args = []string{"sync", "reconcile", "--apply", id}
		if app.Run() != ExitOK || calls != 3 {
			t.Fatalf("valid apply: %s", errs)
		}
		if ok, err := lg.UndoMixedCorrection(items[0].ID); err != nil || !ok {
			t.Fatal(err)
		}
		if app.Run() != ExitFail || calls != 3 {
			t.Fatal("reverted proof uploaded")
		}
	}
}
