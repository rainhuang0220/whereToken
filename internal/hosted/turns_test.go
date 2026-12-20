package hosted

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func turnOnlyRow(tool, source string, turns int64) syncagg.DailyModel {
	return syncagg.DailyModel{
		Tool: tool, SourceScope: syncagg.ScopeDeviceLocal, SourceKeyHash: source,
		Date: "2026-11-02", Derivation: syncagg.TurnsOnly, Quality: string(event.QualityAbsent), UserTurns: turns, Revision: 3,
	}
}

func TestDashboardTurnOnlyDaysDoNotCreateMeasurements(t *testing.T) {
	now := time.Date(2026, 11, 2, 17, 0, 0, 0, time.UTC)
	first := turnOnlyRow("grok", "one", 7)
	second := turnOnlyRow("grok", "two", 2)
	other := turnOnlyRow("openclaw", "three", 3)
	empty := aggregateRows(nil, now, time.UTC)
	got := aggregateRows([]syncagg.DailyModel{first, second, other}, now, time.UTC)
	if got.All.UserTurns != 12 || got.All.Requests != 0 || got.All.Records != 0 ||
		len(got.ByVendor)+len(got.ByModel)+len(got.BySourceVendor) != 0 || !reflect.DeepEqual(got.Calendar, empty.Calendar) {
		t.Fatal("turn-only days became usage or lost counts")
	}
	if len(got.BySource) != 2 || got.BySource[0].ID != "grok" || got.BySource[0].UserTurns != 9 || got.BySource[1].UserTurns != 3 {
		t.Fatal("wrong source totals", got.BySource)
	}
	for _, s := range []metric.Slice{got.All, got.BySource[0], got.BySource[1]} {
		if known, _ := metric.TokenFacts(s.Quality, s.Total()); known || metric.View(s).CostUSD != "" {
			t.Fatal("missing usage reported as measured", s.ID)
		}
	}
	model := first
	model.Revision++
	model.Derivation = event.DeriveRaw
	model.Quality = string(event.QualityAuthoritative)
	model.Vendor, model.Model = "xai", "grok"
	model.Miss, model.Requests, model.UserTurns = 100, 2, 8
	next := model
	next.Model = "another"
	baseline := aggregateRows([]syncagg.DailyModel{model, next}, now, time.UTC)
	for _, rows := range [][]syncagg.DailyModel{{first, model, next, second}, {second, next, model, first}} {
		got = aggregateRows(rows, now, time.UTC)
		if got.All.UserTurns != 10 || got.BySource[0].UserTurns != 10 || got.All.Records != 2 || got.All.Requests != 4 || got.All.Total() != 200 ||
			got.All.Quality != baseline.All.Quality || !reflect.DeepEqual(got.Calendar, baseline.Calendar) || len(got.ByModel) != 2 || len(got.ByVendor) != 1 {
			t.Fatal("mixed-day double count or classification error")
		}
	}
	model.UserTurns = 0
	if aggregateRows([]syncagg.DailyModel{first, model}, now, time.UTC).All.UserTurns != first.UserTurns {
		t.Fatal("newer row lowered retained turns")
	}
}

func TestLateMeasurementsPreserveTurnOnlyHistory(t *testing.T) {
	for _, mode := range []string{"batch", "advance"} {
		t.Run(mode, func(t *testing.T) {
			f := independentDevice(t, User{})
			req := f.inventoryRequest()
			row := f.row("grok", "grok", 7, 4, syncagg.ScopeDeviceLocal)
			row.Requests = 2
			old := turnOnlyRow(row.Tool, row.SourceKeyHash, 7)
			send := func(want int, rows ...syncagg.DailyModel) {
				t.Helper()
				if mode == "batch" {
					f.send("PUT", "batch", f.batch(rows...), want)
					return
				}
				version := syncagg.EmptyVersion
				if inv := f.inventory(req); len(inv.Sources) > 0 {
					version = inv.Sources[0].Version
				}
				f.send("POST", "advance", f.advance(req, version, rows...), want)
			}
			send(200, old)
			if d := f.inventory(req).Sources[0]; len(d.Days) != 1 || d.Days[0].Hash != syncagg.DayHash([]syncagg.DailyModel{old}) {
				t.Fatal("turn-only day missing from inventory")
			}
			row.UserTurns = 6
			send(409, row)
			row.UserTurns = 7
			row.Revision = 1
			send(409, row)
			row.Revision = 4
			other := row
			other.Model = "another"
			other.UserTurns = 0
			send(409, row, other)
			f.total("grok", 0)
			other.UserTurns = 7
			send(200, row, other)
			check := func() {
				t.Helper()
				d := f.inventory(req).Sources[0]
				if d.Blocked || len(d.Days) != 1 || d.Days[0].Hash != syncagg.DayHash([]syncagg.DailyModel{row, other}) {
					t.Fatal("retained marker leaked into active digest")
				}
				db, err := f.st.ListUsage(t.Context(), f.user.ID, row.Date, row.Date)
				if err != nil || len(db) != 3 || !slices.Contains(db, old) {
					t.Fatal("lost retained turns", err)
				}
				got := aggregateRows(db, time.Now().UTC(), time.UTC)
				if got.All.UserTurns != row.UserTurns || got.All.Requests != 4 || got.All.Total() != 14 || got.All.Records != 2 {
					t.Fatal("wrong aggregate after transition")
				}
			}
			check()
			row.UserTurns, other.UserTurns = 9, 9
			row.Revision, other.Revision = 5, 5
			send(200, row, other)
			check()
			legacy := row
			legacy.UserTurns = 0
			legacy.Revision = 6
			f.send("PUT", "batch", f.batch(legacy, other), 409)
			check()
		})
	}
}

func TestOnlyExplicitTurnMarkersCanBeCovered(t *testing.T) {
	marker := turnOnlyRow("openclaw", "device", 3)
	next := marker
	next.Model = "model"
	next.Derivation = event.DeriveRaw
	next.Quality = string(event.QualityAuthoritative)
	next.Requests = 1
	next.Revision++
	if len(visibleInventoryRows([]syncagg.DailyModel{marker, next})) != 1 {
		t.Fatal("request measurement did not cover marker")
	}
	for _, change := range []func(*syncagg.DailyModel){
		func(r *syncagg.DailyModel) { r.SourceKeyHash = "second" },
		func(r *syncagg.DailyModel) { r.SourceScope = syncagg.ScopeAccountGlobal },
		func(r *syncagg.DailyModel) { r.Date = "2026-11-03" },
		func(r *syncagg.DailyModel) { r.Tool = "grok" },
		func(r *syncagg.DailyModel) { r.Requests = 0 },
		func(r *syncagg.DailyModel) { r.UserTurns-- },
	} {
		r := next
		change(&r)
		if len(visibleInventoryRows([]syncagg.DailyModel{marker, r})) != 2 {
			t.Fatal("unrelated measurement hid turns")
		}
	}
	for _, change := range []func(*syncagg.DailyModel){
		func(r *syncagg.DailyModel) { r.Derivation = event.DeriveRaw },
		func(r *syncagg.DailyModel) { r.Requests = 1 },
		func(r *syncagg.DailyModel) { r.Miss = 1 },
		func(r *syncagg.DailyModel) { r.Model = "other" },
	} {
		old := marker
		change(&old)
		d := dayComparison{before: []syncagg.DailyModel{old}, after: []syncagg.DailyModel{next}}
		d.preserveTurns()
		if len(d.before) != 1 || len(visibleInventoryRows([]syncagg.DailyModel{old, next})) != 2 {
			t.Fatal("non-marker hidden")
		}
	}
}
