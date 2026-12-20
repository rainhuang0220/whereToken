package scan

import (
	"fmt"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/grok"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/ledger"
)

func TestGrokHistoryNeedsSelectedAdapterButNoLiveRoot(t *testing.T) {
	t.Setenv("WHERETOKEN_EXTRA_ROOTS", "")
	home := testhome.New(t.TempDir())
	path, err := ledger.PathFor(home)
	if err != nil {
		t.Fatal(err)
	}
	lg, err := ledger.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// A legacy import contains A and a later session with A followed by B.
	// Neither original file is present when this device scans again.
	const base int64 = 0x018d00000000
	id := func(n int64) string { return fmt.Sprintf("018d0000-%04x-7000-8000-000000000000", n) }
	row := func(session, prompt, miss int64) event.UsageEvent {
		return event.UsageEvent{Source: "grok", SessionID: id(session), RequestID: id(session) + ":" + id(prompt),
			Timestamp: time.UnixMilli(base + prompt + 1), Vendor: "example", Model: "m", Miss: miss, Quality: event.QualityAuthoritative, Derivation: event.DeriveDerived}
	}
	rows := []event.UsageEvent{row(0, 100, 10), row(1000, 100, 10), row(1000, 1100, 20)}
	err = lg.Import(rows, 0)
	lg.Close()
	if err != nil {
		t.Fatal(err)
	}
	check := func(ad adapter.Adapter, want int64) {
		t.Helper()
		r := Run(home, []adapter.Adapter{ad})
		if r.Failure != "" || r.Summary.All.Total() != want {
			t.Fatal(ad.ID(), r.Failure, r.Summary.All.Total(), want)
		}
	}
	check(staticAdapter{id: "cursor"}, 40)
	check(grok.Adapter{}, 30)
	if err := index.Wipe(index.PathFor(home)); err != nil {
		t.Fatal(err)
	}
	check(staticAdapter{id: "cursor"}, 30)
	check(staticAdapter{id: "grok", events: rows}, 30)
}
