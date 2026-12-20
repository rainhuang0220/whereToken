package cli

import (
	"encoding/json"
	"net/http"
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

func TestPrivateCursorSyncRequiresMatchingLedgerAndConsent(t *testing.T) {
	app, out, errs := testApp([]string{"cursor", "sync", "--dry-run"})
	app.Loc = time.FixedZone("test-east", 8*3600)
	app.Home = testhome.New(t.TempDir())
	app.Creds = &memCreds{m: priorPairing()}
	app.Scan = func(adapter.Home) scan.Result { t.Fatal("scanned unrelated providers"); return scan.Result{} }
	path, err := ledger.PathFor(app.Home)
	if err != nil {
		t.Fatal(err)
	}
	lg, err := ledger.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 2, 18, 0, 0, 0, 0, time.UTC)
	r := event.UsageEvent{Source: "cursor", Derivation: event.DeriveProviderAPI, SkipRequest: true, Timestamp: now.Add(-time.Hour), Miss: 43, Model: "v"}
	if err = lg.SaveObservation("cursor", "api", "complete", now, []event.UsageEvent{r}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	var plan syncagg.ReconcileResult
	app.HTTPDo = func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path != "/api/v1/sync/reconcile" {
			t.Fatal("unexpected public or provider request")
		}
		var in syncagg.ReconcileRequest
		if json.NewDecoder(req.Body).Decode(&in) != nil || in.CursorSource() == "" || len(in.Batch.DailyModelUsage) != 1 {
			t.Fatal("wrong source")
		}
		if in.Action == "plan" {
			prior := in.Batch.DailyModelUsage[0]
			if prior.Date != "2026-02-18" || prior.Miss != 43 {
				t.Fatalf("wrong day %s", prior.Date)
			}
			prior.Date = "2025-07-01"
			prior.Revision = 1
			prior.Miss = 20
			plan = syncagg.ReconcileResult{Status: "ready", BatchHash: in.ReviewHash(), Changes: []syncagg.ReconcileChange{{Tool: "cursor", Date: prior.Date, Reason: "cursor_prefix", Before: []syncagg.DailyModel{prior}, After: []syncagg.DailyModel{prior}}}}
			plan.PlanID = plan.ExpectedID(in.Batch.DeviceID)
		} else if in.Action == "apply" && plan.PlanID != "" && in.PlanID == plan.PlanID {
			plan.Status = "applied"
		} else {
			t.Fatal("unexpected scope")
		}
		return jsonRes(200, plan)
	}
	if app.Run() != ExitFail || calls != 0 {
		t.Fatalf("unconfirmed sync: %s %s", out, errs)
	}
	if err = lg.CommitCursorLink(ledger.CursorLink{Decision: "confirmed", Subject: "private-test-account", At: now}); err != nil {
		t.Fatal(err)
	}
	lg.Close()
	if app.Run() != ExitOK || calls != 1 || !strings.Contains(out.String(), plan.PlanID) || strings.Contains(out.String(), "private-test-account") {
		t.Fatalf("preview: %s %s", out, errs)
	}
	app.Args = []string{"sync", "reconcile", "--apply", plan.PlanID}
	if app.Run() != ExitFail || calls != 1 {
		t.Fatal("ordinary review bypassed local verification")
	}
	app.Args = []string{"cursor", "sync", "--apply", plan.PlanID}
	if app.Run() != ExitOK || calls != 2 {
		t.Fatalf("apply: %s %s", out, errs)
	}
	if app.Run() != ExitFail || calls != 2 {
		t.Fatal("applied a plan after local changes")
	}
	lg, err = ledger.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	_, events, err := confirmedCursorRows(lg)
	if err != nil || len(events) != 2 || events[0].Miss != 20 || events[1].Miss != 43 {
		t.Fatal("prefix not preserved", err)
	}
}

func TestCursorSyncIsExplicit(t *testing.T) {
	for _, args := range []string{"cursor sync", "cursor sync --apply bad", "cursor sync --undo " + strings.Repeat("f", 64), "cursor sync --dry-run --apply " + strings.Repeat("d", 64)} {
		if _, err := Parse(strings.Fields(args)); err == nil {
			t.Fatal(args)
		}
	}
}
