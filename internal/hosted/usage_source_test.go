package hosted

import (
	"errors"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestUsageSourcePreservesLedgerAcrossPairings(t *testing.T) {
	ctx := t.Context()
	s, u, d, b := syncFixture(t)
	key, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	b.DailyModelUsage[0].SourceKeyHash, _ = syncagg.SourceKeyHash(u.SourceHMACKey, "codex", syncagg.ScopeDeviceLocal, d.PublicID)
	if err := s.SyncBatch(ctx, u.ID, d.ID, b); err != nil {
		t.Fatal(err)
	}
	if got, err := s.bindSource(ctx, d, key, ""); err != nil || got != d.PublicID {
		t.Fatal(got, err)
	}
	if err := s.RevokeDevice(ctx, u.ID, d.PublicID); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncBatch(ctx, u.ID, d.ID, b); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked retry", err)
	}
	next, _, _ := s.InsertDevice(ctx, u.ID, DeviceMeta{})
	if _, err := s.bindSource(ctx, next, other, ""); !errors.Is(err, errSourceChoice) {
		t.Fatal("silent new source", err)
	}
	got, err := s.bindSource(ctx, next, key, "")
	if err != nil || got != d.PublicID {
		t.Fatal(got, err)
	}
	if _, err := s.bindSource(ctx, next, other, "new"); !errors.Is(err, errSourceConflict) {
		t.Fatal("rebind", err)
	}
	dev, err := s.usageDevice(ctx, next)
	if err != nil || dev.ID != d.ID || dev.writer() != next.ID || !validBatchOwner(b, dev, u) {
		t.Fatal("bad alias", dev, err)
	}
	if err := s.syncAuthorized(ctx, u.ID, next, b, key); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("stale writer", err)
	}
	for i := 0; i < 2; i++ {
		if err := s.syncAuthorized(ctx, u.ID, dev, b, key); err != nil {
			t.Fatal(err)
		}
		b.IdempotencyKey = uniqueID(t)
		b.DailyModelUsage[0].Revision++
		b.DailyModelUsage[0].Miss++
	}
	var count, amount int
	if err := s.db.QueryRow("SELECT COUNT(*), SUM(miss) FROM usage_daily_model WHERE user_id=?", u.ID).Scan(&count, &amount); err != nil || count != 1 || amount != 11 {
		t.Fatal(count, amount, err)
	}
	second, _, _ := s.InsertDevice(ctx, u.ID, DeviceMeta{})
	if got, err := s.bindSource(ctx, second, other, "new"); err != nil || got != second.PublicID {
		t.Fatal("distinct ledger", err)
	}
	_, u2, d2, _ := syncFixture(t)
	if got, err := s.bindSource(ctx, d2, key, ""); err != nil || got != d2.PublicID || u.ID == u2.ID {
		t.Fatal("unrelated account", err)
	}
	if err := s.DeleteUsage(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if a, e := s.usageDevice(ctx, next); e != nil || a.ID != d.ID {
		t.Fatal("forgot alias after clearing usage", e)
	}
	if err := s.DeleteAccount(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM usage_source_devices WHERE user_id=?", u.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
func TestUsageSourceLegacyRequiresExplicitRevokedOwner(t *testing.T) {
	ctx := t.Context()
	s, u, d, b := syncFixture(t)
	if err := s.SyncBatch(ctx, u.ID, d.ID, b); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("c", 64)
	next, _, _ := s.InsertDevice(ctx, u.ID, DeviceMeta{})
	if _, err := s.bindSource(ctx, next, key, d.PublicID); !errors.Is(err, errSourceConflict) {
		t.Fatal("active", err)
	}
	if err := s.RevokeDevice(ctx, u.ID, d.PublicID); err != nil {
		t.Fatal(err)
	}
	_, _, alien, _ := syncFixture(t)
	if _, err := s.bindSource(ctx, alien, key, d.PublicID); !errors.Is(err, errSourceConflict) {
		t.Fatal("cross-user", err)
	}
	if _, err := s.bindSource(ctx, next, key, ""); !errors.Is(err, errSourceChoice) {
		t.Fatal("no silent adoption", err)
	}
	if got, err := s.bindSource(ctx, next, key, d.PublicID); err != nil || got != d.PublicID {
		t.Fatal(got, err)
	}
}

func TestSourceRecoveryRotatesBindingAndPreservesWithdrawals(t *testing.T) {
	ctx := t.Context()
	s, u, d, b := syncFixture(t)
	old, fresh := strings.Repeat("7", 64), strings.Repeat("8", 64)
	if _, err := s.bindSource(ctx, d, old, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO usage_retired_keys (user_id,device_id,source_scope,tool,source_key_hash,date,vendor,model,plan_id,actor_device_id,revision) VALUES (?,?,?,?,?,?,?,?,?,?,?)`, u.ID, d.ID, "device_local", "codex", b.DailyModelUsage[0].SourceKeyHash, "2026-10-03", "openai", "gpt", uniqueID(t), d.ID, 3); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeDevice(ctx, u.ID, d.PublicID); err != nil {
		t.Fatal(err)
	}
	next, _, _ := s.InsertDevice(ctx, u.ID, DeviceMeta{})
	opts, err := s.usageSourceOptions(ctx, u.ID)
	if err != nil || len(opts) != 1 || opts[0].ID != d.PublicID {
		t.Fatal(opts, err)
	}
	if _, err := s.bindSource(ctx, next, fresh, ""); !errors.Is(err, errSourceChoice) {
		t.Fatal("missing withdrawal", err)
	}
	if id, err := s.bindSource(ctx, next, fresh, d.PublicID); err != nil || id != d.PublicID {
		t.Fatal("recovery", err)
	}
	stale, _, _ := s.InsertDevice(ctx, u.ID, DeviceMeta{})
	if _, err := s.bindSource(ctx, stale, old, ""); !errors.Is(err, errSourceChoice) {
		t.Fatal("old backup revived", err)
	}
	if _, err := s.bindSource(ctx, stale, old, d.PublicID); !errors.Is(err, errSourceConflict) {
		t.Fatal("active replacement", err)
	}
}

func TestLegacyRePairCannotCreateSecondCopy(t *testing.T) {
	f := reconciliationDevice(t, User{})
	r := f.row("codex", "gpt", 25, 1, syncagg.ScopeDeviceLocal)
	f.send("PUT", "batch", f.batch(r), 200)
	g := reconciliationDevice(t, f.user)
	copy := g.row("codex", "gpt", 25, 2, syncagg.ScopeDeviceLocal)
	if w := g.send("PUT", "batch", g.batch(copy), 409); w.Header().Get("X-WhereToken-Usage-Source") != "required" {
		t.Fatal("missing recovery instruction")
	}
	r.Revision++
	r.Miss++
	f.send("PUT", "batch", f.batch(r), 200)
	rows, err := f.st.ListUsage(t.Context(), f.user.ID, r.Date, r.Date)
	if err != nil || len(rows) != 1 || rows[0].Miss != 26 {
		t.Fatal(len(rows), err)
	}
}

func TestUsageSourceConcurrentEnrollmentUsesOneCanonicalDevice(t *testing.T) {
	ctx := t.Context()
	s, u, d, _ := syncFixture(t)
	key := strings.Repeat("f", 64)
	const n = 12
	start := make(chan struct{})
	type result struct {
		id  string
		err error
	}
	out := make(chan result, n)
	for i := 0; i < n; i++ {
		dev := d
		if i > 0 {
			var e error
			dev, _, e = s.InsertDevice(ctx, u.ID, DeviceMeta{})
			if e != nil {
				t.Fatal(e)
			}
		}
		go func() { <-start; id, e := s.bindSource(ctx, dev, key, ""); out <- result{id, e} }()
	}
	close(start)
	var first string
	for range n {
		got := <-out
		if got.err != nil || got.id == "" || first != "" && first != got.id {
			t.Fatal("inconsistent source", got.err)
		}
		first = got.id
	}
}

func TestSourceRecoveryAfterWithdrawingLastFixture(t *testing.T) {
	ctx := t.Context()
	s, u, d, b := syncFixture(t)
	_, err := s.db.Exec(`INSERT INTO usage_history_repairs(user_id,device_id,tool,date,source_key_hash,repair_id,reason,before_json,stored_json,reported_json,applied_at) VALUES (?,?, 'grok','2020-01-02',?,REPEAT('d',64),'withdraw_fixture','[]','[]','[]',NOW())`, u.ID, d.ID, b.DailyModelUsage[0].SourceKeyHash)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RevokeDevice(ctx, u.ID, d.PublicID); err != nil {
		t.Fatal(err)
	}
	next, _, err := s.InsertDevice(ctx, u.ID, DeviceMeta{})
	if err != nil {
		t.Fatal(err)
	}
	opts, err := s.usageSourceOptions(ctx, u.ID)
	if err != nil || len(opts) != 1 || opts[0].ID != d.PublicID || opts[0].From != "2020-01-02" {
		t.Fatal("repair history missing", opts, err)
	}
	key := strings.Repeat("e", 64)
	if _, err = s.bindSource(ctx, next, key, ""); !errors.Is(err, errSourceChoice) {
		t.Fatal("silent new source", err)
	}
	if got, err := s.bindSource(ctx, next, key, d.PublicID); err != nil || got != d.PublicID {
		t.Fatal("explicit resume failed", err)
	}
	if _, err = s.db.Exec("UPDATE usage_history_repairs SET reverted_at=NOW() WHERE user_id=?", u.ID); err != nil {
		t.Fatal(err)
	}
	if opts, err = s.usageSourceOptions(ctx, u.ID); err != nil || len(opts) != 0 {
		t.Fatal("reverted repair still listed", opts, err)
	}
}
