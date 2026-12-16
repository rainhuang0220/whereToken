package cursor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOpenWindowTailIsRequestedWithoutRefetchingConfirmedPrefix(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	a := Adapter{
		Now:     func() time.Time { return now },
		Covered: []CoverageWindow{{From: "2026-11-01", To: "2026-11-22"}},
	}
	var got []string
	for _, span := range a.uncoveredWindows(a.allUsageWindows()) {
		cov := span.coverage()
		if cov.From >= "2026-11-01" && cov.From <= "2026-12-03" {
			got = append(got, cov.From+".."+cov.To)
		}
		if cov.From == "2026-11-01" {
			t.Fatalf("confirmed November prefix was requested again: %+v", got)
		}
	}
	want := []string{"2026-11-23..2026-11-23", "2026-11-24..2026-11-30", "2026-12-01..2026-12-03"}
	if len(got) != len(want) {
		t.Fatalf("tail windows %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tail windows %v", got)
		}
	}
}

func TestScheduledScanRequestsTheUncoveredNovemberTail(t *testing.T) {
	now := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	var starts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Start int64 `json:"startDate"`
		}
		_ = json.NewDecoder(r.Body).Decode(&q)
		starts = append(starts, time.UnixMilli(q.Start).UTC().Format("2006-01-02"))
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	a := Adapter{
		Scheduled: true,
		Covered:   []CoverageWindow{{From: "2026-11-01", To: "2026-11-22"}},
		HTTP:      srv.Client(),
		APIBase:   srv.URL,
		Now:       func() time.Time { return now },
	}
	_, _ = a.fetchUsageWithToken(t.Name(), fakeJWT)
	if len(starts) < 2 || starts[0] != "2026-12-01" {
		t.Fatalf("current month was not first: %v", starts)
	}
	seenTail := false
	for _, start := range starts {
		if start == "2026-11-01" {
			t.Fatalf("confirmed prefix was downloaded: %v", starts)
		}
		if start == "2026-11-24" {
			seenTail = true
		}
	}
	if !seenTail {
		t.Fatalf("uncovered tail was not requested: %v", starts)
	}
}

func TestScheduledRecoveryVisitsTwoOlderWindows(t *testing.T) {
	now := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	var windows []usageSpan
	for month := time.January; month <= time.June; month++ {
		start := time.Date(2026, month, 1, 0, 0, 0, 0, time.UTC)
		windows = append(windows, usageSpan{start: start, end: start.AddDate(0, 1, 0)})
	}
	dec := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	windows = append(windows, usageSpan{start: dec, end: now, inclusive: true})
	got := scheduledWindows(windows, windows, now)
	if len(got) != 3 || !got[0].start.Equal(dec) {
		t.Fatalf("batch %d first %s", len(got), got[0].start)
	}
	if got[1].start.Equal(got[2].start) || got[1].start.Equal(dec) || got[2].start.Equal(dec) {
		t.Fatalf("older windows %s %s", got[1].start, got[2].start)
	}
}

func TestGrokBotModelLabelIsNotTheProductField(t *testing.T) {
	if !GrokBotModelLabel("grok-bot-automation") || !GrokBotModelLabel("GROK-BOT-CUA") {
		t.Fatal("live grok bot model ids were not recognized")
	}
	if GrokBotModelLabel("grok-4") || GrokBotModelLabel("grok-bot") || grokBotLabel("grok-bot-automation") {
		t.Fatal("model prefix and product field were collapsed")
	}
}

func TestGrokBotLabelKeepsTheSameTokens(t *testing.T) {
	raw := []byte(`{"totalUsageEventsCount":2,"usageEventsDisplay":[
		{"usageEventId":"same-event","timestamp":"2026-11-30T21:47:06Z","model":"grok-4","product":"Grok Bot","tokenUsage":{"inputTokens":10,"outputTokens":4,"cacheReadTokens":5,"cacheWriteTokens":1}},
		{"usageEventId":"same-event","timestamp":"2026-11-30T21:47:06Z","model":"grok-4","tokenUsage":{"inputTokens":10,"outputTokens":4,"cacheReadTokens":5,"cacheWriteTokens":1}}
	]}`)
	events, _, _, _, err := parseFiltered(raw)
	if err != nil || len(events) != 2 {
		t.Fatalf("events=%d err=%v", len(events), err)
	}
	if events[0].Provenance != "cursor_filtered_usage_grokbot" || events[1].Provenance != "cursor_filtered_usage" {
		t.Fatalf("provenance %q %q", events[0].Provenance, events[1].Provenance)
	}
	if events[0].RequestID == "" || events[0].RequestID != events[1].RequestID {
		t.Fatal("product label changed the request id")
	}
	tokens := events[0].Miss + events[0].CacheRead + events[0].CacheCreate + events[0].Output
	if tokens != 20 || events[0].Reasoning != 0 || events[1].Miss != events[0].Miss {
		t.Fatalf("token change %+v %+v", events[0], events[1])
	}
}

func TestUnmeteredGrokBotRowIsNotZero(t *testing.T) {
	raw := []byte(`{"totalUsageEventsCount":1,"usageEventsDisplay":[
		{"timestamp":"2026-11-30T00:00:00Z","model":"grok-4","product":"grok-bot","isTokenBasedCall":false}
	]}`)
	events, rawN, _, _, err := parseFiltered(raw)
	if err != nil || len(events) != 0 || rawN != 1 {
		t.Fatalf("unmetered row became a measurement: events=%d raw=%d err=%v", len(events), rawN, err)
	}
}

func TestForegroundRepairIsolatesThisMonthBoundary(t *testing.T) {
	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	a := Adapter{AccountOnly: true, Scheduled: true, Now: func() time.Time { return now }, Covered: []CoverageWindow{{From: "2026-12-01", To: "2026-12-06"}}}
	all := a.allUsageWindows()
	selected := scheduledWindows(a.uncoveredWindows(all), all, now)
	if len(selected) < 2 || !selected[0].inclusive || selected[0].coverage().From != "2026-12-08" || selected[0].coverage().To != "2026-12-16" || selected[1].coverage().From != "2026-12-07" || selected[1].coverage().To != "2026-12-07" {
		t.Fatalf("lost this month's gap: %+v", selected)
	}
}

func TestFixedDailySlotVisitsAllSplitGaps(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	var windows []usageSpan
	for i := 0; i < 17; i++ {
		d := now.AddDate(0, 0, i-120)
		windows = append(windows, usageSpan{start: d, end: d.AddDate(0, 0, 1)})
	}
	windows = append(windows, usageSpan{start: now, end: now, inclusive: true})
	seen := map[time.Time]bool{}
	for i := 0; i < 17; i++ {
		for _, s := range scheduledWindows(windows, windows, now.AddDate(0, 0, i)) {
			seen[s.start] = true
		}
	}
	if len(seen) != len(windows) {
		t.Fatalf("only %d of %d windows visited", len(seen), len(windows))
	}
}
