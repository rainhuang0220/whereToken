package hosted

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

type reconcileFixture struct {
	binding string
	t       *testing.T
	st      *Store
	user    User
	dev     Device
	token   string
	h       http.Handler
}

func reconciliationDevice(t *testing.T, u User) reconcileFixture {
	t.Helper()
	st := readyStore(t)
	if u.ID == 0 {
		var err error
		u, err = st.UpsertGitHubUser(t.Context(), GitHubIdentity{ID: uniqueGitHubID(t), Login: uniqueID(t)})
		if err != nil {
			t.Fatal(err)
		}
	}
	dev, token, err := st.InsertDevice(t.Context(), u.ID, DeviceMeta{Label: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	return reconcileFixture{"", t, st, u, dev, token, publishMux(t, newMemGit(publishReadme))}
}

// These fixtures represent explicitly independent ledgers on one account.
func independentDevice(t *testing.T, u User) reconcileFixture {
	t.Helper()
	f := reconciliationDevice(t, u)
	f.binding = uniqueID(t) + uniqueID(t)
	if _, err := f.st.bindSource(t.Context(), f.dev, f.binding, "new"); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f reconcileFixture) row(tool, model string, amount, revision int64, scope syncagg.SourceScope) syncagg.DailyModel {
	stable := f.dev.PublicID
	if scope == syncagg.ScopeAccountGlobal {
		stable = "fake-subject"
	}
	hash, err := syncagg.SourceKeyHash(f.user.SourceHMACKey, tool, scope, stable)
	if err != nil {
		f.t.Fatal(err)
	}
	return syncagg.DailyModel{Date: "2026-11-02", Tool: tool, Model: model, Vendor: "openai", SourceScope: scope, SourceKeyHash: hash, Revision: revision, Miss: amount, Derivation: event.DeriveRaw, Quality: "authoritative"}
}

func (f reconcileFixture) batch(rows ...syncagg.DailyModel) syncagg.Batch {
	return syncagg.Batch{DeviceID: f.dev.PublicID, SchemaVersion: syncagg.SchemaVersion, IdempotencyKey: uniqueID(f.t), DailyModelUsage: rows}
}

func (f reconcileFixture) send(method, path string, body any, want int) *httptest.ResponseRecorder {
	f.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	r := httptest.NewRequest(method, "/api/v1/sync/"+path, bytes.NewReader(raw))
	r.Header.Set("Authorization", "Bearer "+f.token)
	if f.binding != "" {
		r.Header.Set("X-WhereToken-Usage-Source", f.binding)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if w.Code != want {
		f.t.Fatalf("%s HTTP %d want %d", path, w.Code, want)
	}
	return w
}
func (f reconcileFixture) reconcile(action, id string, batch syncagg.Batch, status string) syncagg.ReconcileResult {
	f.t.Helper()
	w := f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: action, PlanID: id, Batch: batch}, 200)
	var result syncagg.ReconcileResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Status != status {
		f.t.Fatalf("status %q want %q, %v", result.Status, status, err)
	}
	if !result.Verify(syncagg.ReconcileRequest{Action: action, PlanID: id, Batch: batch}, f.dev.PublicID, f.user.SourceHMACKey) {
		f.t.Fatalf("client rejected %s %s response", action, status)
	}
	if status == "ready" && (!regexp.MustCompile("^[a-f0-9]{64}$").MatchString(result.PlanID) || len(result.Changes) == 0) {
		f.t.Fatal("missing plan details")
	}
	if status == "blocked" && result.PlanID != "" {
		f.t.Fatal("blocked plan can be applied")
	}
	return result
}
func (f reconcileFixture) total(tool string, want int64) {
	f.t.Helper()
	got, err := f.st.SumUsage(f.t.Context(), f.user.ID, "2026-11-02", "2026-11-02")
	if err != nil || got[tool] != want {
		f.t.Fatalf("total %d want %d (%v)", got[tool], want, err)
	}
}

func TestReconcileModelRekeyAndUndo(t *testing.T) {
	f := reconciliationDevice(t, User{})
	other := independentDevice(t, f.user)
	old := f.row("codex", "", 100, 1, syncagg.ScopeDeviceLocal)
	next := f.row("codex", "gpt", 100, 2, syncagg.ScopeDeviceLocal)
	f.send("PUT", "batch", f.batch(old), 200)
	other.send("PUT", "batch", other.batch(other.row("codex", "", 75, 1, syncagg.ScopeDeviceLocal)), 200)
	b := f.batch(next)
	if w := f.send("PUT", "batch", b, 409); w.Header().Get("X-WhereToken-Reconcile") != "required" {
		t.Fatal("no reconciliation hint")
	}
	p := f.reconcile("plan", "", b, "ready")
	if len(p.Changes) != 1 || p.Changes[0].Reason != "model_rekey" || p.Changes[0].Before[0] != old || p.Changes[0].After[0] != next {
		t.Fatal("wrong key set")
	}
	if p.PlanID != f.reconcile("plan", "", b, "ready").PlanID {
		t.Fatal("unstable plan")
	}
	f.total("codex", 175)
	altered := b
	altered.IdempotencyKey = uniqueID(t)
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "apply", PlanID: p.PlanID, Batch: altered}, 409)
	f.reconcile("apply", p.PlanID, b, "applied")
	f.reconcile("apply", p.PlanID, b, "applied")
	f.total("codex", 175)
	rows, err := f.st.ListUsage(t.Context(), f.user.ID, next.Date, next.Date)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows %d %v", len(rows), err)
	}
	for _, r := range rows {
		if r.SourceKeyHash == old.SourceKeyHash && r.Model != "gpt" {
			t.Fatal("old model still visible")
		}
	}
	old.Revision = 3
	f.send("PUT", "batch", f.batch(old, next), 409)
	other.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "undo", PlanID: p.PlanID}, 409)
	f.reconcile("undo", p.PlanID, syncagg.Batch{}, "reverted")
	f.reconcile("undo", p.PlanID, syncagg.Batch{}, "reverted")
	f.total("codex", 175)
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "apply", PlanID: p.PlanID, Batch: b}, 409)
	rows, err = f.st.ListUsage(t.Context(), f.user.ID, next.Date, next.Date)
	if err != nil || len(rows) != 2 || rows[0].Model != "" || rows[1].Model != "" {
		t.Fatal("undo didn't restore original keys")
	}
}

func TestReconcileRetainedCursorScope(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		f := reconciliationDevice(t, User{})
		other := independentDevice(t, f.user)
		old := f.row("cursor", "gpt", 100, 1, syncagg.ScopeDeviceLocal)
		old.Derivation = event.DeriveRetained
		next := f.row("cursor", "gpt", 100, 3, syncagg.ScopeAccountGlobal)
		next.Derivation = event.DeriveRetained
		f.send("PUT", "batch", f.batch(old), 200)
		expected := int64(100)
		if duplicate {
			shared := next
			shared.Revision = 2
			shared.Derivation = event.DeriveProviderAPI
			other.send("PUT", "batch", other.batch(shared), 200)
			expected = 200
		}
		b := f.batch(next)
		f.send("PUT", "batch", b, 409)
		p := f.reconcile("plan", "", b, "ready")
		f.total("cursor", expected)
		f.reconcile("apply", p.PlanID, b, "applied")
		f.total("cursor", 100)
		f.send("PUT", "batch", f.batch(old), 409)
		f.reconcile("undo", p.PlanID, syncagg.Batch{}, "reverted")
		f.total("cursor", expected)
	}
}

func TestReconcileBlocksIncompleteOrObsoleteEvidence(t *testing.T) {
	f := reconciliationDevice(t, User{})
	a := f.row("codex", "old", 100, 7, syncagg.ScopeDeviceLocal)
	b := f.row("codex", "new", 100, 9, syncagg.ScopeDeviceLocal)
	f.send("PUT", "batch", f.batch(a), 200)
	partial := a
	partial.Revision, partial.Miss = 8, 90
	f.send("PUT", "batch", f.batch(partial), 409)
	f.reconcile("plan", "", f.batch(partial), "blocked")
	incomplete := b
	incomplete.Miss, incomplete.Output = 90, 10
	f.reconcile("plan", "", f.batch(incomplete), "blocked")
	missing := b
	missing.SourceKeyHash = strings.Repeat("0", 64)
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "plan", Batch: f.batch(missing)}, 400)
	b1 := f.batch(b)
	p := f.reconcile("plan", "", b1, "ready")
	a.Revision = 8
	f.send("PUT", "batch", f.batch(a), 200)
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "apply", PlanID: p.PlanID, Batch: b1}, 409)
	f.total("codex", 100)
	p = f.reconcile("plan", "", b1, "ready")
	f.reconcile("apply", p.PlanID, b1, "applied")
	b.Revision, b.Miss = 10, 105
	f.send("PUT", "batch", f.batch(b), 200)
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "undo", PlanID: p.PlanID}, 409)
	f.total("codex", 105)
}

func TestReconcileRetainsLocalRequestCounters(t *testing.T) {
	f := reconciliationDevice(t, User{})
	old := f.row("cursor", "gpt", 100, 1, syncagg.ScopeDeviceLocal)
	old.Derivation = event.DeriveRetained
	old.Requests, old.UserTurns = 2, 1
	f.send("PUT", "batch", f.batch(old), 200)
	local := old
	local.Miss, local.Revision, local.Derivation = 0, 3, event.DeriveRaw
	global := f.row("cursor", "gpt", 100, 3, syncagg.ScopeAccountGlobal)
	global.Derivation = event.DeriveRetained
	b := f.batch(global, local)
	f.reconcile("plan", "", f.batch(global), "blocked")
	p := f.reconcile("plan", "", b, "ready")
	f.reconcile("apply", p.PlanID, b, "applied")
	rows, err := f.st.ListUsage(t.Context(), f.user.ID, old.Date, old.Date)
	if err != nil || len(rows) != 2 {
		t.Fatalf("request-only rows lost %v", err)
	}
	for _, r := range rows {
		if r.SourceScope == syncagg.ScopeDeviceLocal && r != local {
			t.Fatal("lost local counters")
		}
	}
	old.Revision = 5
	global.Revision = 5
	f.send("PUT", "batch", f.batch(old, global), 409)
	f.total("cursor", 100)
}

func TestReconcileRejectsAmbiguousCursorAccount(t *testing.T) {
	f := reconciliationDevice(t, User{})
	old := f.row("cursor", "gpt", 100, 1, syncagg.ScopeDeviceLocal)
	old.Derivation = event.DeriveRetained
	f.send("PUT", "batch", f.batch(old), 200)
	prior := f.row("cursor", "gpt", 100, 2, syncagg.ScopeAccountGlobal)
	prior.Derivation = event.DeriveProviderAPI
	other := independentDevice(t, f.user)
	other.send("PUT", "batch", other.batch(prior), 200)
	next := prior
	next.SourceKeyHash = strings.Repeat("a", 64)
	next.Revision = 3
	f.reconcile("plan", "", f.batch(next), "blocked")
}

func TestReconcileRollbackIdempotencyAndRemoval(t *testing.T) {
	f := reconciliationDevice(t, User{})
	old := f.row("codex", "old", 100, 1, syncagg.ScopeDeviceLocal)
	next := f.row("codex", "next", 100, 2, syncagg.ScopeDeviceLocal)
	original := f.batch(old)
	f.send("PUT", "batch", original, 200)
	b := f.batch(next)
	p := f.reconcile("plan", "", b, "ready")
	count := func(table string, want int) {
		t.Helper()
		var got int
		if err := f.st.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table+" WHERE user_id=?", f.user.ID).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: %d want %d (%v)", table, got, want, err)
		}
	}
	count("usage_reconciliations", 0)
	count("usage_retired_keys", 0)
	reused := b
	reused.IdempotencyKey = original.IdempotencyKey
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "plan", Batch: reused}, 409)
	f.reconcile("apply", p.PlanID, b, "applied")
	count("usage_reconciliations", 1)
	count("usage_retired_keys", 1)
	f.send("PUT", "batch", b, 409)
	f.send("PUT", "batch", original, 200)
	f.total("codex", 100)
	if err := f.st.DeleteUsage(t.Context(), f.user.ID); err != nil {
		t.Fatal(err)
	}
	count("usage_reconciliations", 0)
	count("usage_retired_keys", 0)
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "undo", PlanID: p.PlanID}, 409)
}

func TestReconcileRejectsForeignWriterAndIncompleteModelHistory(t *testing.T) {
	f := reconciliationDevice(t, User{})
	g := reconciliationDevice(t, f.user)
	shared := f.row("cursor", "previous", 100, 1, syncagg.ScopeAccountGlobal)
	shared.Derivation = event.DeriveProviderAPI
	g.send("PUT", "batch", g.batch(shared), 200)
	shared.Revision, shared.Model = 2, "changed"
	f.reconcile("plan", "", f.batch(shared), "blocked")
	f.total("cursor", 100)
	old := f.row("codex", "previous", 50, 1, syncagg.ScopeDeviceLocal)
	kept := f.row("codex", "current", 50, 1, syncagg.ScopeDeviceLocal)
	f.send("PUT", "batch", f.batch(old, kept), 200)
	kept.Revision = 2
	f.reconcile("plan", "", f.batch(kept), "blocked")
	f.total("codex", 100)
}

// Use a separate fixture schema: no ALTER or DROP on any shared test table.
func TestReconcileUpgradesExistingUsageTable(t *testing.T) {
	shared := readyStore(t)
	cfg, err := mysql.ParseDSN(sharedTestDSN)
	if err != nil {
		t.Fatal(err)
	}
	name := "migration_" + uniqueID(t)
	if _, err := shared.db.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	defer shared.db.Exec("DROP DATABASE " + name)
	cfg.DBName = name
	st, err := Open(cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	if _, err := shared.db.Exec("CREATE TABLE " + name + ".usage_daily_model LIKE usage_daily_model"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("ALTER TABLE usage_daily_model DROP COLUMN writer_device_id"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("INSERT INTO usage_daily_model(user_id,device_id,source_scope,tool,source_key_hash,date,vendor,model,miss,revision,updated_at) VALUES (1,2,'device_local','codex',REPEAT('a',64),'2026-11-02','openai','',125,1,NOW())"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var miss int
	if err := st.db.QueryRow("SELECT miss FROM usage_daily_model WHERE device_id=2 AND COALESCE(writer_device_id,0)=0").Scan(&miss); err != nil || miss != 125 {
		t.Fatalf("old row damaged: %d %v", miss, err)
	}
	for _, table := range []string{"usage_reconciliations", "usage_retired_keys"} {
		if _, err := st.db.Exec("SELECT 1 FROM " + table + " LIMIT 0"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReconcileLegacyDeviceOwnership(t *testing.T) {
	for _, writer := range []any{nil, 0} {
		f := reconciliationDevice(t, User{})
		old := f.row("cursor", "gpt", 100, 1, syncagg.ScopeDeviceLocal)
		old.Derivation = event.DeriveRetained
		global := f.row("cursor", "gpt", 100, 2, syncagg.ScopeAccountGlobal)
		global.Derivation = event.DeriveProviderAPI
		f.send("PUT", "batch", f.batch(old), 200)
		setWriter := func() {
			if _, err := f.st.db.Exec("UPDATE usage_daily_model SET writer_device_id=? WHERE user_id=?", writer, f.user.ID); err != nil {
				t.Fatal(err)
			}
		}
		setWriter()
		b := f.batch(global)
		plan := f.reconcile("plan", "", b, "ready")
		f.reconcile("apply", plan.PlanID, b, "applied")
		f.reconcile("undo", plan.PlanID, syncagg.Batch{}, "reverted")
		f.total("cursor", 100)
		if _, err := f.st.db.Exec("UPDATE usage_daily_model SET source_key_hash=REPEAT('a',64) WHERE user_id=?", f.user.ID); err != nil {
			t.Fatal(err)
		}
		global.Revision++
		f.reconcile("plan", "", f.batch(global), "blocked")

		g := reconciliationDevice(t, User{})
		g.send("PUT", "batch", g.batch(global), 200)
		if _, err := g.st.db.Exec("UPDATE usage_daily_model SET writer_device_id=? WHERE user_id=?", writer, g.user.ID); err != nil {
			t.Fatal(err)
		}
		global.Model = "renamed"
		global.Revision++
		g.reconcile("plan", "", g.batch(global), "blocked")
	}
}

func TestReconcileCodexMixedCountersStayLocal(t *testing.T) {
	f := reconciliationDevice(t, User{})
	when := time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC)
	// A standalone last=20 between total=100 and total=120 was also
	// counted in the old cumulative delta. A local proof can fix this,
	// but it is deliberately absent from the daily aggregate wire data.
	makeBatch := func(revision int64, corrected bool) syncagg.Batch {
		var rows []event.UsageEvent
		for i, n := range []int64{100, 20, 20} {
			e := event.UsageEvent{Source: "codex", Vendor: "openai", Model: "a", Timestamp: when.Add(time.Duration(i) * time.Minute), Miss: n, RequestID: uniqueID(t), Quality: event.QualityAuthoritative, Derivation: event.DeriveRaw}
			if i == 2 && corrected {
				e.Miss = 0
				e.SkipRequest = true
				e.Derivation = event.CodexReplay
				e.Codex = &event.CodexProof{Format: event.CodexFormat, Mixed: 1}
			}
			rows = append(rows, e)
		}
		b, err := syncagg.Build(syncagg.BuildInput{DeviceID: f.dev.PublicID, Loc: time.UTC, GeneratedAt: when, UserHashKey: f.user.SourceHMACKey, Revision: revision, IdempotencyKey: uniqueID(t), Events: rows})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	old, next := makeBatch(1, false), makeBatch(2, true)
	if old.DailyModelUsage[0].Miss != 140 || next.DailyModelUsage[0].Miss != 120 || next.DailyModelUsage[0].Requests != 2 {
		t.Fatal("mixed fixture did not lower aggregate")
	}
	f.send("PUT", "batch", old, 200)
	f.send("PUT", "batch", next, 409)
	f.reconcile("plan", "", next, "blocked")
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "apply", Batch: next, PlanID: strings.Repeat("c", 64)}, 409)
	f.total("codex", 140)
	// Offsetting a reduction on a retained model with an unrelated
	// rename must not turn the reduction into an approvable plan.
	other := f.row("codex", "b", 40, 1, syncagg.ScopeDeviceLocal)
	old.DailyModelUsage = append(old.DailyModelUsage, other)
	old.IdempotencyKey = uniqueID(t)
	f.send("PUT", "batch", old, 200)
	other.Miss, other.Requests, other.Model, other.Revision = 60, 1, "c", 2
	next.DailyModelUsage = append(next.DailyModelUsage, other)
	f.reconcile("plan", "", next, "blocked")
	f.total("codex", 180)
}

func TestReconcileCannotClaimSharedRowByReplay(t *testing.T) {
	f := reconciliationDevice(t, User{})
	other := independentDevice(t, f.user)
	row := f.row("cursor", "old", 50, 1, syncagg.ScopeAccountGlobal)
	row.Derivation = event.DeriveProviderAPI
	f.send("PUT", "batch", f.batch(row), 200)
	row.Revision++
	other.send("PUT", "batch", other.batch(row), 200)
	row.Revision++
	row.Model = "new"
	other.reconcile("plan", "", other.batch(row), "blocked")
	f.total("cursor", 50)
}

func TestReconcileConcurrentRetryAndRetiredKeyAlias(t *testing.T) {
	f := reconciliationDevice(t, User{})
	old := f.row("codex", "old", 100, 1, syncagg.ScopeDeviceLocal)
	next := f.row("codex", "new", 100, 2, syncagg.ScopeDeviceLocal)
	f.send("PUT", "batch", f.batch(old), 200)
	b := f.batch(next)
	p := f.reconcile("plan", "", b, "ready")
	req := syncagg.ReconcileRequest{Action: "apply", Batch: b, PlanID: p.PlanID}
	done := make(chan error, 4)
	for range 4 {
		go func() {
			_, err := f.st.reconcile(t.Context(), f.user, f.dev, req, "")
			done <- err
		}()
	}
	for range 4 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	old.Model, old.Revision = "OLD", 3
	f.send("PUT", "batch", f.batch(old, next), 409)
	f.total("codex", 100)
}

func TestReconcileRejectsDamagedAudit(t *testing.T) {
	f := reconciliationDevice(t, User{})
	old := f.row("codex", "old", 100, 1, syncagg.ScopeDeviceLocal)
	next := f.row("codex", "new", 100, 2, syncagg.ScopeDeviceLocal)
	f.send("PUT", "batch", f.batch(old), 200)
	b := f.batch(next)
	p := f.reconcile("plan", "", b, "ready")
	f.reconcile("apply", p.PlanID, b, "applied")
	p.Changes[0].Before[0].Miss++
	raw, _ := json.Marshal(p.Changes)
	if _, err := f.st.db.Exec("UPDATE usage_reconciliations SET changes_json=? WHERE user_id=? AND plan_id=?", raw, f.user.ID, p.PlanID); err != nil {
		t.Fatal(err)
	}
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "apply", PlanID: p.PlanID, Batch: b}, 409)
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "undo", PlanID: p.PlanID}, 409)
	f.total("codex", 100)
}

func TestReconcileCodexApprovedCorrectionAndRecovery(t *testing.T) {
	for _, tc := range []struct{ old, next, requests, extra int64 }{
		{140, 120, 2, 0}, {165, 145, 3, 0}, {140, 120, 2, 5}, {165, 145, 3, 5},
	} {
		f := reconciliationDevice(t, User{})
		other := independentDevice(t, f.user)
		old := f.row("codex", "gpt", tc.old, 1, syncagg.ScopeDeviceLocal)
		old.Requests = 3
		next := old
		next.Miss, next.Requests, next.Revision = tc.next+tc.extra, tc.requests, 2
		if tc.extra > 0 {
			next.Requests++
		}
		f.send("PUT", "batch", f.batch(old), 200)
		foreign := other.row("codex", "gpt", tc.old, 1, syncagg.ScopeDeviceLocal)
		foreign.Requests = 3
		other.send("PUT", "batch", other.batch(foreign), 200)
		b := f.batch(next)
		proof := syncagg.CodexProof{ID: strings.Repeat("a", 64), Date: old.Date, Vendor: old.Vendor, Model: old.Model, Reason: "codex-mixed-overlap", FromVersion: 1, ToVersion: 4,
			Anchor: syncagg.CodexAmounts{Miss: 100}, NextTotal: syncagg.CodexAmounts{Miss: tc.next}, Standalone: syncagg.CodexAmounts{Miss: 20, Requests: 1},
			Before: syncagg.CodexAmounts{Miss: tc.old - 120, Requests: 1}, After: syncagg.CodexAmounts{Miss: tc.next - 120, Requests: tc.requests - 2}}
		proof.Bind(f.user.SourceHMACKey, old, next)
		b.CodexReceipts = []string{proof.ID}
		f.send("PUT", "batch", b, 409)
		f.reconcile("plan", "", b, "blocked")
		req := syncagg.ReconcileRequest{Action: "plan", Batch: b, Codex: []syncagg.CodexProof{proof}}
		check := func(want string) syncagg.ReconcileResult {
			w := f.send("POST", "reconcile", req, 200)
			var r syncagg.ReconcileResult
			if json.Unmarshal(w.Body.Bytes(), &r) != nil || !r.Verify(req, f.dev.PublicID, f.user.SourceHMACKey) || r.Status != want {
				t.Fatalf("unexpected %s response %s (want %s)", req.Action, r.Status, want)
			}
			return r
		}
		p := check("ready")
		f.total("codex", tc.old*2)
		altered := proof
		altered.NextTotal.Miss++
		req.Codex = []syncagg.CodexProof{altered}
		f.send("POST", "reconcile", req, 400)
		req.Codex = []syncagg.CodexProof{proof}
		req.Action, req.PlanID = "apply", p.PlanID
		check("applied")
		check("applied")
		f.total("codex", tc.old+next.Miss)
		// An older writer cannot resurrect the duplicate or claim a
		// second withdrawal by moving the same proof to a new revision.
		old.Revision = 3
		old.Requests = max(old.Requests, next.Requests)
		f.send("PUT", "batch", f.batch(old), 409)
		if tc.extra == 0 {
			f.reconcile("undo", p.PlanID, syncagg.Batch{}, "reverted")
			f.total("codex", tc.old*2)
			req.Action, req.PlanID, req.Batch.IdempotencyKey = "plan", "", uniqueID(t)
			check("blocked")
		} else {
			next.Miss += 3
			next.Requests++
			next.Revision++
			growth := f.batch(next)
			growth.CodexReceipts = b.CodexReceipts
			f.send("PUT", "batch", growth, 200)
			f.total("codex", tc.old+next.Miss)
			f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "undo", PlanID: p.PlanID}, 409)
		}
	}
}

func TestReconcileCodexExactFullWithdrawal(t *testing.T) {
	f := reconciliationDevice(t, User{})
	old := f.row("codex", "only", 20, 1, syncagg.ScopeDeviceLocal)
	old.Requests = 1
	f.send("PUT", "batch", f.batch(old), 200)
	p := syncagg.CodexProof{ID: strings.Repeat("e", 64), Reason: "codex-mixed-overlap", FromVersion: 1, ToVersion: 4, Date: old.Date, Vendor: old.Vendor, Model: old.Model, Before: syncagg.CodexAmounts{Miss: 20, Requests: 1}, Anchor: syncagg.CodexAmounts{Miss: 100}, NextTotal: syncagg.CodexAmounts{Miss: 120}, Standalone: syncagg.CodexAmounts{Miss: 20, Requests: 1}, WithdrawRevision: 2}
	p.Bind(f.user.SourceHMACKey, old, syncagg.DailyModel{})
	req := syncagg.ReconcileRequest{Action: "plan", Batch: f.batch(), Withdraw: []syncagg.CodexWithdrawal{p.Withdrawal()}}
	req.Batch.CodexReceipts = []string{p.ID}
	send := func(status string) syncagg.ReconcileResult {
		w := f.send("POST", "reconcile", req, 200)
		var r syncagg.ReconcileResult
		if json.Unmarshal(w.Body.Bytes(), &r) != nil || !r.Verify(req, f.dev.PublicID, f.user.SourceHMACKey) || r.Status != status {
			t.Fatalf("invalid %q result for %s, want %s", r.Status, req.Action, status)
		}
		return r
	}
	send("blocked")
	req.Codex = []syncagg.CodexProof{p}
	plan := send("ready")
	if len(plan.Changes[0].After) > 0 {
		t.Fatal("invented a zero row")
	}
	req.Action, req.PlanID = "apply", plan.PlanID
	send("applied")
	rows, err := f.st.ListUsage(t.Context(), f.user.ID, old.Date, old.Date)
	if err != nil || len(rows) > 0 {
		t.Fatal("whole duplicate not withdrawn")
	}
	old.Revision++
	f.send("PUT", "batch", f.batch(old), 409)
	f.reconcile("undo", plan.PlanID, syncagg.Batch{}, "reverted")
	f.total("codex", 20)
}

func TestReconcileCodexRevisionChainAfterRePair(t *testing.T) {
	for _, priorApplied := range []bool{false, true} {
		f := reconciliationDevice(t, User{})
		binding := strings.Repeat("8", 64)
		f.binding = binding
		if _, err := f.st.bindSource(t.Context(), f.dev, binding, ""); err != nil {
			t.Fatal(err)
		}
		old := f.row("codex", "gpt", 165, 1, syncagg.ScopeDeviceLocal)
		old.Output, old.Requests = 12, 3
		f.send("PUT", "batch", f.batch(old), 200)
		prior := syncagg.CodexProof{ID: strings.Repeat("1", 64), Date: old.Date, Vendor: old.Vendor, Model: old.Model, FromVersion: 1, ToVersion: 2, Reason: "codex-inclusive-output", Inclusive: true, Anchor: syncagg.CodexAmounts{Miss: 100}, NextTotal: syncagg.CodexAmounts{Miss: 145, Output: 10, Reasoning: 2}, Before: syncagg.CodexAmounts{Miss: 45, Output: 12, Reasoning: 2, Requests: 1}, After: syncagg.CodexAmounts{Miss: 45, Output: 10, Reasoning: 2, Requests: 1}}
		apply := func(proof syncagg.CodexProof, next syncagg.DailyModel, receipts []string) {
			proof.Bind(f.user.SourceHMACKey, old, next)
			b := f.batch(next)
			b.CodexReceipts = receipts
			req := syncagg.ReconcileRequest{Action: "plan", Batch: b, Codex: []syncagg.CodexProof{proof}}
			var result syncagg.ReconcileResult
			w := f.send("POST", "reconcile", req, 200)
			if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Status != "ready" || !result.Verify(req, f.dev.PublicID, f.user.SourceHMACKey) {
				t.Fatal("invalid ledger chain plan")
			}
			req.Action, req.PlanID = "apply", result.PlanID
			f.send("POST", "reconcile", req, 200)
			old = next
		}
		next := old
		next.Output, next.Revision = 10, 2
		if priorApplied {
			apply(prior, next, []string{prior.ID})
		}
		g := reconciliationDevice(t, f.user)
		if err := f.st.RevokeDevice(t.Context(), f.user.ID, f.dev.PublicID); err != nil {
			t.Fatal(err)
		}
		if id, err := f.st.bindSource(t.Context(), g.dev, binding, ""); err != nil || id != f.dev.PublicID {
			t.Fatal("logical source not recovered")
		}
		f.token = g.token
		next.Miss, next.Revision = 145, 3
		final := syncagg.CodexProof{ID: strings.Repeat("2", 64), Date: old.Date, Vendor: old.Vendor, Model: old.Model, FromVersion: 2, ToVersion: 4, Reason: "codex-mixed-overlap", Inclusive: true, Anchor: prior.Anchor, NextTotal: prior.NextTotal, Before: prior.After, After: syncagg.CodexAmounts{Miss: 25, Output: 10, Reasoning: 2, Requests: 1}, Standalone: syncagg.CodexAmounts{Miss: 20, Requests: 1}, PriorID: prior.ID, PriorBefore: prior.Before}
		apply(final, next, []string{prior.ID, final.ID})
		f.total("codex", 155)
		var n int
		if err := f.st.db.QueryRow("SELECT COUNT(*) FROM usage_codex_proofs WHERE user_id=?", f.user.ID).Scan(&n); err != nil || n != 2 {
			t.Fatal("missing or duplicated receipts")
		}
	}
}

func TestReconcileRequiresEnrolledLedgerBinding(t *testing.T) {
	f := reconciliationDevice(t, User{})
	old := f.row("codex", "previous", 100, 1, syncagg.ScopeDeviceLocal)
	next := f.row("codex", "current", 100, 2, syncagg.ScopeDeviceLocal)
	f.send("PUT", "batch", f.batch(old), 200)
	b := f.batch(next)
	p := f.reconcile("plan", "", b, "ready")
	id := strings.Repeat("3", 64)
	if _, err := f.st.bindSource(t.Context(), f.dev, id, ""); err != nil {
		t.Fatal(err)
	}
	req := syncagg.ReconcileRequest{Action: "apply", Batch: b, PlanID: p.PlanID}
	f.send("POST", "reconcile", req, 403)
	f.binding = strings.Repeat("9", 64)
	f.send("POST", "reconcile", req, 403)
	f.binding = id
	f.reconcile("apply", p.PlanID, b, "applied")
}
