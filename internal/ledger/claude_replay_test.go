package ledger

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestClaudeRequestIdentityAfterCacheLoss(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.db")
	lg, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// A copied response can contain a later chunk with a larger output.
	// The first session still has the larger cache read.
	a := ev("claude", "first", "msg_copy", 11)
	a.Derivation = event.DeriveDeduplicated
	a.Quality = event.QualityDegraded
	a.CacheRead = 8
	b := a
	b.SessionID, b.Timestamp, b.CacheRead, b.Output = "second", at(24), 4, 9
	c := b
	c.RequestID = "req_other"
	all := []event.UsageEvent{a, b, c}
	if err := lg.CommitUsage(all); err != nil {
		t.Fatal(err)
	}
	if err := lg.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	for _, tc := range []struct {
		name string
		live []event.UsageEvent
	}{
		{"both", all}, {"first", all[:1]}, {"second", all[1:]}, {"neither", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replay, err := ro.Unseen(tc.live)
			if err != nil {
				t.Fatal(err)
			}
			events := append(append([]event.UsageEvent{}, tc.live...), replay...)
			again, err := ro.Unseen(events)
			if err != nil || len(again) != 0 || len(events) != len(all) {
				t.Fatalf("round trip facts=%d unseen=%d err=%v", len(events), len(again), err)
			}
			merged := metric.CanonicalEvents(events)
			if len(merged) != 2 || tokensOf(merged) != 52 {
				t.Fatalf("requests=%d tokens=%d", len(merged), tokensOf(merged))
			}
			batch, err := syncagg.Build(syncagg.BuildInput{
				DeviceID: "fixture", Revision: 1, Loc: time.UTC,
				Events: events, UserHashKey: make([]byte, 32),
			})
			if err != nil || len(batch.DailyModelUsage) != 1 {
				t.Fatalf("daily rows=%d err=%v", len(batch.DailyModelUsage), err)
			}
			day := batch.DailyModelUsage[0]
			if day.Requests != 2 || day.Date != "2026-10-24" || day.Miss != 22 || day.CacheRead != 12 || day.Output != 18 {
				t.Fatalf("unexpected daily counters %+v", day)
			}
		})
	}
}

func TestReplayRetainsSessionScopedRequestKeys(t *testing.T) {
	for _, source := range []string{"codex", "kimi", "claude"} {
		t.Run(source, func(t *testing.T) {
			lg := openTest(t)
			a := ev(source, "one", "/a/log.jsonl:7", 8)
			b := ev(source, "two", "/b/log.jsonl:7", 8)
			if err := lg.CommitUsage([]event.UsageEvent{a, b}); err != nil {
				t.Fatal(err)
			}
			rows, err := lg.Unseen(nil)
			if err != nil || len(metric.CanonicalEvents(rows)) != 2 {
				t.Fatalf("session-scoped requests collided: %v", err)
			}
		})
	}
}
