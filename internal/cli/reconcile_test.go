package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/community"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestReviewAndReplayExactBatch(t *testing.T) {
	var id string
	var result syncagg.ReconcileResult
	app, out, errs := testApp([]string{"sync", "reconcile", "--dry-run"})
	home := testhome.New(t.TempDir())
	app.Home = home
	cs := &memCreds{m: priorPairing()}
	app.Creds = cs
	scans, calls := 0, 0
	app.Scan = func(adapter.Home) scan.Result { scans++; return fixtureResult() }
	var reviewed []byte
	app.HTTPDo = func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "POST" || req.URL.Path != "/api/v1/sync/reconcile" || req.Header.Get("Authorization") != "Bearer prior-token" {
			t.Fatal("unreviewed request")
		}
		raw, _ := io.ReadAll(req.Body)
		var request syncagg.ReconcileRequest
		if json.Unmarshal(raw, &request) != nil {
			t.Fatal("request encoding")
		}
		batch, _ := json.Marshal(request.Batch)
		switch request.Action {
		case "plan":
			if request.PlanID != "" || request.Batch.DeviceID != "prior-id" || len(request.Batch.DailyModelUsage) == 0 {
				t.Fatal("empty scan")
			}
			reviewed = batch
			next := request.Batch.DailyModelUsage[0]
			old := next
			old.Revision--
			old.Model = "old"
			result = syncagg.ReconcileResult{BatchHash: request.Batch.ReviewHash(), Status: "ready", Changes: []syncagg.ReconcileChange{{Tool: next.Tool, Date: next.Date, Reason: "model_rekey", Before: []syncagg.DailyModel{old}, After: []syncagg.DailyModel{next}}}}
			id = result.ExpectedID(request.Batch.DeviceID)
			result.PlanID = id
		case "apply":
			if request.PlanID != id || !bytes.Equal(batch, reviewed) {
				t.Fatal("replay drifted")
			}
			result.Status = "applied"
		case "undo":
			if request.PlanID != id || request.Batch.DeviceID != "" {
				t.Fatal("undo sent batch")
			}
			result.Status = "reverted"
		default:
			t.Fatal("unknown request")
		}
		return jsonRes(200, result)
	}
	if app.Run() != ExitOK || calls != 1 || scans != 1 || !strings.Contains(out.String(), id) || !strings.Contains(out.String(), "old") || !strings.Contains(out.String(), "claude-opus-4.6") {
		t.Fatalf("preview missing: %s %s", errs, out)
	}
	path := filepath.Join(filepath.Dir(community.ConfigPath(home)), "reconcile", id+".json")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); credstore.IsUnix() && fi.Mode().Perm() != 0600 {
		t.Fatal("unsafe plan mode")
	}
	for _, v := range []string{cs.m[credstore.KeyDeviceToken], cs.m[credstore.KeyHMAC]} {
		if bytes.Contains(saved, []byte(v)) || strings.Contains(out.String()+errs.String(), v) {
			t.Fatal("leaked pairing")
		}
	}
	app.Args = []string{"sync", "reconcile", "--apply", id}
	for range 2 {
		if app.Run() != ExitOK {
			t.Fatalf("apply: %s", errs)
		}
	}
	cs.m[credstore.KeyDeviceID] = "replacement"
	if app.Run() != ExitFail || calls != 3 {
		t.Fatal("replayed after changing device")
	}
	cs.m[credstore.KeyDeviceID] = "prior-id"
	app.LookupEnv = func(k string) string {
		if k == "WHERETOKEN_HOSTED_URL" {
			return "https://other.invalid"
		}
		return ""
	}
	if app.Run() != ExitFail || calls != 3 {
		t.Fatal("replayed against another service")
	}
	app.LookupEnv = func(string) string { return "" }
	if err := os.WriteFile(path, bytes.ReplaceAll(saved, []byte("claude"), []byte("changed")), 0600); err != nil {
		t.Fatal(err)
	}
	if app.Run() != ExitFail || calls != 3 {
		t.Fatal("sent modified plan")
	}
	// Recomputing the local endpoint digest cannot change what the plan ID approves.
	var changed reviewedBatch
	if err := json.Unmarshal(saved, &changed); err != nil {
		t.Fatal(err)
	}
	changed.Batch.IdempotencyKey = "changed"
	changed.Digest = app.reviewDigest(id, changed.Batch)
	if err := os.WriteFile(path, mustJSON(changed), 0600); err != nil {
		t.Fatal(err)
	}
	if app.Run() != ExitFail || calls != 3 {
		t.Fatal("sent a substituted batch with a recomputed local digest")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	app.Args = []string{"sync", "reconcile", "--undo", id}
	if app.Run() != ExitOK || calls != 4 || scans != 1 {
		t.Fatal("undo must not require local batch or scan")
	}
}

func TestReconcileRequiresExplicitAction(t *testing.T) {
	for _, tail := range []string{"reconcile", "reconcile --apply ../etc", "reconcile --apply", "reconcile --dry-run --yes", "reconcile --undo " + strings.Repeat("A", 64), "reconcile --dry-run now", "--dry-run"} {
		if _, err := Parse(strings.Fields("sync " + tail)); err == nil {
			t.Errorf("accepted %s", tail)
		}
	}
	for _, status := range []string{"blocked", "unknown", "ready"} {
		a, o, e := testApp([]string{"sync", "reconcile", "--dry-run"})
		a.Home = testhome.New(t.TempDir())
		a.Creds = &memCreds{m: priorPairing()}
		a.HTTPDo = func(*http.Request) (*http.Response, error) {
			return jsonRes(200, map[string]string{"status": status, "plan_id": "private-fixture"})
		}
		if a.Run() != ExitFail || strings.Contains(o.String()+e.String(), "private-fixture") {
			t.Fatalf("unsafe %s response", status)
		}
	}
}

func TestConflictSuggestsReviewAndSkipsProjection(t *testing.T) {
	a, _, e := testApp([]string{"sync"})
	a.Home = testhome.New(t.TempDir())
	a.Creds = &memCreds{m: priorPairing()}
	calls := 0
	a.HTTPDo = func(*http.Request) (*http.Response, error) {
		calls++
		r, _ := jsonRes(409, nil)
		r.Header.Set("X-WhereToken-Reconcile", "required")
		return r, nil
	}
	if a.Run() != ExitFail || calls != 1 || !strings.Contains(e.String(), "sync reconcile --dry-run") {
		t.Fatal("missing safe review path")
	}
}

func TestReconcileRejectsUnboundPreview(t *testing.T) {
	app, out, errs := testApp([]string{"sync", "reconcile", "--dry-run"})
	app.Home = testhome.New(t.TempDir())
	app.Creds = &memCreds{m: priorPairing()}
	id := strings.Repeat("b", 64)
	app.HTTPDo = func(*http.Request) (*http.Response, error) {
		return jsonRes(200, syncagg.ReconcileResult{PlanID: id, Status: "ready", Changes: []syncagg.ReconcileChange{{Reason: "private-fixture"}}})
	}
	if app.Run() != ExitFail || strings.Contains(out.String()+errs.String(), "private-fixture") {
		t.Fatal("accepted or printed an unbound preview")
	}
	if _, err := os.Stat(reviewPath(app.Home, id)); !os.IsNotExist(err) {
		t.Fatal("saved a fake review")
	}
}
