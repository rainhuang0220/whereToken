package ledger

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func chainFixture(t *testing.T, lg *Ledger) (CodexCorrection, []event.UsageEvent) {
	rows := make([]event.UsageEvent, 3)
	for i := range rows {
		e := &rows[i]
		*e = event.UsageEvent{Source: "codex", SessionID: "test", RequestID: []string{"1", "2", "3"}[i], Timestamp: time.Unix(100+int64(i), 0), Miss: 20, Output: 3, Reasoning: 2, Quality: event.QualityAuthoritative, Derivation: event.DeriveDerived}
		d := event.CodexCounts{InputTokens: 20, OutputTokens: 3, ReasoningOutputTokens: 2, TotalTokens: 23}
		e.Codex = &event.CodexProof{Format: 4, Inclusive: true, Delta: d}
	}
	rows[0].Miss, rows[0].Output, rows[0].Reasoning = 100, 0, 0
	rows[0].Codex.First = true
	rows[0].Codex.Total = event.CodexCounts{InputTokens: 100, TotalTokens: 100}
	rows[0].Codex.Delta = rows[0].Codex.Total
	rows[1].Codex.Standalone = true
	rows[2].Codex.Total = event.CodexCounts{InputTokens: 120, OutputTokens: 3, ReasoningOutputTokens: 2, TotalTokens: 123}
	old := append([]event.UsageEvent(nil), rows...)
	old[2].Codex = nil
	old[2].Output += 2
	if err := lg.CommitUsage(old); err != nil {
		t.Fatal(err)
	}
	if err := lg.ReconcileCodex(rows, true); err != nil {
		t.Fatal(err)
	}
	first, err := lg.ActiveCodexCorrections(time.UTC)
	if err != nil || len(first) != 1 {
		t.Fatal(first, err)
	}
	rows[2].Codex.Mixed = 1
	rows[2].Miss, rows[2].Output, rows[2].Reasoning = 0, 0, 0
	rows[2].Derivation = event.CodexReplay
	rows[2].SkipRequest = true
	if err := lg.ReconcileCodex(rows, true); err != nil {
		t.Fatal(err)
	}
	return first[0], rows
}

func TestCodexChainedEvidence(t *testing.T) {
	for _, change := range []string{"two automatic revisions", "legacy index", "changed before", "missing prior", "unexpected prior", "damaged proof", "revert"} {
		t.Run(change, func(t *testing.T) {
			lg, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer lg.Close()
			first, rows := chainFixture(t, lg)
			active, err := lg.ActiveCodexCorrections(time.UTC)
			if err != nil || len(active) != 1 {
				t.Fatal(active, err)
			}
			switch change {
			case "legacy index":
				_, err = lg.db.Exec("DELETE FROM codex_revision_evidence")
			case "missing prior":
				_, err = lg.db.Exec("DELETE FROM revisions WHERE id=1")
			case "changed before":
				_, err = lg.db.Exec("UPDATE revisions SET prev_output=10 WHERE id=1")
			case "unexpected prior":
				_, err = lg.db.Exec("UPDATE revisions SET reason='custom' WHERE id=1")
			case "damaged proof":
				_, err = lg.db.Exec("UPDATE codex_revision_evidence SET proof=X'00' WHERE revision_id=1")
			case "revert":
				_, err = lg.UndoMixedCorrection(active[0].ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := lg.ReconcileCodex(rows, true); err != nil {
				t.Fatal(err)
			}
			got, err := lg.ActiveCodexCorrections(time.UTC)
			if change != "two automatic revisions" && change != "legacy index" {
				if len(got) != 0 {
					t.Fatalf("unexpected chain export %v", got)
				}
				return
			}
			if err != nil || len(got) != 1 {
				t.Fatal(got, err)
			}
			c := got[0]
			if c.ID != active[0].ID || c.PriorID != first.ID || c.PriorBefore != first.Before || c.PriorBefore.Output != 5 || c.Before.Output != 3 || c.After != (CodexAmounts{}) || c.Current.Miss != 120 || c.Current.Output != 3 || c.Current.Requests != 2 {
				t.Fatal(c)
			}
		})
	}
}

func TestCodexChainWithInheritedPrefix(t *testing.T) {
	lg, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	parent := event.UsageEvent{Source: "codex", SessionID: "parent", RequestID: "1", Timestamp: time.Unix(100, 0), Model: "gpt-5", Vendor: "openai", Miss: 20, CacheRead: 80, Output: 20, Reasoning: 5, Derivation: event.DeriveDerived}
	origin := event.CodexCounts{InputTokens: 100, CachedInputTokens: 80, OutputTokens: 20, ReasoningOutputTokens: 5, TotalTokens: 120}
	parent.Codex = &event.CodexProof{Format: 4, First: true, Inclusive: true, Total: origin, Delta: origin}
	child := parent
	child.SessionID, child.Timestamp = "child", time.Unix(200, 0)
	child.Miss, child.CacheRead, child.Output, child.Reasoning = 25, 85, 23, 6
	total := event.CodexCounts{InputTokens: 110, CachedInputTokens: 85, OutputTokens: 23, ReasoningOutputTokens: 6, TotalTokens: 133}
	last := event.CodexCounts{InputTokens: 10, CachedInputTokens: 5, OutputTokens: 3, ReasoningOutputTokens: 1, TotalTokens: 13}
	child.Codex = &event.CodexProof{Format: 4, First: true, Inclusive: true, Total: total, Delta: total, Last: last}
	old := child
	old.Output += old.Reasoning
	old.Codex = nil
	if err := lg.CommitUsage([]event.UsageEvent{old}); err != nil {
		t.Fatal(err)
	}
	if err := lg.ReconcileCodex([]event.UsageEvent{child}, true); err != nil {
		t.Fatal(err)
	}
	if err := lg.CommitUsage([]event.UsageEvent{parent}); err != nil {
		t.Fatal(err)
	}
	child.Codex.Inherited = true
	child.Miss, child.CacheRead, child.Output, child.Reasoning = 5, 5, 3, 1
	if err := lg.ReconcileCodex([]event.UsageEvent{parent, child}, true); err != nil {
		t.Fatal(err)
	}
	proofs, err := lg.ActiveCodexCorrections(time.UTC)
	if err != nil || len(proofs) != 1 {
		t.Fatal(proofs, err)
	}
	c := proofs[0]
	if c.PriorID == "" || c.PriorBefore.Output != 29 || c.FromVersion != 2 || c.ToVersion != 3 || c.Before.Output != 23 || c.After.Output != 3 || c.Anchor.Output != 20 || c.Current.Output != 23 {
		t.Fatal(c)
	}
}
