package hosted

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func (f reconcileFixture) inventoryRequest() syncagg.InventoryRequest {
	return syncagg.InventoryRequest{DeviceID: f.dev.PublicID, Timezone: "UTC"}
}

func (f reconcileFixture) inventory(req syncagg.InventoryRequest) syncagg.Inventory {
	f.t.Helper()
	w := f.send("POST", "inventory", req, 200)
	var result syncagg.Inventory
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Sources == nil || w.Header().Get("Cache-Control") != "no-store" {
		f.t.Fatal("invalid private inventory", err)
	}
	return result
}

func (f reconcileFixture) advance(req syncagg.InventoryRequest, version string, rows ...syncagg.DailyModel) syncagg.AdvanceRequest {
	batch := f.batch(rows...)
	batch.Timezone = req.Timezone
	return syncagg.AdvanceRequest{InventoryRequest: req, Version: version, Batch: batch}
}

func TestInventoryReadOnlyAndBoundToLedger(t *testing.T) {
	f := reconciliationDevice(t, User{})
	req := f.inventoryRequest()
	f.binding = strings.Repeat("a", 64)
	f.send("GET", "inventory", req, 405)
	w := f.send("POST", "inventory", req, 409)
	if w.Header().Get("X-WhereToken-Usage-Source") != "required" {
		t.Fatal("missing enrollment hint")
	}
	row := f.row("codex", "secret-model", 8, 1, syncagg.ScopeDeviceLocal)
	f.send("POST", "advance", f.advance(req, syncagg.EmptyVersion, row), 409)
	var enrolled int
	if err := f.st.db.QueryRow("SELECT COUNT(*) FROM usage_source_devices WHERE device_id=?", f.dev.ID).Scan(&enrolled); err != nil || enrolled != 0 {
		t.Fatal("auto-enrollment", enrolled, err)
	}
	if _, err := f.st.bindSource(t.Context(), f.dev, f.binding, ""); err != nil {
		t.Fatal(err)
	}
	f.send("PUT", "batch", f.batch(row), 200)
	if _, err := f.st.db.Exec("UPDATE devices SET last_seen_at='2024-03-01',last_sync_at='2024-03-01' WHERE id=?", f.dev.ID); err != nil {
		t.Fatal(err)
	}
	other := independentDevice(t, f.user)
	other.send("PUT", "batch", other.batch(other.row("grok", "unrelated", 20, 1, syncagg.ScopeDeviceLocal)), 200)
	w = f.send("POST", "inventory", req, 200)
	for _, s := range []string{"secret-model", "unrelated", "grok", "openai", f.binding, "revision", "requests", "output"} {
		if strings.Contains(w.Body.String(), s) {
			t.Fatal("private data or another ledger exposed", s)
		}
	}
	var untouched bool
	if err := f.st.db.QueryRow("SELECT last_seen_at='2024-03-01' AND last_sync_at='2024-03-01' FROM devices WHERE id=?", f.dev.ID).Scan(&untouched); err != nil || !untouched {
		t.Fatal("read updated activity", err)
	}
	bad := f
	bad.binding = other.binding
	bad.send("POST", "inventory", req, 409)
	bad.send("POST", "advance", bad.advance(req, syncagg.EmptyVersion, row), 409)
	bad.token = ""
	bad.send("POST", "inventory", req, 401)
	f.send("POST", "inventory", map[string]any{"device_id": req.DeviceID, "timezone": "UTC", "extra": 1}, 400)
	f.send("POST", "inventory", other.inventoryRequest(), 400)
	if err := f.st.RevokeDevice(t.Context(), f.user.ID, f.dev.PublicID); err != nil {
		t.Fatal(err)
	}
	f.send("POST", "inventory", req, 401)
}

func TestAdvanceWholeSourceVersionAndFullDays(t *testing.T) {
	f := independentDevice(t, User{})
	req := f.inventoryRequest()
	req.Timezone = "Asia/Shanghai"
	if inv := f.inventory(req); len(inv.Sources) != 0 || f.st.UserTimezone(t.Context(), f.user.ID) != "UTC" {
		t.Fatal("empty account read mutated state")
	}
	a := f.row("grok", "a", 90, 1, syncagg.ScopeDeviceLocal)
	b := f.row("grok", "b", 10, 1, syncagg.ScopeDeviceLocal)
	quiet := f.row("grok", "quiet", 0, 1, syncagg.ScopeDeviceLocal)
	c := a
	c.Date = "2026-10-30"
	initial := f.advance(req, syncagg.EmptyVersion, a, b, c)
	f.send("POST", "advance", initial, 200)
	f.send("POST", "advance", initial, 409)
	f.send("POST", "inventory", f.inventoryRequest(), 409)
	reqLocal := req
	reqLocal.Timezone = "Local"
	if w := f.send("POST", "inventory", reqLocal, 409); w.Header().Get("X-WhereToken-Timezone") != req.Timezone {
		t.Fatal("mismatch lost timezone")
	}
	before := f.inventory(req).Sources[0]
	if before.Blocked || !syncagg.ValidReviewID(before.Version) || before.Version == syncagg.EmptyVersion ||
		len(before.Days) != 2 || before.Days[0].Date != c.Date || before.Days[1].Hash != syncagg.DayHash([]syncagg.DailyModel{a, b}) {
		t.Fatal("incomplete inventory", before)
	}
	// A revision-only write to a different day invalidates a stale CAS
	// without creating a false count difference in the next inventory.
	c.Revision++
	f.send("PUT", "batch", f.batch(c), 200)
	v := f.inventory(req).Sources[0]
	if v.Version == before.Version || !slices.Equal(v.Days, before.Days) {
		t.Fatal("version did not cover unchanged day revisions")
	}
	a.Revision++
	b.Revision++
	f.send("POST", "advance", f.advance(req, v.Version, a, b), 409)
	a.Miss++
	f.send("POST", "advance", f.advance(reqLocal, v.Version, a, b), 409)
	f.send("POST", "advance", f.advance(req, before.Version, a, b), 409)
	f.send("POST", "advance", f.advance(req, v.Version, a), 409)
	f.send("POST", "advance", f.advance(req, v.Version, a, b, c), 409)
	b.Miss--
	f.send("POST", "advance", f.advance(req, v.Version, a, b), 409)
	b.Miss++
	f.total("grok", 100)
	withPlaceholder := f.batch(a, b, quiet)
	f.send("PUT", "batch", withPlaceholder, 200)
	v = f.inventory(req).Sources[0]
	a.Revision++
	a.Output = 5
	bad := f.advance(req, v.Version, a, b)
	bad.Batch.IdempotencyKey = initial.Batch.IdempotencyKey
	f.send("POST", "advance", bad, 409)
	f.send("POST", "advance", f.advance(req, v.Version, a, b), 200)
	f.total("grok", 106)
	next := f.inventory(req).Sources[0]
	if next.Version == v.Version || len(next.Days) != 2 || next.Days[1].Hash != syncagg.DayHash([]syncagg.DailyModel{a, b}) {
		t.Fatal("readback mismatch", next)
	}
	rows, err := f.st.ListUsage(t.Context(), f.user.ID, a.Date, a.Date)
	if err != nil || !slices.Contains(rows, quiet) {
		t.Fatal("placeholder lost", err)
	}
}

func TestAdvanceRejectsMixedOrForeignRows(t *testing.T) {
	f := independentDevice(t, User{})
	req := f.inventoryRequest()
	row := f.row("claude", "a", 5, 1, syncagg.ScopeDeviceLocal)
	other := f.row("grok", "b", 8, 1, syncagg.ScopeDeviceLocal)
	for i, change := range []func(*syncagg.AdvanceRequest){
		func(r *syncagg.AdvanceRequest) { r.Batch.DailyModelUsage = nil },
		func(r *syncagg.AdvanceRequest) { r.Batch.DailyModelUsage = append(r.Batch.DailyModelUsage, other) },
		func(r *syncagg.AdvanceRequest) { r.Batch.DailyModelUsage[0].SourceKeyHash = other.SourceKeyHash },
		func(r *syncagg.AdvanceRequest) { r.Batch.Timezone = "Local" },
		func(r *syncagg.AdvanceRequest) {
			r.Batch.Sources = []syncagg.Source{{Tool: "grok", SourceScope: other.SourceScope, SourceKeyHash: other.SourceKeyHash}}
		},
		func(r *syncagg.AdvanceRequest) { r.Batch.CodexReceipts = []string{strings.Repeat("a", 64)} },
		func(r *syncagg.AdvanceRequest) { r.Batch.DailyModelUsage[0].Miss = 0 },
		func(r *syncagg.AdvanceRequest) { r.Batch.DailyModelUsage[0].Miss = -1 },
		func(r *syncagg.AdvanceRequest) { r.Batch.IdempotencyKey = "" },
		func(r *syncagg.AdvanceRequest) { r.Version = "invalid" },
	} {
		bad := f.advance(req, syncagg.EmptyVersion, row)
		change(&bad)
		if validAdvance(bad, f.dev, f.user) {
			t.Fatalf("case %d incorrectly valid", i)
		}
		f.send("POST", "advance", bad, 400)
	}
	if len(f.inventory(req).Sources) != 0 {
		t.Fatal("invalid batch changed storage")
	}
}

func TestAdvanceCursorSeparatesMetadataAndAccount(t *testing.T) {
	f := independentDevice(t, User{})
	req := f.inventoryRequest()
	local := f.row("cursor", "request", 0, 1, syncagg.ScopeDeviceLocal)
	local.Requests = 2
	account := f.row("cursor", "api", 500, 1, syncagg.ScopeAccountGlobal)
	account.Derivation = event.DeriveProviderAPI
	f.send("POST", "advance", f.advance(req, syncagg.EmptyVersion, account), 400)
	req.CursorSource = account.SourceKeyHash
	f.send("POST", "advance", f.advance(req, syncagg.EmptyVersion, account, local), 400)
	account.UserTurns = 1
	f.send("POST", "advance", f.advance(req, syncagg.EmptyVersion, account), 400)
	account.UserTurns = 0
	f.send("POST", "advance", f.advance(req, syncagg.EmptyVersion, account), 200)
	if len(f.inventory(f.inventoryRequest()).Sources) != 0 {
		t.Fatal("account exposed to unconfirmed device")
	}
	local.Miss = 1
	f.send("POST", "advance", f.advance(req, syncagg.EmptyVersion, local), 400)
	local.Miss = 0
	f.send("POST", "advance", f.advance(req, syncagg.EmptyVersion, local), 200)
	inv := f.inventory(req)
	if len(inv.Sources) != 2 || inv.Sources[0].Blocked || inv.Sources[1].Blocked {
		t.Fatal(inv)
	}
	account.Revision++
	account.Output = 8
	f.send("POST", "advance", f.advance(req, inv.Sources[0].Version, account), 200)
	local.Revision++
	local.UserTurns++
	f.send("POST", "advance", f.advance(req, inv.Sources[1].Version, local), 200)
	f.total("cursor", 508)
	next := f.inventory(req)
	if next.Sources[0].Days[0].Hash != syncagg.DayHash([]syncagg.DailyModel{account}) ||
		next.Sources[1].Days[0].Hash != syncagg.DayHash([]syncagg.DailyModel{local}) {
		t.Fatal("lost local requests or global usage")
	}
	wrong := req
	wrong.CursorSource = strings.Repeat("c", 64)
	digest := f.inventory(wrong).Sources[0]
	if !digest.Blocked || digest.SourceKeyHash != wrong.CursorSource || len(digest.Days) > 0 {
		t.Fatal("unrelated account exposed", digest)
	}
	account.SourceKeyHash = wrong.CursorSource
	account.Date = "2026-11-08"
	f.send("POST", "advance", f.advance(wrong, syncagg.EmptyVersion, account), 409)
	other := independentDevice(t, f.user)
	otherReq := other.inventoryRequest()
	otherReq.CursorSource = req.CursorSource
	if got := other.inventory(otherReq).Sources[0]; !got.Blocked || len(got.Days) != 0 {
		t.Fatal("different writer allowed to claim existing account")
	}
	account.SourceKeyHash = req.CursorSource
	other.send("POST", "advance", other.advance(otherReq, next.Sources[0].Version, account), 409)
}

func TestInventoryCursorFallbackOnAnotherDevice(t *testing.T) {
	f := independentDevice(t, User{})
	other := independentDevice(t, f.user)
	other.send("PUT", "batch", other.batch(other.row("cursor", "legacy", 7, 1, syncagg.ScopeDeviceLocal)), 200)
	row := f.row("cursor", "api", 7, 1, syncagg.ScopeAccountGlobal)
	row.Derivation = event.DeriveRetained
	req := f.inventoryRequest()
	req.CursorSource = row.SourceKeyHash
	d := f.inventory(req).Sources[0]
	if !d.Blocked || len(d.Days) != 0 {
		t.Fatal(d)
	}
	f.send("POST", "advance", f.advance(req, syncagg.EmptyVersion, row), 409)
	f.total("cursor", 7)
}

func TestInventoryRetainedCountsRequireActiveExactApproval(t *testing.T) {
	f := independentDevice(t, User{})
	req := f.inventoryRequest()
	row := f.row("grok", "model", 100, 1, syncagg.ScopeDeviceLocal)
	row.UserTurns = 8
	legacy := f.row("grok", "legacy", 0, 1, syncagg.ScopeDeviceLocal)
	legacy.Requests = 1
	f.send("PUT", "batch", f.batch(row, legacy), 200)
	reported := row
	reported.UserTurns = 0
	reported.Revision++
	saved := []syncagg.DailyModel{row, legacy}
	stored := historyCounters(saved)
	approved := historyCounters([]syncagg.DailyModel{reported})
	before := f.inventory(req).Sources[0]
	if _, err := f.st.db.Exec(`INSERT INTO usage_history_repairs(user_id,device_id,tool,date,source_key_hash,repair_id,reason,before_json,stored_json,reported_json,applied_at) VALUES (?,?,?,?,?,REPEAT('a',64),'metadata','[]',?,?,NOW())`, f.user.ID, f.dev.ID, row.Tool, row.Date, row.SourceKeyHash, stored, approved); err != nil {
		t.Fatal(err)
	}
	after := f.inventory(req).Sources[0]
	if len(after.Days) != 1 || after.Version == before.Version || after.Days[0].Alternative != syncagg.DayHash([]syncagg.DailyModel{reported}) || after.Days[0].Hash != syncagg.DayHash(saved) {
		t.Fatal(after)
	}
	f.send("POST", "advance", f.advance(req, after.Version, reported), 409)
	reported.Miss++
	f.send("POST", "advance", f.advance(req, after.Version, reported), 409)
	if _, err := f.st.db.Exec("UPDATE usage_history_repairs SET reported_json=? WHERE user_id=?", historyCounters([]syncagg.DailyModel{reported}), f.user.ID); err != nil {
		t.Fatal(err)
	}
	if f.inventory(req).Sources[0].Days[0].Alternative != "" {
		t.Fatal("token drift hidden")
	}
	if _, err := f.st.db.Exec("UPDATE usage_history_repairs SET reported_json=?,reverted_at=NOW() WHERE user_id=?", approved, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if f.inventory(req).Sources[0].Days[0].Alternative != "" {
		t.Fatal("reverted repair accepted")
	}
	f.total("grok", 100)
}

func TestAdvanceConcurrentEmptySourceOneWinner(t *testing.T) {
	f := independentDevice(t, User{})
	req := f.inventoryRequest()
	results := make(chan int, 2)
	for _, amount := range []int64{10, 20} {
		data, err := json.Marshal(f.advance(req, syncagg.EmptyVersion, f.row("grok", "test", amount, amount, syncagg.ScopeDeviceLocal)))
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/api/v1/sync/advance", bytes.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+f.token)
		r.Header.Set("X-WhereToken-Usage-Source", f.binding)
		go func() {
			w := httptest.NewRecorder()
			f.h.ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	codes := []int{<-results, <-results}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{200, 409}) {
		t.Fatal(codes)
	}
}

func TestDeletingUsagePausesExistingWritersUntilSuccessfulManualBatch(t *testing.T) {
	f := independentDevice(t, User{})
	other := independentDevice(t, f.user)
	row := f.row("grok", "sample", 8, 1, syncagg.ScopeDeviceLocal)
	batch := f.batch(row)
	req := f.inventoryRequest()
	f.send("PUT", "batch", batch, 200)
	if err := f.st.DeleteUsage(t.Context(), f.user.ID); err != nil {
		t.Fatal(err)
	}
	checkPause := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Header().Get("X-WhereToken-Sync") != "paused" || w.Code != 409 {
			t.Fatalf("pause missing: %d", w.Code)
		}
	}
	checkPause(f.send("POST", "inventory", req, 409))
	checkPause(f.send("POST", "advance", f.advance(req, syncagg.EmptyVersion, row), 409))
	checkPause(f.send("PUT", "batch", batch, 409))
	checkPause(f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "plan", Batch: batch}, 409))
	checkPause(f.send("PUT", "public-profile", json.RawMessage(testProjection(t)), 409))
	checkPause(other.send("POST", "inventory", other.inventoryRequest(), 409))
	manual := func(binding string) *httptest.ResponseRecorder {
		raw, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("PUT", "/api/v1/sync/batch", bytes.NewReader(raw))
		r.Header.Set("Authorization", "Bearer "+f.token)
		r.Header.Set("X-WhereToken-Usage-Source", binding)
		r.Header.Set("X-WhereToken-Sync", "manual")
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, r)
		return w
	}
	if w := manual(other.binding); w.Code != 409 {
		t.Fatal(w.Code)
	}
	checkPause(f.send("POST", "inventory", req, 409))
	f.total("grok", 0)
	if w := manual(f.binding); w.Code != 200 {
		t.Fatal(w.Code)
	}
	f.total("grok", 8)
	if len(f.inventory(req).Sources) != 1 {
		t.Fatal("manual upload did not resume")
	}
	checkPause(other.send("POST", "inventory", other.inventoryRequest(), 409))
	fresh := independentDevice(t, f.user)
	if len(fresh.inventory(fresh.inventoryRequest()).Sources) != 0 {
		t.Fatal("new pairing inherited old source")
	}
}

func TestInventoryReviewRequiresCurrentSourceAndTimezone(t *testing.T) {
	f := independentDevice(t, User{})
	old := f.row("grok", "", 55, 1, syncagg.ScopeDeviceLocal)
	next := f.row("grok", "new", 55, 2, syncagg.ScopeDeviceLocal)
	f.send("PUT", "batch", f.batch(old), 200)
	req := f.inventoryRequest()
	version := f.inventory(req).Sources[0].Version
	advance := f.advance(req, version, next)
	stale := advance
	stale.Version = syncagg.EmptyVersion
	if w := f.send("POST", "advance", stale, 409); w.Header().Get("X-WhereToken-Reconcile") != "" {
		t.Fatal("stale version offered review")
	}
	if w := f.send("POST", "advance", advance, 409); w.Header().Get("X-WhereToken-Reconcile") != "required" {
		t.Fatal("missing review hint")
	}
	review := syncagg.ReconcileRequest{Action: "plan", InventoryVersion: version, Batch: advance.Batch}
	plan := func() string {
		t.Helper()
		var r syncagg.ReconcileResult
		w := f.send("POST", "reconcile", review, 200)
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || r.Status != "ready" || !r.Verify(review, f.dev.PublicID, f.user.SourceHMACKey) {
			t.Fatal("invalid plan", err, r.Status)
		}
		unbound := review
		unbound.InventoryVersion = ""
		if r.Verify(unbound, f.dev.PublicID, f.user.SourceHMACKey) {
			t.Fatal("stripped version verified")
		}
		return r.PlanID
	}
	id := plan()
	review.Action = "apply"
	review.PlanID = id
	unrelated := old
	unrelated.Date = "2026-10-15"
	f.send("PUT", "batch", f.batch(unrelated), 200)
	f.send("POST", "reconcile", review, 409)
	review.Action = "plan"
	review.PlanID = ""
	review.InventoryVersion = f.inventory(req).Sources[0].Version
	wrong := review
	wrong.Batch.Timezone = "Local"
	f.send("POST", "reconcile", wrong, 409)
	id = plan()
	review.Action = "apply"
	review.PlanID = id
	f.send("POST", "reconcile", review, 200)
	if d := f.inventory(req).Sources[0]; d.Days[1].Hash != syncagg.DayHash([]syncagg.DailyModel{next}) {
		t.Fatal("rekey missing")
	}
	f.total("grok", 55)
}
