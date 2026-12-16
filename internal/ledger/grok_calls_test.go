package ledger

import (
	"github.com/rainhuang0220/whereToken/internal/event"
	"path/filepath"
	"testing"
	"time"
)

func TestGrokCallsBoundToPayload(t *testing.T) {
	l, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	e := event.UsageEvent{Source: "grok", SessionID: "s", RequestID: "p", Timestamp: time.Unix(1, 0), Miss: 300000}
	for _, n := range []int64{0, 1, 1, 0, -1} {
		if n < 0 {
			e.Miss++
		}
		e.GrokCalls = n
		if err := l.CommitUsage([]event.UsageEvent{e}); err != nil {
			t.Fatal(err)
		}
		rows, err := l.Unseen(nil)
		if err != nil || len(rows) != 1 {
			t.Fatal(err, len(rows))
		}
		if n == 1 && rows[0].GrokCalls != 1 || n < 0 && rows[0].GrokCalls == 1 || rows[0].Miss != e.Miss {
			t.Fatal(n, rows)
		}
	}
}
