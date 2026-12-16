package metric

import (
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func modelRow(rows []ModelSlice, vendor, model string) *ModelSlice {
	for i := range rows {
		if rows[i].Vendor == vendor && rows[i].Model == model {
			return &rows[i]
		}
	}
	return nil
}

func TestByModelTwoModelsSameVendor(t *testing.T) {
	events := []event.UsageEvent{
		{Source: "claude", Vendor: "anthropic", Model: "claude-opus-4.6", RequestID: "a",
			Miss: 1_000_000, CacheRead: 2_000_000, CacheCreate: 100_000, Output: 50_000},
		{Source: "claude", Vendor: "anthropic", Model: "claude-sonnet-4.5", RequestID: "b",
			Miss: 500_000, CacheRead: 1_000_000, Output: 100_000},
	}
	sum := Aggregate(events, nil)
	if len(sum.ByModel) != 2 {
		t.Fatalf("by_model rows=%d %+v", len(sum.ByModel), sum.ByModel)
	}
	// Sorted by Total desc: opus 3.15M > sonnet 1.6M.
	if sum.ByModel[0].Model != "claude-opus-4.6" || sum.ByModel[1].Model != "claude-sonnet-4.5" {
		t.Fatalf("order %+v", sum.ByModel)
	}
	opus := &sum.ByModel[0]
	if opus.ID != "claude-opus-4.6" || opus.Label != "claude-opus-4.6" || opus.Vendor != "anthropic" {
		t.Fatalf("opus identity %+v", opus)
	}
	if opus.Rate == nil || opus.Rate.Model != "opus-4.6" {
		t.Fatalf("opus rate %+v", opus.Rate)
	}
	// opus-4.6 card: 5 / 0.50 / 6.25 / 25 USD per 1M.
	if opus.MissCostMicro != 5_000_000 || opus.CacheReadCostMicro != 1_000_000 ||
		opus.CacheCreateCostMicro != 625_000 || opus.OutputCostMicro != 1_250_000 {
		t.Fatalf("opus costs %+v", opus)
	}
	if opus.CostMicro != 7_875_000 || opus.CostStatus != "complete" {
		t.Fatalf("opus total %+v", opus)
	}
	sonnet := &sum.ByModel[1]
	if sonnet.Rate == nil || sonnet.Rate.Model != "sonnet-4.5" {
		t.Fatalf("sonnet rate %+v", sonnet.Rate)
	}
	// sonnet-4.5 card: 3 / 0.30 / 3.75 / 15 USD per 1M.
	if sonnet.MissCostMicro != 1_500_000 || sonnet.CacheReadCostMicro != 300_000 ||
		sonnet.CacheCreateCostMicro != 0 || sonnet.OutputCostMicro != 1_500_000 {
		t.Fatalf("sonnet costs %+v", sonnet)
	}
	if sonnet.CostMicro != 3_300_000 {
		t.Fatalf("sonnet total %+v", sonnet)
	}
	if got := opus.CostMicro + sonnet.CostMicro; got != sum.All.CostMicro {
		t.Fatalf("by_model cost %d != all %d", got, sum.All.CostMicro)
	}
}

func TestByModelGroupsVersionFirstIDs(t *testing.T) {
	events := []event.UsageEvent{
		{Source: "cursor", Vendor: "anthropic", Model: "claude-4.6-opus-high-thinking", RequestID: "a", Miss: 100, Output: 10},
		{Source: "cursor", Vendor: "anthropic", Model: "claude-opus-4.6", RequestID: "b", Miss: 200, Output: 20},
	}
	sum := Aggregate(events, nil)
	if len(sum.ByModel) != 1 {
		t.Fatalf("rows=%d %+v", len(sum.ByModel), sum.ByModel)
	}
	row := &sum.ByModel[0]
	if row.Model != "claude-opus-4.6" || row.Label != "claude-opus-4.6" || row.Vendor != "anthropic" {
		t.Fatalf("row %+v", row)
	}
	if row.Total() != 330 {
		t.Fatalf("total=%d", row.Total())
	}
	if row.Rate == nil || row.Rate.Model != "opus-4.6" {
		t.Fatalf("rate %+v", row.Rate)
	}
}

func TestByModelUnknownModelBucket(t *testing.T) {
	events := []event.UsageEvent{
		{Source: "cursor", Vendor: "cursor", Model: "auto", RequestID: "a", Miss: 400_000, Output: 40_000},
		{Source: "claude", Vendor: "anthropic", Model: "claude-sonnet-4.5", RequestID: "b", Miss: 1_000_000},
	}
	sum := Aggregate(events, nil)
	unknown := modelRow(sum.ByModel, "cursor", "auto")
	if unknown == nil {
		t.Fatalf("no unknown bucket %+v", sum.ByModel)
	}
	if unknown.Label != "auto" || unknown.Rate != nil {
		t.Fatalf("unknown bucket %+v", unknown)
	}
	if unknown.CostStatus != "unavailable" || unknown.UnpricedTokens != 440_000 || unknown.CostMicro != 0 {
		t.Fatalf("unknown cost %+v", unknown)
	}
	var cost int64
	for _, m := range sum.ByModel {
		cost += m.CostMicro
	}
	if cost != sum.All.CostMicro {
		t.Fatalf("by_model cost %d != all %d", cost, sum.All.CostMicro)
	}
	v := ViewModel(*unknown)
	if v.CostUSD != "" {
		t.Fatalf("unknown must omit $0: %+v", v)
	}
	if v.UnitPrices.Miss != nil || v.UnitPrices.CacheRead != nil ||
		v.UnitPrices.CacheCreate != nil || v.UnitPrices.Output != nil {
		t.Fatalf("unknown unit prices must be nil: %+v", v.UnitPrices)
	}
}

func TestByModelCreateFreeCard(t *testing.T) {
	events := []event.UsageEvent{
		{Source: "zai", Vendor: "zhipu", Model: "glm-5", RequestID: "a",
			Miss: 1_000_000, CacheRead: 1_000_000, CacheCreate: 500_000, Output: 1_000_000},
	}
	sum := Aggregate(events, nil)
	row := modelRow(sum.ByModel, "zhipu", "glm-5")
	if row == nil {
		t.Fatalf("no glm-5 row %+v", sum.ByModel)
	}
	// glm-5 card: 1.0 / 0.20 / 0 (CreateFree) / 3.2 USD per 1M.
	if row.CostStatus != "complete" || row.CostMicro != 4_400_000 {
		t.Fatalf("glm-5 cost %+v", row)
	}
	v := ViewModel(*row)
	if v.Vendor != "zhipu" {
		t.Fatalf("vendor %q", v.Vendor)
	}
	up := v.UnitPrices
	if up.Miss == nil || *up.Miss != 1.0 {
		t.Fatalf("miss unit %+v", up.Miss)
	}
	if up.CacheRead == nil || *up.CacheRead != 0.2 {
		t.Fatalf("cache_read unit %+v", up.CacheRead)
	}
	if up.CacheCreate == nil || *up.CacheCreate != 0 {
		t.Fatalf("free cache_create must be non-nil 0: %+v", up.CacheCreate)
	}
	if up.Output == nil || *up.Output != 3.2 {
		t.Fatalf("output unit %+v", up.Output)
	}
}

func TestViewModelUnlistedComponentNil(t *testing.T) {
	events := []event.UsageEvent{
		{Source: "codex", Vendor: "openai", Model: "gpt-5", RequestID: "a", Miss: 1_000_000, Output: 100_000},
	}
	sum := Aggregate(events, nil)
	row := modelRow(sum.ByModel, "openai", "gpt-5")
	if row == nil {
		t.Fatalf("no gpt-5 row %+v", sum.ByModel)
	}
	v := ViewModel(*row)
	if v.UnitPrices.CacheCreate != nil {
		t.Fatalf("unlisted cache_create must be nil: %+v", v.UnitPrices)
	}
	if v.UnitPrices.Miss == nil || *v.UnitPrices.Miss != 1.25 {
		t.Fatalf("miss unit %+v", v.UnitPrices.Miss)
	}
	if v.UnitPrices.CacheRead == nil || *v.UnitPrices.CacheRead != 0.125 {
		t.Fatalf("cache_read unit %+v", v.UnitPrices.CacheRead)
	}
	if v.UnitPrices.Output == nil || *v.UnitPrices.Output != 10 {
		t.Fatalf("output unit %+v", v.UnitPrices.Output)
	}
	if v.CostUSD != "$2.2500" || v.CostStatus != "complete" {
		t.Fatalf("view %+v", v)
	}
}

func TestByModelKeepsDistinctMeasuredModelsWithoutPrice(t *testing.T) {
	events := []event.UsageEvent{
		{Source: "cursor", Vendor: "xai", Model: "grok-bot-automation", RequestID: "measured-a", Miss: 10, CacheRead: 100, Output: 1},
		{Source: "cursor", Vendor: "xai", Model: "cursor-grok-4.6-xhigh-unlisted", RequestID: "measured-b", Miss: 20, CacheRead: 200, Output: 2},
		{Source: "cursor", Vendor: "unknown", Model: "default", RequestID: "unresolved-route", Miss: 30, Output: 3},
		{Source: "cursor", Vendor: "unknown", RequestID: "history", Miss: 40, Output: 4},
	}
	sum := Aggregate(events, nil)
	want := map[string]int64{"xai\x00grok-bot-automation": 111, "xai\x00cursor-grok-4.6-xhigh-unlisted": 222, "unknown\x00default": 33, "unknown\x00": 44}
	for _, m := range sum.ByModel {
		key := m.Vendor + "\x00" + m.Model
		n, ok := want[key]
		if !ok || m.Total() != n {
			t.Fatalf("lost measured model identity: %+v", m)
		}
		if m.Rate != nil || m.CostStatus != "unavailable" || m.UnpricedTokens != n || m.CostMicro != 0 {
			t.Fatalf("unpriced model must not acquire a rate: %+v", m)
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatalf("missing measured model rows: %v", want)
	}
	if sum.All.Total() != 410 || sum.All.UnpricedTokens != 410 {
		t.Fatalf("token accounting changed: %+v", sum.All)
	}
}

func TestByModelRateAvailabilityDoesNotDependOnEventOrder(t *testing.T) {
	before := event.UsageEvent{Source: "cursor", Vendor: "openai", Model: "gpt-5", RequestID: "before-card", Timestamp: time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC), Miss: 100}
	after := before
	after.RequestID = "after-card"
	after.Timestamp = time.Date(2026, 8, 16, 0, 0, 0, 0, time.UTC)
	for _, events := range [][]event.UsageEvent{{before, after}, {after, before}} {
		sum := Aggregate(events, nil)
		if len(sum.ByModel) != 1 {
			t.Fatalf("same identity duplicated: %+v", sum.ByModel)
		}
		m := sum.ByModel[0]
		if m.Rate == nil || m.PricedTokens != 100 || m.UnpricedTokens != 100 || m.Total() != 200 || m.CostStatus != "partial" {
			t.Fatalf("order-dependent price metadata: %+v", m)
		}
		if m.CostMicro != sum.All.CostMicro || m.PricedTokens+m.UnpricedTokens != m.Total() {
			t.Fatalf("model price diverged from the event charge: model=%+v all=%+v", m, sum.All)
		}
		view := ViewModel(m)
		if view.UnitPrices.Miss != nil || view.UnitPrices.CacheRead != nil || view.UnitPrices.CacheCreate != nil || view.UnitPrices.Output != nil {
			t.Fatalf("partial row published a unit price: %+v", view.UnitPrices)
		}
	}
}

func TestByModelAxesConserveTokensAcrossVendorsAndOrder(t *testing.T) {
	base := []event.UsageEvent{
		{Source: "cursor", Vendor: "moonshot", Model: "kimi-code/k3", RequestID: "slash", Miss: 7},
		{Source: "cursor", Vendor: "moonshot", Model: "k3", RequestID: "raw", Miss: 9},
		{Source: "cursor", Vendor: "xai", Model: "k3", RequestID: "other", Miss: 11},
		{Source: "cursor", Vendor: "unknown", Model: "default", RequestID: "route", Miss: 3},
		{Source: "cursor", Vendor: "unknown", RequestID: "blank", Miss: 5},
		{Source: "cursor", Vendor: "xai", Model: "grok-bot-automation", RequestID: "dup", Miss: 10, Output: 1},
		{Source: "cursor", Vendor: "xai", Model: "grok-bot-automation", RequestID: "dup", Miss: 10, Output: 4},
	}
	orders := [][]event.UsageEvent{base, reverseEvents(base)}
	var first int64
	for i, events := range orders {
		sum := Aggregate(events, nil)
		var modelSum, vendorSum, priced, unpriced int64
		seen := map[string]int64{}
		for _, m := range sum.ByModel {
			modelSum += m.Total()
			priced += m.PricedTokens
			unpriced += m.UnpricedTokens
			seen[m.Vendor+"\x00"+m.Model] = m.Total()
			if m.Model == "kimi-k3" && (m.Label != "kimi-k3" || m.Rate == nil) {
				t.Fatalf("slash identity lost: %+v", m)
			}
		}
		for _, v := range sum.ByVendor {
			vendorSum += v.Total()
		}
		if modelSum != vendorSum || modelSum != sum.All.Total() || priced+unpriced != sum.All.Total() {
			t.Fatalf("order %d broke conservation model=%d vendor=%d all=%d priced=%d unpriced=%d", i, modelSum, vendorSum, sum.All.Total(), priced, unpriced)
		}
		if seen["moonshot\x00k3"] != 9 || seen["xai\x00k3"] != 11 || seen["moonshot\x00kimi-k3"] != 7 || seen["unknown\x00default"] != 3 || seen["unknown\x00"] != 5 {
			t.Fatalf("identity mix order %d: %+v", i, seen)
		}
		// Same request id keeps the max component, not the sum.
		if seen["xai\x00grok-bot-automation"] != 14 {
			t.Fatalf("duplicate request counted twice: %d", seen["xai\x00grok-bot-automation"])
		}
		if i == 0 {
			first = modelSum
		} else if modelSum != first {
			t.Fatalf("reorder changed total %d -> %d", first, modelSum)
		}
	}
}

func reverseEvents(in []event.UsageEvent) []event.UsageEvent {
	out := make([]event.UsageEvent, len(in))
	for i := range in {
		out[i] = in[len(in)-1-i]
	}
	return out
}

func TestMixedContextRatesAndCostCoverage(t *testing.T) {
	a := event.UsageEvent{Vendor: "openai", Model: "gpt-6.3-astra", Miss: 100000, RequestID: "a"}
	b := a
	b.RequestID = "b"
	b.Miss = 300000
	c := a
	c.RequestID = "c"
	c.Model = "unknown"
	s := Aggregate([]event.UsageEvent{a, b, c}, nil)
	m := ViewModel(s.ByModel[0])
	if !m.MixedRates || m.UnitPrices.Miss != nil || m.CostUSD != "$5.6000" {
		t.Fatal(m)
	}
	v := View(s.All)
	if v.PricedTokens != 400000 || v.UnpricedTokens != 100000 || v.CostCoverage == nil || *v.CostCoverage != 80 {
		t.Fatal(v)
	}
	if CoverageText(0, 0) != "—" || CoverageText(1, 6) != "16.67%" {
		t.Fatal("coverage")
	}
}

func TestCachePriceIndependentOfRequestSplitting(t *testing.T) {
	var rows []event.UsageEvent
	for i := range 1000 {
		rows = append(rows, event.UsageEvent{Source: "codex", Vendor: "openai", Model: "gpt-6.1-sol", RequestID: string(rune(i + 100)), CacheRead: 1})
	}
	s := Aggregate(rows, nil)
	if s.All.CacheReadCostMicro != 100 || s.All.CostMicro != 100 || s.ByModel[0].CostMicro != 100 || s.BySourceVendor[0].CostMicro != 100 {
		t.Fatalf("fractional cache charges lost: %+v", s.All)
	}
}

func TestFallbackCoverageKeepsActualVolume(t *testing.T) {
	a := event.UsageEvent{Source: "grok", Vendor: "xai", Model: "grok-4.7-build-fast", RequestID: "one", GrokCalls: 1, Miss: 300000, Output: 100}
	b := a
	b.RequestID = "many"
	b.GrokCalls = 2
	s := Aggregate([]event.UsageEvent{a, b}, nil)
	for _, v := range []SliceView{View(s.All), View(s.BySource[0]), View(s.ByVendor[0]), ViewModel(s.ByModel[0]).SliceView} {
		if v.Total != 600200 || v.PricedTokens != 600200 || v.StandardTierTokens != 300100 || v.LongTierTokens != 300100 || v.CostUSD != "$3.0030" {
			t.Fatalf("%+v", v)
		}
	}
}
