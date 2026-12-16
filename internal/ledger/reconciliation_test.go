package ledger

import (
	"errors"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func TestCursorExportBoundMonotoneAndIdempotent(t *testing.T) {
	l := openTest(t)
	var rows []event.UsageEvent
	for _, stamp := range []time.Time{at(1), at(1).Add(time.Minute), at(1).Add(2 * time.Minute), at(2), at(4)} {
		rows = append(rows, event.UsageEvent{Source: "cursor", Model: "grok-bot-automation", Timestamp: stamp, Miss: 90, CacheRead: 9, Output: 1, SkipRequest: true, Derivation: event.DeriveProviderAPI, Provenance: "cursor_dashboard_csv"})
	}
	if err := l.NoteCoveredWindow("cursor", "2026-10-01", "2026-10-01", rows[:3]); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Hour).AddDate(1, 0, 0)
	if _, err := l.ImportCursorExport(rows, now, true); !errors.Is(err, ErrExportMismatch) {
		t.Fatalf("unlinked %v", err)
	}
	for k, v := range map[string]string{cursorSubjectKey: "account", cursorDecisionSubjectKey: "account", cursorDecisionKey: "confirmed"} {
		if err := l.SetMeta(k, v); err != nil {
			t.Fatal(err)
		}
	}
	check := func(n int64) {
		got, ok, err := l.ChainedRetainedEvents("cursor")
		if err != nil || !ok || tokensOf(got) != n {
			t.Fatalf("expected %d got %d err %v", n, tokensOf(got), err)
		}
	}
	r, err := l.ImportCursorExport(rows, now, false)
	if err != nil || r.Added != 2 || r.Matched != 3 || r.Tokens != 200 {
		t.Fatalf("%+v %v", r, err)
	}
	check(300)
	for _, bad := range [][]event.UsageEvent{rows[1:], append(append([]event.UsageEvent{}, rows...), rows[0]), rows[3:]} {
		if _, err := l.ImportCursorExport(bad, now, true); err == nil {
			t.Fatal("unsafe import")
		}
	}
	check(300)
	for i := 0; i < 2; i++ {
		r, err = l.ImportCursorExport(rows, now, true)
		if err != nil || r.Added != 2*(1-i) {
			t.Fatalf("%d %+v %v", i, r, err)
		}
		check(500)
	}
	if a, err := l.AuditedWindows("cursor", "2026-10-02"); err != nil || len(a) != 0 {
		t.Fatal("CSV certified a gap")
	}
	if err := l.NoteAuditedWindow("cursor", WindowAudit{From: "2026-10-02", To: "2026-10-02", Validation: "ok"}, now.Add(time.Hour), nil); !errors.Is(err, ErrObservationRegression) {
		t.Fatalf("regression: %v", err)
	}
	check(500)
	rows[4].Output++
	if _, err := l.ImportCursorExport(rows, now, true); !errors.Is(err, ErrExportMismatch) {
		t.Fatalf("changed component: %v", err)
	}
	check(500)
}

func TestGrokResumeEvidenceSurvivesReplay(t *testing.T) {
	l := openTest(t)
	var rows []event.UsageEvent
	for _, id := range []string{"parent", "child", "grandchild", "unrelated", "different"} {
		e := ev("grok", id, id+":prompt", 79)
		if id == "different" {
			e.Timestamp = e.Timestamp.Add(time.Second)
		}
		rows = append(rows, e)
	}
	links := map[string]string{"child": "parent", "grandchild": "child", "different": "child"}
	for i := 0; i < 2; i++ {
		if err := l.CommitUsage(rows); err != nil {
			t.Fatal(err)
		}
		n, drop, err := l.ReconcileGrok(links)
		if err != nil || n != 2*(1-i) || drop != int64(n)*80 {
			t.Fatalf("n=%d drop=%d %v", n, drop, err)
		}
		visible, err := l.WithoutGrokReplays(append([]event.UsageEvent{}, rows...))
		if err != nil || len(visible) != 3 || tokensOf(visible) != 240 {
			t.Fatal("index replay double counted")
		}
		retained, err := l.Unseen(nil)
		if err != nil || tokensOf(retained) != 240 {
			t.Fatal("ledger revived old usage")
		}
		if _, delta, ok, err := l.CorrectionPermit(); err != nil || !ok || delta != 160 {
			t.Fatalf("permit %d %v", delta, err)
		}
	}
}

func TestGrokReplayOlderWriterAndRevert(t *testing.T) {
	l := openTest(t)
	a, b := ev("grok", "parent", "parent:p", 99), ev("grok", "child", "child:p", 99)
	links := map[string]string{"child": "parent"}
	if err := l.CommitUsage([]event.UsageEvent{a, b}); err != nil {
		t.Fatal(err)
	}
	if n, _, err := l.ReconcileGrok(links); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	id, _ := Key(b)
	if _, err := l.db.Exec("UPDATE facts SET miss=99,payload_hash='obsolete' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.Revert(id, "restore"); err != nil || !ok {
		t.Fatal("older writer overwrote correction", err)
	}
	if n, _, err := l.ReconcileGrok(links); err != nil || n != 0 {
		t.Fatal("reverted correction re-applied", n, err)
	}
	visible, err := l.Unseen(nil)
	if err != nil || tokensOf(visible) != 200 {
		t.Fatal("reverted total", err)
	}
}

func TestCursorInitialLinkCannotClaimSnapshots(t *testing.T) {
	l := openTest(t)
	if err := l.SetMeta(cursorSubjectKey, "fresh"); err != nil {
		t.Fatal(err)
	}
	rows := []event.UsageEvent{{Source: "cursor", Timestamp: at(1), Miss: 4, Quality: event.QualityAuthoritative, Derivation: event.DeriveProviderAPI, SkipRequest: true}}
	if err := l.SaveObservation("cursor", "verified_snapshot", "retained", at(2), rows); err != nil {
		t.Fatal(err)
	}
	if err := l.CommitCursorLink(CursorLink{Subject: "fresh", Decision: "confirmed", At: at(3), Initial: true}); !errors.Is(err, ErrCursorHistoryHeld) {
		t.Fatal("snapshot adopted by fresh connect", err)
	}
}
