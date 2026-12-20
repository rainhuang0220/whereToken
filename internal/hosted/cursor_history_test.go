package hosted

import (
	"encoding/json"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestCursorHistoryExchange(t *testing.T) {
	f := reconciliationDevice(t, User{})
	total := func(want int64) {
		t.Helper()
		v, err := f.st.SumUsage(t.Context(), f.user.ID, "2026-10-01", "2026-11-03")
		if err != nil || v["cursor"] != want {
			t.Fatal(v, err)
		}
	}
	row := f.row("cursor", "v1", 100, 1, syncagg.ScopeAccountGlobal)
	row.Derivation = event.DeriveProviderAPI
	prior := row
	prior.Date = "2026-10-01"
	local := f.row("cursor", "v1", 0, 1, syncagg.ScopeDeviceLocal)
	local.Requests = 3
	empty := row
	empty.Miss = 0
	empty.Model = "zero"
	f.send("PUT", "batch", f.batch(row, prior, local, empty), 200)
	next := row
	next.Revision = 2
	next.Model = "new"
	next.Derivation = event.DeriveRetained
	tail := next
	tail.Date = "2026-11-03"
	tail.Miss = 50
	req := syncagg.ReconcileRequest{Action: "plan", CursorHistory: true, Batch: f.batch(next, tail)}
	call := func(status string) syncagg.ReconcileResult {
		w := f.send("POST", "reconcile", req, 200)
		var r syncagg.ReconcileResult
		if json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Status != status || !r.Verify(req, f.dev.PublicID, f.user.SourceHMACKey) {
			t.Fatalf("bad receipt %s %s", status, r.Status)
		}
		return r
	}
	plan := call("ready")
	if len(plan.Changes) != 3 || plan.Changes[0].Reason != "cursor_prefix" {
		t.Fatal("incomplete review")
	}
	total(200)
	bad := req
	bad.Batch = f.batch(next)
	bad.Batch.DailyModelUsage[0].SourceKeyHash = uniqueID(t) + uniqueID(t)
	f.send("POST", "reconcile", bad, 403)
	bad.Batch = f.batch(next)
	bad.Batch.DailyModelUsage[0].Miss--
	f.send("POST", "reconcile", bad, 409)
	req.Action = "apply"
	req.PlanID = plan.PlanID
	call("applied")
	call("applied")
	total(250)
	old := prior
	old.Revision = 3
	next.Revision = 3
	tail.Revision = 3
	req = syncagg.ReconcileRequest{Action: "plan", CursorHistory: true, Batch: f.batch(old, next, tail)}
	call("unchanged")
	req = syncagg.ReconcileRequest{Action: "undo", PlanID: plan.PlanID}
	call("reverted")
	total(200)
}

func TestCursorHistoryRetryRequiresCurrentPrefix(t *testing.T) {
	for _, change := range []string{"amount", "extra model", "writer", "extra day"} {
		t.Run(change, func(t *testing.T) {
			f := reconciliationDevice(t, User{})
			row := f.row("cursor", "v1", 100, 1, syncagg.ScopeAccountGlobal)
			row.Derivation = event.DeriveProviderAPI
			prior := row
			prior.Date = "2026-10-01"
			f.send("PUT", "batch", f.batch(prior, row), 200)
			row.Revision++
			req := syncagg.ReconcileRequest{Action: "plan", CursorHistory: true, Batch: f.batch(row)}
			var plan syncagg.ReconcileResult
			w := f.send("POST", "reconcile", req, 200)
			if err := json.Unmarshal(w.Body.Bytes(), &plan); err != nil || len(plan.Changes) != 1 || plan.Changes[0].Reason != "cursor_prefix" {
				t.Fatalf("missing prefix: %v", err)
			}
			req.Action, req.PlanID = "apply", plan.PlanID
			f.send("POST", "reconcile", req, 200)
			f.send("POST", "reconcile", req, 200)
			prior.Revision++
			switch change {
			case "amount":
				prior.Miss++
				f.send("PUT", "batch", f.batch(prior), 200)
			case "extra model":
				another := prior
				another.Model = "v2"
				f.send("PUT", "batch", f.batch(prior, another), 200)
			case "writer":
				other := independentDevice(t, f.user)
				if _, err := f.st.db.ExecContext(t.Context(), "UPDATE usage_daily_model SET writer_device_id=? WHERE user_id=? AND date=?", other.dev.ID, f.user.ID, prior.Date); err != nil {
					t.Fatal(err)
				}
			case "extra day":
				prior.Date = "2026-09-30"
				f.send("PUT", "batch", f.batch(prior), 200)
			}
			f.send("POST", "reconcile", req, 409)
		})
	}
}
