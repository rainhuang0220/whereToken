package syncagg

import (
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func TestCursorHistoryProof(t *testing.T) {
	a := DailyModel{SourceScope: ScopeAccountGlobal, SourceKeyHash: strings.Repeat("b", 64), Tool: "cursor", Date: "2026-01-02", Model: "v", Miss: 5, Revision: 1, Derivation: event.DeriveProviderAPI}
	newer := a
	newer.Revision++
	newer.Derivation = event.DeriveRetained
	row := newer
	row.Vendor = "normalized"
	for _, tc := range []struct {
		mutate func(*DailyModel)
		valid  bool
	}{
		{func(r *DailyModel) {}, true},
		{func(r *DailyModel) { r.Miss-- }, false},
		{func(r *DailyModel) { r.Miss--; r.CacheRead++ }, false},
		{func(r *DailyModel) { r.SourceKeyHash = strings.Repeat("c", 64) }, false},
		{func(r *DailyModel) { r.Requests++ }, false},
		{func(r *DailyModel) { r.Revision-- }, false},
		{func(r *DailyModel) { r.SourceScope = ScopeDeviceLocal }, false},
	} {
		r := row
		tc.mutate(&r)
		_, ok := CursorDay([]DailyModel{a}, []DailyModel{r})
		if ok != tc.valid {
			t.Errorf("accepted=%v expected %v", ok, tc.valid)
		}
	}
	newer.Output++
	if _, ok := CursorDay([]DailyModel{a}, []DailyModel{newer}); !ok {
		t.Error("growth rejected")
	}
}

func TestCursorPrefixTimezoneBoundary(t *testing.T) {
	for date, want := range map[string]bool{"2026-03-01": false, "2026-02-28": false, "2026-02-27": false, "2026-02-26": true, "invalid": false} {
		if CursorPrefixSeparated(date, "2026-03-01") != want {
			t.Errorf("unsafe date comparison for %s", date)
		}
	}
}
