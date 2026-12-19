package ledger

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func TestCodexEvidenceTracksLatestLedgerWithoutLeakingKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.db")
	lg, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	rows := applyMixedFixture(t, lg, "private-transcript")
	read := func(want int) CodexCorrection {
		t.Helper()
		ro, err := OpenReadOnly(path)
		if err != nil {
			t.Fatal(err)
		}
		defer ro.Close()
		items, err := ro.ActiveCodexCorrections(time.UTC)
		if err != nil || len(items) != want {
			t.Fatal(items, err)
		}
		if want == 0 {
			return CodexCorrection{}
		}
		b, err := json.Marshal(items)
		if err != nil || strings.Contains(string(b), "private-transcript") {
			t.Fatal("unsafe proof export")
		}
		return items[0]
	}
	first := read(1)
	if first.Before.Miss != 20 || first.Before.Requests != 1 || first.After != (CodexAmounts{}) || first.Current.Miss != 120 || first.Current.Requests != 2 || first.Anchor.Miss != 100 || first.NextTotal.Miss != 120 || first.Standalone.Miss != 20 || first.Standalone.Requests != 1 || first.Reason != mixedReason || first.FromVersion != 1 || first.ToVersion != 4 || first.Date != "1970-01-01" || len(first.ID) != 64 {
		t.Fatal(first)
	}
	if err := lg.ClearCorrectionPermit(); err != nil {
		t.Fatal(err)
	}
	if err := lg.CommitUsage([]event.UsageEvent{{Source: "codex", SessionID: "other", RequestID: "4", Miss: 8, Timestamp: time.Unix(105, 0)}}); err != nil {
		t.Fatal(err)
	}
	next := read(1)
	if next.ID != first.ID || next.Current.Miss != 128 || next.Current.Requests != 3 {
		t.Fatal(next)
	}
	if _, err := lg.db.Exec("DELETE FROM codex_revision_evidence"); err != nil {
		t.Fatal(err)
	}
	read(0)
	if err := lg.ReconcileCodex(rows, true); err != nil {
		t.Fatal(err)
	}
	if read(1) != next {
		t.Fatal("backfill changed evidence")
	}
	if ok, err := lg.UndoMixedCorrection(first.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	read(0)
}

func TestCodexEvidenceRejectsDamagedOrUnavailableWitnesses(t *testing.T) {
	for _, q := range []string{
		"UPDATE codex_revision_evidence SET proof=X'00'",
		"UPDATE revisions SET prev_output=7",
		"UPDATE facts SET miss=30 WHERE request_key='2'",
		"INSERT INTO omissions(id,reason) SELECT id,'reread' FROM facts WHERE request_key='2'",
		"INSERT INTO omissions(id,reason) SELECT id,'reread' FROM facts WHERE request_key='3'",
		"INSERT INTO codex_mixed_pending VALUES('pending')",
	} {
		t.Run(q, func(t *testing.T) {
			lg, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer lg.Close()
			applyMixedFixture(t, lg, "test")
			if _, err := lg.db.Exec(q); err != nil {
				t.Fatal(err)
			}
			rows, err := lg.ActiveCodexCorrections(time.UTC)
			if len(rows) != 0 {
				t.Fatal(rows, err)
			}
		})
	}
}

func TestCodexEvidenceExpiresWithLaterRevisionOrWitnessChange(t *testing.T) {
	for _, req := range []int{0, 1, 2} {
		lg, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
		if err != nil {
			t.Fatal(err)
		}
		rows := applyMixedFixture(t, lg, "private")
		e := rows[req]
		e.SkipRequest = false
		e.Derivation = event.DeriveDerived
		e.Miss++
		if ok, err := lg.Correct(e, "reviewed", 5); err != nil || !ok {
			t.Fatal(ok, err)
		}
		id, _ := Key(e)
		if ok, err := lg.Revert(id, "undo-review"); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if proofs, err := lg.ActiveCodexCorrections(time.UTC); err != nil || len(proofs) != 0 {
			t.Fatal("stale proof", proofs, err)
		}
		lg.Close()
	}
}

func TestCodexEvidenceRejectsUnsafeLabelsAndUnverifiedUpgrades(t *testing.T) {
	for _, label := range []string{"/private/path", "rollout-example", "sk-not-a-real-token", "free form text", "user@example.org"} {
		if safeCodexLabel(label) {
			t.Fatal("accepted free-form or sensitive label")
		}
	}
	path := filepath.Join(t.TempDir(), "ledger.db")
	lg, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := applyMixedFixture(t, lg, "test")
	if _, err := lg.db.Exec("DROP TABLE codex_revision_evidence"); err != nil {
		t.Fatal(err)
	}
	lg.Close()
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := ro.ActiveCodexCorrections(time.UTC); err != nil || len(p) != 0 {
		t.Fatal(p, err)
	}
	ro.Close()
	lg, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	if err := lg.ReconcileCodex(nil, true); err != nil {
		t.Fatal(err)
	}
	if p, err := lg.ActiveCodexCorrections(time.UTC); err != nil || len(p) != 0 {
		t.Fatal(p, err)
	}
	// A marker alone must never manufacture its missing counter origin.
	if err := lg.ReconcileCodex(rows[2:], true); err != nil {
		t.Fatal(err)
	}
	if p, err := lg.ActiveCodexCorrections(time.UTC); err != nil || len(p) != 0 {
		t.Fatal(p, err)
	}
	if err := lg.ReconcileCodex(rows, true); err != nil {
		t.Fatal(err)
	}
	if p, err := lg.ActiveCodexCorrections(time.UTC); err != nil || len(p) != 1 {
		t.Fatal(p, err)
	}
}

func TestCodexZeroCurrentNeedsCompleteGroup(t *testing.T) {
	lg, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	applyMixedFixture(t, lg, "private")
	// The final cumulative checkpoint is exactly at midnight here.
	loc := time.FixedZone("boundary", -102)
	if p, err := lg.ActiveCodexCorrections(loc); err != nil || len(p) != 1 || p[0].Current != (CodexAmounts{}) {
		t.Fatal(p, err)
	}
	e := event.UsageEvent{Source: "codex", SessionID: "other", RequestID: "req", Miss: 2, Timestamp: time.Unix(105, 0)}
	if err := lg.CommitUsage([]event.UsageEvent{e}); err != nil {
		t.Fatal(err)
	}
	id, _ := Key(e)
	if _, err := lg.db.Exec("INSERT INTO omissions(id,reason) VALUES(?,'reread')", id); err != nil {
		t.Fatal(err)
	}
	if p, err := lg.ActiveCodexCorrections(loc); err != nil || len(p) != 0 {
		t.Fatal("omitted fact masqueraded as an empty group", p, err)
	}
}
