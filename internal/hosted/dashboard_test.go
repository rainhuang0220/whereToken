package hosted

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/profile"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestDashboardDailyRowsMatchMeasuredRequests(t *testing.T) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	rows := []syncagg.DailyModel{
		{Date: "2026-10-05", Tool: "claude", SourceKeyHash: "a", Vendor: "anthropic", Model: "claude-4.6-opus-high-thinking", Miss: 100, Requests: 2, UserTurns: 3},
		{Date: "2026-10-05", Tool: "claude", SourceKeyHash: "a", Vendor: "anthropic", Model: "claude-sonnet-4.5", Miss: 200, Requests: 3, UserTurns: 3},
		{Date: "2026-10-05", Tool: "claude", SourceKeyHash: "b", Vendor: "anthropic", Model: "claude-opus-4.6", Miss: 300, Requests: 4, UserTurns: 1},
		{Date: "2026-10-04", Tool: "claude", SourceKeyHash: "a", Vendor: "other", Model: " unknown ", Miss: 10, Requests: 1, UserTurns: 1},
		{Date: "2026-10-05", Tool: "cursor", SourceKeyHash: "c", Vendor: "anthropic", Model: "claude-opus-4.6", Miss: 30, Requests: 5, UserTurns: 2},
	}
	got := aggregateRows(rows, now, time.UTC)
	// Compare the calendar, price and portrait with a full aggregate of
	// the same model-day observations. User turns belong to a source/day,
	// not to the individual models reported for that day.
	var events []event.UsageEvent
	for _, row := range rows {
		day := now
		if row.Date == "2026-10-04" {
			day = day.AddDate(0, 0, -1)
		}
		events = append(events, event.UsageEvent{Source: row.Tool, Vendor: row.Vendor, Model: row.Model, Timestamp: day, Miss: row.Miss, SkipRequest: true})
	}
	full := metric.AggregateAt(events, nil, now, time.UTC)
	if !reflect.DeepEqual(got.Calendar, full.Calendar) || got.All.CostMicro != full.All.CostMicro || got.All.Total() != 640 || got.All.UnpricedTokens != 10 {
		t.Fatal("calendar, price or tokens differ from full projection")
	}
	if !reflect.DeepEqual(profile.Evaluate(got, "seed"), profile.Evaluate(full, "seed")) {
		t.Error("portrait changed")
	}
	if got.All.Requests != 15 || got.All.UserTurns != 7 {
		t.Errorf("overall counts %d/%d", got.All.Requests, got.All.UserTurns)
	}
	for _, s := range got.BySource {
		if s.Requests != map[string]int64{"claude": 10, "cursor": 5}[s.ID] || s.UserTurns != map[string]int64{"claude": 5, "cursor": 2}[s.ID] {
			t.Errorf("source %s %d/%d", s.ID, s.Requests, s.UserTurns)
		}
	}
	for _, s := range got.ByVendor {
		if s.Requests != map[string]int64{"anthropic": 14, "other": 1}[s.ID] {
			t.Errorf("vendor %s %d", s.ID, s.Requests)
		}
	}
	for _, s := range got.BySourceVendor {
		if s.Requests != map[string]int64{"claude/anthropic": 9, "claude/other": 1, "cursor/anthropic": 5}[s.Source+"/"+s.Vendor] {
			t.Errorf("source/vendor %s/%s %d", s.Source, s.Vendor, s.Requests)
		}
	}
	if len(got.ByModel) != 3 {
		t.Fatalf("model groups %d", len(got.ByModel))
	}
	for _, s := range got.ByModel {
		if s.Requests != map[string]int64{"claude-opus-4.6": 11, "claude-sonnet-4.5": 3, "unknown": 1}[s.Model] {
			t.Errorf("model %s %d", s.Model, s.Requests)
		}
	}
}

func TestDashboardCounterBoundsAndOrder(t *testing.T) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	a := syncagg.DailyModel{Date: "2026-10-05", Tool: "codex", Vendor: "openai", Miss: 1, Requests: math.MaxInt64, UserTurns: 4, Revision: 1}
	b := a
	b.Model, b.Requests, b.UserTurns, b.Revision = "new", 1, 3, 2
	for _, rows := range [][]syncagg.DailyModel{{a, b}, {b, a}} {
		got := aggregateRows(rows, now, time.UTC)
		if got.All.Requests != math.MaxInt64 || got.All.UserTurns != 3 {
			t.Errorf("overall counts %d/%d", got.All.Requests, got.All.UserTurns)
		}
	}
}

func BenchmarkDashboardDailyTurns(b *testing.B) {
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	rows := []syncagg.DailyModel{{Date: "2026-10-05", Tool: "codex", Vendor: "openai", Miss: 1, Requests: 2, UserTurns: 10000}}
	b.ReportAllocs()
	for b.Loop() {
		aggregateRows(rows, now, time.UTC)
	}
}
