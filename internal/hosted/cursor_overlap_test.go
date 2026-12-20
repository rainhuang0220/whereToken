package hosted

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

// Create a historical overlap directly. Current writers must never create
// the duplicate that the explicit migration reviews.
func seedLegacyCursorAccount(t *testing.T, f reconcileFixture, row syncagg.DailyModel) {
	t.Helper()
	ctx := t.Context()
	if err := f.st.withUserTx(ctx, f.user.ID, func(tx *sql.Tx) error {
		return insertUsage(ctx, tx, f.user.ID, f.dev.ID, row, f.st.clock())
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCursorLocalFallbackCannotDuplicateAccount(t *testing.T) {
	for _, derivation := range []string{event.DeriveRaw, event.DeriveRetained} {
		t.Run(derivation, func(t *testing.T) {
			owner := reconciliationDevice(t, User{})
			peer := independentDevice(t, owner.user)
			global := owner.row("cursor", "provider", 100, 1, syncagg.ScopeAccountGlobal)
			global.Derivation = event.DeriveProviderAPI
			owner.send("PUT", "batch", owner.batch(global), 200)
			for _, f := range []reconcileFixture{owner, peer} {
				local := f.row("cursor", "local", 0, 2, syncagg.ScopeDeviceLocal)
				local.Requests, local.UserTurns = 4, 2
				f.send("PUT", "batch", f.batch(local), 200)
				local.Output = 1
				local.Revision++
				local.Derivation = derivation
				b := f.batch(local)
				f.send("PUT", "batch", b, 409)
				f.reconcile("plan", "", b, "blocked")
				f.total("cursor", 100)
			}
		})
	}
	f := reconciliationDevice(t, User{})
	local := f.row("cursor", "bubble", 1, 1, syncagg.ScopeDeviceLocal)
	global := f.row("cursor", "account", 10, 1, syncagg.ScopeAccountGlobal)
	global.Derivation = event.DeriveProviderAPI
	f.send("PUT", "batch", f.batch(local, global), 409)
	f.reconcile("plan", "", f.batch(local, global), "blocked")
	f.total("cursor", 0)
}

func TestCursorGlobalCannotDuplicateAnotherDevicesFallback(t *testing.T) {
	for _, derivation := range []string{event.DeriveRaw, event.DeriveRetained} {
		t.Run(derivation, func(t *testing.T) {
			owner := reconciliationDevice(t, User{})
			peer := independentDevice(t, owner.user)
			local := owner.row("cursor", "bubble", 0, 1, syncagg.ScopeDeviceLocal)
			local.CacheRead = 100
			local.Derivation = derivation
			owner.send("PUT", "batch", owner.batch(local), 200)
			account := peer.row("cursor", "provider", 100, 2, syncagg.ScopeAccountGlobal)
			account.Derivation = event.DeriveProviderAPI
			b := peer.batch(account)
			peer.send("PUT", "batch", b, 409)
			blocked := peer.reconcile("plan", "", b, "blocked")
			if len(blocked.Changes) != 1 || len(blocked.Changes[0].Before) != 0 {
				t.Fatal("other device rows disclosed")
			}
			peer.total("cursor", 100)
			// An unrelated date and another user are unaffected.
			tomorrow := account
			tomorrow.Date = "2026-11-03"
			peer.send("PUT", "batch", peer.batch(tomorrow), 200)
			otherUser := reconciliationDevice(t, User{})
			otherUser.send("PUT", "batch", otherUser.batch(account), 200)
		})
	}
}

func TestCursorAccountRekeyKeepsLocalCounters(t *testing.T) {
	f := reconciliationDevice(t, User{})
	peer := independentDevice(t, f.user)
	local := f.row("cursor", "bubble", 0, 7, syncagg.ScopeDeviceLocal)
	local.Requests, local.UserTurns = 21, 12
	other := peer.row("cursor", "other", 0, 7, syncagg.ScopeDeviceLocal)
	other.Requests, other.UserTurns = 7, 1
	old := f.row("cursor", "prior", 100, 1, syncagg.ScopeAccountGlobal)
	old.Derivation = event.DeriveProviderAPI
	old.CacheRead = 200
	zero := f.row("cursor", "quiet", 0, 8, syncagg.ScopeAccountGlobal)
	zero.Derivation = event.DeriveProviderAPI
	f.send("PUT", "batch", f.batch(local, old, zero), 200)
	peer.send("PUT", "batch", peer.batch(other), 200)
	check := func(want syncagg.DailyModel) {
		t.Helper()
		rows, err := f.st.ListUsage(t.Context(), f.user.ID, old.Date, old.Date)
		if err != nil || len(rows) != 4 {
			t.Fatal("row count", len(rows), err)
		}
		current := indexUsage(rows)
		for _, r := range []syncagg.DailyModel{want, local, other, zero} {
			if current[keyOf(r)] != r {
				t.Fatal("unexpected change to account or local request counters")
			}
		}
	}
	next := old
	next.Model, next.Revision = "current", 2
	bad := next
	bad.Miss--
	bad.CacheRead++
	f.reconcile("plan", "", f.batch(bad), "blocked")
	peer.reconcile("plan", "", peer.batch(next), "blocked")
	b := f.batch(next)
	f.send("PUT", "batch", b, 409)
	p := f.reconcile("plan", "", b, "ready")
	if len(p.Changes) != 1 || p.Changes[0].Reason != "model_rekey" || len(p.Changes[0].Before) != 1 || p.Changes[0].Before[0] != old {
		t.Fatal("non-account row in review")
	}
	f.reconcile("apply", p.PlanID, b, "applied")
	f.reconcile("apply", p.PlanID, b, "applied")
	check(next)
	local.Requests++
	local.Revision++
	f.send("PUT", "batch", f.batch(local), 200)
	f.reconcile("undo", p.PlanID, syncagg.Batch{}, "reverted")
	check(old)
}

func TestCursorScopeUndoRejectsNewAccountOverlap(t *testing.T) {
	f := reconciliationDevice(t, User{})
	local := f.row("cursor", "provider", 100, 1, syncagg.ScopeDeviceLocal)
	local.Derivation = event.DeriveRetained
	f.send("PUT", "batch", f.batch(local), 200)
	global := f.row("cursor", "provider", 100, 2, syncagg.ScopeAccountGlobal)
	global.Derivation = event.DeriveProviderAPI
	b := f.batch(global)
	plan := f.reconcile("plan", "", b, "ready")
	f.reconcile("apply", plan.PlanID, b, "applied")
	another := global
	another.SourceKeyHash = strings.Repeat("b", 64)
	f.send("PUT", "batch", f.batch(another), 200)
	f.send("POST", "reconcile", syncagg.ReconcileRequest{Action: "undo", PlanID: plan.PlanID}, 409)
	f.total("cursor", 200)
}

func TestCursorZeroRowStillGuardsSubmittedKey(t *testing.T) {
	f := reconciliationDevice(t, User{})
	quiet := f.row("cursor", "known", 0, 5, syncagg.ScopeAccountGlobal)
	quiet.Derivation = event.DeriveProviderAPI
	f.send("PUT", "batch", f.batch(quiet), 200)
	stale := quiet
	stale.Revision, stale.Output = 4, 15
	f.send("PUT", "batch", f.batch(stale), 409)
	stale.Revision = 6
	f.send("PUT", "batch", f.batch(stale), 200)
	f.total("cursor", 15)
}

func TestCursorConcurrentFallbackAndAccount(t *testing.T) {
	a := reconciliationDevice(t, User{})
	b := independentDevice(t, a.user)
	local := a.row("cursor", "local", 100, 1, syncagg.ScopeDeviceLocal)
	account := b.row("cursor", "global", 100, 1, syncagg.ScopeAccountGlobal)
	account.Derivation = event.DeriveProviderAPI
	done := make(chan error, 2)
	for f, r := range map[int64]syncagg.DailyModel{a.dev.ID: local, b.dev.ID: account} {
		go func() { done <- a.st.ApplyUsage(t.Context(), a.user.ID, f, []syncagg.DailyModel{r}) }()
	}
	first, second := <-done, <-done
	if first != nil {
		first, second = second, first
	}
	if first != nil || second != errReconciliationRequired {
		t.Fatal(first, second)
	}
	a.total("cursor", 100)
}
