package ledger

import (
	"errors"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func TestBrowserBootstrapRequiresWholeSnapshot(t *testing.T) {
	start := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	now := start.AddDate(0, 3, 0)
	var rows []event.UsageEvent
	for _, day := range []int{0, 1, 62, 63, 64, 65} {
		rows = append(rows, event.UsageEvent{Source: "cursor", Model: "grok-bot-default", Timestamp: start.AddDate(0, 0, day), Miss: 1, Output: 3, SkipRequest: true, Derivation: event.DeriveProviderAPI, Provenance: "cursor_dashboard_csv"})
	}
	for n := 1; n <= 2; n++ {
		l := openTest(t)
		if _, err := l.ImportBrowserExport(rows[:n], now, true); err != nil {
			t.Fatal(err)
		}
		wrong := append([]event.UsageEvent{}, rows...)
		wrong[0].Output++
		for _, bad := range [][]event.UsageEvent{rows[1:], wrong, rows[2:]} {
			if _, err := l.ImportBrowserExport(bad, now, false); !errors.Is(err, ErrExportMismatch) {
				t.Fatal("incomplete first snapshot accepted", n, err)
			}
		}
		if _, err := l.ImportCursorExport(rows, now, true); !errors.Is(err, ErrExportMismatch) {
			t.Fatal("manual import shortcut", err)
		}
		if r, err := l.ImportBrowserExport(rows[:4], now, false); err != nil || r.Added != 4-n || r.Matched != n {
			t.Errorf("bootstrap %d: %+v %v", n, r, err)
			continue
		}
		if _, err := l.ImportBrowserExport(rows[2:], now, false); !errors.Is(err, ErrExportMismatch) {
			t.Fatal("two rows accepted for established history")
		}
		if r, err := l.ImportBrowserExport(rows, now, false); err != nil || r.Added != 2 {
			t.Fatal(r, err)
		}
		if r, err := l.ImportBrowserExport(rows, now, false); err != nil || r.Added != 0 {
			t.Fatal(r, err)
		}
		if got, ok, err := l.ChainedRetainedEvents("cursor"); err != nil || !ok || tokensOf(got) != 24 {
			t.Fatal("history changed", err)
		}
	}
}
