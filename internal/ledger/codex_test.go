package ledger

import (
	"github.com/rainhuang0220/whereToken/internal/event"
	"path/filepath"
	"testing"
	"time"
)

func TestCodexRevisionReplayAndRevert(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	old := event.UsageEvent{Source: "codex", SessionID: "s", RequestID: "1", Model: "gpt-6-sol", Timestamp: time.Unix(1, 0), Miss: 10, CacheRead: 90, Output: 14, Reasoning: 4}
	if err := l.CommitUsage([]event.UsageEvent{old}); err != nil {
		t.Fatal(err)
	}
	next := old
	next.Output = 10
	next.Codex = &event.CodexProof{Inclusive: true, Delta: event.CodexCounts{InputTokens: 100, CachedInputTokens: 90, OutputTokens: 10, ReasoningOutputTokens: 4, TotalTokens: 110}}
	conflict := next
	conflict.Model = "another"
	if err := l.ReconcileCodex([]event.UsageEvent{conflict}, true); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := l.CorrectionPermit(); ok {
		t.Fatal("model conflict corrected")
	}
	for range 2 {
		if err := l.ReconcileCodex([]event.UsageEvent{next}, true); err != nil {
			t.Fatal(err)
		}
		if err := l.CommitUsage([]event.UsageEvent{old}); err != nil {
			t.Fatal(err)
		}
		cached := []event.UsageEvent{old}
		if err := l.ReconcileCodex(cached, false); err != nil || cached[0].Output != 10 {
			t.Fatal("stale checkpoint resurrected", err)
		}
		if _, n, ok, err := l.CorrectionPermit(); err != nil || !ok || n != 4 {
			t.Fatalf("permit %d %v", n, err)
		}
	}
	id, _ := Key(old)
	if ok, err := l.Revert(id, "undo"); err != nil || !ok {
		t.Fatal("revert", err)
	}
	rows := []event.UsageEvent{next}
	if err := l.ReconcileCodex(rows, true); err != nil || rows[0].Output != 14 {
		t.Fatal("reapplied reverted correction", err)
	}
}

func TestFreshCodexInclusiveDoesNotGrantCorrection(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	e := event.UsageEvent{Source: "codex", SessionID: "a", RequestID: "1", Timestamp: time.Unix(1, 0), Miss: 80, Output: 10, Reasoning: 4, Codex: &event.CodexProof{Inclusive: true, Delta: event.CodexCounts{InputTokens: 80, OutputTokens: 10, ReasoningOutputTokens: 4, TotalTokens: 90}}}
	if err := l.CommitUsage([]event.UsageEvent{e}); err != nil {
		t.Fatal(err)
	}
	if err := l.ReconcileCodex([]event.UsageEvent{e}, true); err != nil {
		t.Fatal(err)
	}
	old := e
	old.Codex = nil
	old.Output += old.Reasoning
	if err := l.CommitUsage([]event.UsageEvent{old}); err != nil {
		t.Fatal(err)
	}
	if st, err := l.Status(); err != nil || st.Tokens != 90 || st.Revisions != 0 {
		t.Fatal(st, err)
	}
	if _, _, ok, err := l.CorrectionPermit(); ok || err != nil {
		t.Fatal("unexpected permit", err)
	}
}

func TestConfirmArchivedCodexRequiresMigratedExactDurableFact(t *testing.T) {
	l := openTest(t)
	row := ev("codex", "a", "r", 42)
	if err := l.CommitUsage([]event.UsageEvent{row}); err != nil {
		t.Fatal(err)
	}
	confirmed := func(r event.UsageEvent) bool { return l.ConfirmArchivedCodex([]event.UsageEvent{r}) }
	if confirmed(row) {
		t.Fatal("unmigrated index accepted")
	}
	if err := l.MigrateCodexIndex([]event.UsageEvent{row}); err != nil {
		t.Fatal(err)
	}
	if !confirmed(row) {
		t.Fatal("exact old row rejected")
	}
	for _, change := range []func(*event.UsageEvent){
		func(e *event.UsageEvent) { e.Miss--; e.Output++ },
		func(e *event.UsageEvent) { e.Model = "other" },
		func(e *event.UsageEvent) { e.Timestamp = e.Timestamp.Add(time.Second) },
		func(e *event.UsageEvent) { e.SessionID = "other" },
		func(e *event.UsageEvent) { e.SkipRequest = true },
		func(e *event.UsageEvent) { e.RequestID = "" },
	} {
		other := row
		change(&other)
		if confirmed(other) {
			t.Fatal("unverified old row accepted")
		}
	}
}
