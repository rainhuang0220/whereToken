package metric

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func shanghai() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		panic(err)
	}
	return loc
}

func ts(loc *time.Location, y, m, d, hh, mm int) time.Time {
	return time.Date(y, time.Month(m), d, hh, mm, 0, 0, loc)
}

func TestBuildCalendarMergesSameLocalDay(t *testing.T) {
	loc := shanghai()
	now := ts(loc, 2026, 8, 15, 12, 0)
	events := []event.UsageEvent{
		{Source: "kimi", Vendor: "moonshot", RequestID: "a", Timestamp: ts(loc, 2026, 8, 15, 1, 0), Miss: 10, CacheRead: 90, Output: 5},
		{Source: "kimi", Vendor: "moonshot", RequestID: "b", Timestamp: ts(loc, 2026, 8, 15, 23, 0), Miss: 20, Output: 3},
	}
	cal := BuildCalendar(events, loc, now)
	if len(cal.All.Days) != 1 {
		t.Fatalf("days=%d", len(cal.All.Days))
	}
	d := cal.All.Days[0]
	if d.Date != "2026-08-15" {
		t.Fatalf("date=%s", d.Date)
	}
	if d.Total != 10+90+5+20+3 {
		t.Fatalf("total=%d", d.Total)
	}
	if d.Miss != 30 || d.CacheRead != 90 || d.Output != 8 {
		t.Fatalf("fields %+v", d)
	}
}

func TestBuildCalendarConservationMatchesAggregate(t *testing.T) {
	loc := shanghai()
	now := ts(loc, 2026, 8, 15, 12, 0)
	events := []event.UsageEvent{
		{Source: "claude", Vendor: "anthropic", RequestID: "a", Timestamp: ts(loc, 2026, 8, 14, 10, 0), Miss: 100, CacheRead: 900, Output: 10},
		{Source: "claude", Vendor: "minimax", RequestID: "b", Timestamp: ts(loc, 2026, 8, 15, 10, 0), Miss: 50, Output: 5},
		{Source: "kimi", Vendor: "moonshot", RequestID: "c", Timestamp: ts(loc, 2026, 8, 15, 11, 0), Miss: 20, CacheRead: 80, Output: 3},
	}
	sum := Aggregate(events, nil)
	cal := BuildCalendar(events, loc, now)
	var daySum int64
	for _, d := range cal.All.Days {
		daySum += d.Total
	}
	if daySum != sum.All.Total() {
		t.Fatalf("days=%d all=%d", daySum, sum.All.Total())
	}
}

func TestBuildCalendarEmptyDayBreaksStreak(t *testing.T) {
	loc := shanghai()
	now := ts(loc, 2026, 8, 15, 12, 0)
	events := []event.UsageEvent{
		{Source: "kimi", Vendor: "moonshot", RequestID: "1", Timestamp: ts(loc, 2026, 8, 11, 10, 0), Miss: 1},
		{Source: "kimi", Vendor: "moonshot", RequestID: "2", Timestamp: ts(loc, 2026, 8, 12, 10, 0), Miss: 1},
		{Source: "kimi", Vendor: "moonshot", RequestID: "4", Timestamp: ts(loc, 2026, 8, 14, 10, 0), Miss: 1},
	}
	cal := BuildCalendar(events, loc, now)
	if cal.All.Stats.LongestStreak != 2 {
		t.Fatalf("longest=%d", cal.All.Stats.LongestStreak)
	}
	if cal.All.Stats.CurrentStreak != 1 {
		t.Fatalf("current=%d want 1 (yesterday only; today empty)", cal.All.Stats.CurrentStreak)
	}
}

func TestBuildCalendarPeakPicksMaxTotalDay(t *testing.T) {
	loc := shanghai()
	now := ts(loc, 2026, 8, 15, 12, 0)
	events := []event.UsageEvent{
		{Source: "kimi", Vendor: "moonshot", RequestID: "a", Timestamp: ts(loc, 2026, 8, 10, 10, 0), Miss: 10},
		{Source: "kimi", Vendor: "moonshot", RequestID: "b", Timestamp: ts(loc, 2026, 8, 11, 10, 0), Miss: 50},
		{Source: "kimi", Vendor: "moonshot", RequestID: "c", Timestamp: ts(loc, 2026, 8, 12, 10, 0), Miss: 20},
	}
	cal := BuildCalendar(events, loc, now)
	if cal.All.Stats.PeakDate != "2026-08-11" || cal.All.Stats.PeakTotal != 50 {
		t.Fatalf("peak=%s %d", cal.All.Stats.PeakDate, cal.All.Stats.PeakTotal)
	}
}

func TestBuildCalendarTodayTotal(t *testing.T) {
	loc := shanghai()
	now := ts(loc, 2026, 8, 15, 12, 0)
	events := []event.UsageEvent{
		{Source: "kimi", Vendor: "moonshot", RequestID: "a", Timestamp: ts(loc, 2026, 8, 14, 10, 0), Miss: 30},
		{Source: "kimi", Vendor: "moonshot", RequestID: "b", Timestamp: ts(loc, 2026, 8, 15, 9, 0), Miss: 2_000_000},
		{Source: "claude", Vendor: "anthropic", RequestID: "c", Timestamp: ts(loc, 2026, 8, 15, 10, 0), Miss: 1_000_000, Output: 500_000},
	}
	cal := BuildCalendar(events, loc, now)
	if cal.All.Stats.TodayTotal != 3_500_000 {
		t.Fatalf("today=%d", cal.All.Stats.TodayTotal)
	}
	if cal.All.Stats.TodayTotalM != "3.50 M" {
		t.Fatalf("today_m=%q", cal.All.Stats.TodayTotalM)
	}
	// Per-vendor series see only their own today bucket.
	if got := cal.ByVendor["moonshot"].Stats.TodayTotal; got != 2_000_000 {
		t.Fatalf("moonshot today=%d", got)
	}
	// A window with no usage today reports a real measured 0, not "—".
	silent := BuildCalendar(events[:1], loc, now)
	if silent.All.Stats.TodayTotal != 0 || silent.All.Stats.TodayTotalM != "0.00 M" {
		t.Fatalf("silent today=%d %q", silent.All.Stats.TodayTotal, silent.All.Stats.TodayTotalM)
	}
}

func TestBuildCalendarCurrentStreakIncludesTodayWhenUsed(t *testing.T) {
	loc := shanghai()
	now := ts(loc, 2026, 8, 15, 12, 0)
	events := []event.UsageEvent{
		{Source: "kimi", Vendor: "moonshot", RequestID: "a", Timestamp: ts(loc, 2026, 8, 14, 10, 0), Miss: 1},
		{Source: "kimi", Vendor: "moonshot", RequestID: "b", Timestamp: ts(loc, 2026, 8, 15, 10, 0), Miss: 1},
	}
	cal := BuildCalendar(events, loc, now)
	if cal.All.Stats.CurrentStreak != 2 {
		t.Fatalf("current=%d", cal.All.Stats.CurrentStreak)
	}
}

func TestBuildCalendarVendorMinimaxUsesOnlyThoseEvents(t *testing.T) {
	loc := shanghai()
	now := ts(loc, 2026, 8, 15, 12, 0)
	events := []event.UsageEvent{
		{Source: "claude", Vendor: "anthropic", RequestID: "a", Timestamp: ts(loc, 2026, 8, 15, 10, 0), Miss: 100},
		{Source: "claude", Vendor: "minimax", RequestID: "b", Timestamp: ts(loc, 2026, 8, 15, 11, 0), Miss: 40},
	}
	cal := BuildCalendar(events, loc, now)
	mm := cal.ByVendor["minimax"]
	if len(mm.Days) != 1 || mm.Days[0].Total != 40 {
		t.Fatalf("minimax days=%v", mm.Days)
	}
	if mm.Stats.PeakTotal != 40 {
		t.Fatalf("minimax peak=%d", mm.Stats.PeakTotal)
	}
	var all int64
	for _, d := range cal.All.Days {
		all += d.Total
	}
	if all != 140 {
		t.Fatalf("all=%d", all)
	}
}

func TestBuildCalendarLevelsUseSeriesQuartilesNotGlobalMax(t *testing.T) {
	loc := shanghai()
	now := ts(loc, 2026, 8, 15, 12, 0)
	events := []event.UsageEvent{
		{Source: "claude", Vendor: "anthropic", RequestID: "big", Timestamp: ts(loc, 2026, 8, 10, 10, 0), Miss: 1_000_000},
		{Source: "opencode", Vendor: "anthropic", RequestID: "s1", Timestamp: ts(loc, 2026, 8, 11, 10, 0), Miss: 10},
		{Source: "opencode", Vendor: "anthropic", RequestID: "s2", Timestamp: ts(loc, 2026, 8, 12, 10, 0), Miss: 10},
		{Source: "opencode", Vendor: "anthropic", RequestID: "s3", Timestamp: ts(loc, 2026, 8, 13, 10, 0), Miss: 10},
	}
	cal := BuildCalendar(events, loc, now)
	oc := cal.BySource["opencode"]
	if len(oc.Days) != 3 {
		t.Fatalf("opencode days=%d", len(oc.Days))
	}
	for _, d := range oc.Days {
		if d.Level != 2 {
			t.Fatalf("equal small days should be mid level, got %d on %s", d.Level, d.Date)
		}
	}
}

func TestLastNDailyTotalsFillsZeros(t *testing.T) {
	loc := shanghai()
	today := ts(loc, 2026, 8, 16, 12, 0)
	days := []Day{
		{Date: "2026-08-15", Total: 100},
		{Date: "2026-08-16", Total: 40},
	}
	got := LastNDailyTotals(days, today, 7)
	if len(got) != 7 {
		t.Fatalf("len=%d", len(got))
	}
	if got[5] != 100 || got[6] != 40 {
		t.Fatalf("%v", got)
	}
	for i := 0; i < 5; i++ {
		if got[i] != 0 {
			t.Fatalf("day %d = %d", i, got[i])
		}
	}
}

// Compare each view with an independent filtered scan. Include dimensions
// without usable dates and rows whose components saturate in input order.
func TestCalendarMatchesFilteredScans(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 2, 6, 30, 0, 0, time.UTC)
	events := []event.UsageEvent{
		{Source: "undated", Vendor: "undated", Miss: 100},
		{Source: "empty", Vendor: "empty", Timestamp: now},
		{Source: "", Vendor: "same", Timestamp: now, Miss: math.MaxInt64 - 2, CacheRead: 7},
		{Source: "", Vendor: "same", Timestamp: now, Miss: 9, CacheCreate: 4, Output: 1},
		{Source: "", Vendor: "same", Timestamp: now, Miss: -5},
		{Source: "same", Vendor: "", Timestamp: now.AddDate(0, 0, 1), Miss: 42},
		{Source: "same", Vendor: "same", Timestamp: now.AddDate(-2, 0, 0), Miss: 42},
		{Source: "same", Vendor: "other", Timestamp: now.AddDate(0, 0, -2), Miss: 42},
		{Source: "other", Vendor: "same", Timestamp: now.Add(-25 * time.Hour), Miss: 3, CacheRead: 1},
		{Source: "other", Vendor: "same", Timestamp: now.Add(-24 * time.Hour), Output: 5, Reasoning: 4},
		{Source: "other", Vendor: "same", Timestamp: now.Add(-2 * time.Hour), CacheCreate: 3},
		{Source: "cancel", Vendor: "other", Timestamp: now, Miss: 20},
		{Source: "cancel", Vendor: "other", Timestamp: now, Miss: -20},
	}
	for _, loc := range []*time.Location{nil, ny, time.UTC, shanghai()} {
		for _, rows := range [][]event.UsageEvent{nil, events[:2], events, syntheticUploadEvents(500)} {
			cal := BuildCalendar(rows, loc, now)
			zone := loc
			if zone == nil {
				zone = time.Local
			}
			today := truncateDay(now.In(zone))
			check := func(name string, got CalendarSeries, include func(event.UsageEvent) bool) {
				t.Helper()
				want := referenceCalendarSeries(rows, zone, today, include)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%s in %v: got %+v want %+v", name, zone, got, want)
				}
			}
			check("all", cal.All, func(event.UsageEvent) bool { return true })
			sources, vendors := map[string]bool{}, map[string]bool{}
			for _, e := range rows {
				sources[e.Source] = true
				vendors[e.Vendor] = true
			}
			if cal.BySource == nil || cal.ByVendor == nil || len(cal.BySource) != len(sources) || len(cal.ByVendor) != len(vendors) {
				t.Fatalf("missing or unexpected dimensions: %+v", cal)
			}
			for id := range sources {
				check("source "+id, cal.BySource[id], func(e event.UsageEvent) bool { return e.Source == id })
			}
			for id := range vendors {
				check("vendor "+id, cal.ByVendor[id], func(e event.UsageEvent) bool { return e.Vendor == id })
			}
		}
	}
}

func referenceCalendarSeries(rows []event.UsageEvent, loc *time.Location, today time.Time, include func(event.UsageEvent) bool) CalendarSeries {
	byDate := map[string]Day{}
	for _, e := range rows {
		if !include(e) || e.Timestamp.IsZero() {
			continue
		}
		date := e.Timestamp.In(loc).Format(time.DateOnly)
		d := byDate[date]
		d.Date = date
		d.Miss = satAdd(d.Miss, e.Miss)
		d.CacheRead = satAdd(d.CacheRead, e.CacheRead)
		d.CacheCreate = satAdd(d.CacheCreate, e.CacheCreate)
		d.Output = satAdd(d.Output, e.Output)
		d.Total = satAdd(d.Total, satAdd(satAdd(e.Miss, e.CacheRead), satAdd(e.CacheCreate, e.Output)))
		byDate[date] = d
	}
	var days []Day
	for _, day := range byDate {
		if day.Total > 0 {
			days = append(days, day)
		}
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Date < days[j].Date })
	return finishSeries(days, today)
}

func BenchmarkBuildCalendar(b *testing.B) {
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	for _, n := range []int{4000, 40000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			rows := syntheticUploadEvents(n)
			for i := range rows {
				rows[i].Timestamp = now.Add(-time.Duration(i%(90*24)) * time.Hour)
				if n > 4000 {
					rows[i].Source = fmt.Sprintf("source%d", i%13)
					rows[i].Vendor = fmt.Sprintf("vendor%d", (i/13)%11)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				cal := BuildCalendar(rows, time.UTC, now)
				if len(cal.All.Days) == 0 {
					b.Fatal("empty calendar")
				}
			}
		})
	}
}
