package syncagg

import (
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func TestReconcileRejectsInvalidChangesWithRecomputedID(t *testing.T) {
	now := DailyModel{Date: "2026-11-01", Tool: "codex", SourceScope: ScopeDeviceLocal, SourceKeyHash: strings.Repeat("a", 64), Vendor: "openai", Model: "new", Revision: 8, Miss: 100, CacheRead: 2, Requests: 1}
	key := testKey(t, 1)
	now.SourceKeyHash, _ = SourceKeyHash(key, now.Tool, now.SourceScope, "device")
	old := now
	old.Model, old.Revision = "old", 7
	b := Batch{SchemaVersion: SchemaVersion, DeviceID: "device", IdempotencyKey: "plan", DailyModelUsage: []DailyModel{now}}
	req := ReconcileRequest{Action: "plan", Batch: b}
	issue := func(change func(*ReconcileChange)) ReconcileResult {
		c := ReconcileChange{Tool: now.Tool, Date: now.Date, Reason: "model_rekey", Before: []DailyModel{old}, After: []DailyModel{now}}
		if change != nil {
			change(&c)
		}
		r := ReconcileResult{Status: "ready", BatchHash: b.ReviewHash(), Changes: []ReconcileChange{c}}
		r.PlanID = r.ExpectedID(b.DeviceID)
		return r
	}
	valid := issue(nil)
	if !valid.Verify(req, b.DeviceID, key) || valid.Verify(req, "other", key) {
		t.Fatal("invalid device binding")
	}
	for name, change := range map[string]func(*ReconcileChange){
		"unknown reason":      func(c *ReconcileChange) { c.Reason = "unknown" },
		"wrong reason":        func(c *ReconcileChange) { c.Reason = "cursor_scope" },
		"unrelated tool":      func(c *ReconcileChange) { c.Tool = "other" },
		"unrelated date":      func(c *ReconcileChange) { c.After[0].Date = "2026-10-31" },
		"negative counter":    func(c *ReconcileChange) { c.Before[0].Output = -1 },
		"wrong before source": func(c *ReconcileChange) { c.Before[0].SourceKeyHash = strings.Repeat("b", 64) },
		"unbalanced counts":   func(c *ReconcileChange) { c.Before[0].Miss--; c.Before[0].CacheRead++ },
		"stale revision":      func(c *ReconcileChange) { c.Before[0].Revision++ },
		"wrong after model":   func(c *ReconcileChange) { c.After[0].Model = "invented" },
		"wrong after quality": func(c *ReconcileChange) { c.After[0].Quality = "invented" },
		"missing old key":     func(c *ReconcileChange) { c.Before = nil },
		"duplicate":           func(c *ReconcileChange) { c.After = append(c.After, c.After[0]) },
	} {
		if issue(change).Verify(req, b.DeviceID, key) {
			t.Errorf("accepted %s", name)
		}
	}
	duplicate := issue(nil)
	duplicate.Changes = append(duplicate.Changes, duplicate.Changes[0])
	duplicate.PlanID = duplicate.ExpectedID(b.DeviceID)
	if duplicate.Verify(req, b.DeviceID, key) {
		t.Fatal("accepted duplicate day")
	}
	swapped := issue(nil)
	swapped.Changes[0].Before[0].Model = "wrong old model"
	if swapped.Verify(req, b.DeviceID, key) {
		t.Fatal("displayed wrong before image")
	}
	req.Batch.IdempotencyKey = "different batch"
	if valid.Verify(req, b.DeviceID, key) {
		t.Fatal("accepted stale preview")
	}
	req = ReconcileRequest{Action: "apply", PlanID: valid.PlanID, Batch: b}
	valid.Status = "applied"
	if !valid.Verify(req, b.DeviceID, key) {
		t.Fatal("valid receipt rejected")
	}
	req = ReconcileRequest{Action: "undo", PlanID: valid.PlanID}
	valid.Status = "reverted"
	if !valid.Verify(req, b.DeviceID, key) {
		t.Fatal("valid undo rejected")
	}
	valid.Changes[0].After[0].Miss++
	if valid.Verify(req, b.DeviceID, key) {
		t.Fatal("tampered undo accepted")
	}
}

func TestReconcileSharedAccountKeepsOriginalRevision(t *testing.T) {
	local := DailyModel{Date: "2026-11-01", Tool: "cursor", SourceScope: ScopeDeviceLocal, SourceKeyHash: strings.Repeat("a", 64), Model: "gpt", Revision: 1, Miss: 10, Derivation: event.DeriveRetained}
	key := testKey(t, 1)
	local.SourceKeyHash, _ = SourceKeyHash(key, local.Tool, local.SourceScope, "device")
	global := local
	global.SourceKeyHash, global.SourceScope, global.Revision, global.Derivation = strings.Repeat("b", 64), ScopeAccountGlobal, 2, event.DeriveProviderAPI
	submitted := global
	submitted.Revision, submitted.Derivation = 3, event.DeriveRetained
	b := Batch{SchemaVersion: SchemaVersion, DeviceID: "device", IdempotencyKey: "key", DailyModelUsage: []DailyModel{submitted}}
	req := ReconcileRequest{Action: "plan", Batch: b}
	r := ReconcileResult{Status: "ready", BatchHash: b.ReviewHash(), Changes: []ReconcileChange{{Tool: local.Tool, Date: local.Date, Reason: "cursor_duplicate", Before: []DailyModel{local, global}, After: []DailyModel{global}}}}
	r.PlanID = r.ExpectedID(b.DeviceID)
	if !r.Verify(req, b.DeviceID, key) {
		t.Fatal("valid global duplicate rejected")
	}
	if r.Verify(req, b.DeviceID, testKey(t, 2)) {
		t.Fatal("accepted foreign local ownership")
	}
	r.Changes[0].After[0] = submitted
	r.PlanID = r.ExpectedID(b.DeviceID)
	if r.Verify(req, b.DeviceID, key) {
		t.Fatal("accepted change to shared metadata")
	}
}
