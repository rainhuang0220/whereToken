package metric

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/price"
	"github.com/rainhuang0220/whereToken/internal/vendor"
)

type Slice struct {
	costFraction                          price.Fractions
	ID, Label                             string
	Miss, CacheRead, CacheCreate, Output  int64
	Requests, UserTurns                   int64
	Records                               int64
	Derivation                            string
	Quality                               event.Quality
	CostMicro                             int64
	MissCostMicro, CacheReadCostMicro     int64
	CacheCreateCostMicro, OutputCostMicro int64
	StandardTierTokens, LongTierTokens    int64
	PricedTokens, UnpricedTokens          int64
	CostStatus                            string
}

// AddCost combines model subtotals without discarding partial microdollars.
func (s Slice) AddCost(micro int64, fractions *price.Fractions) int64 {
	micro = satAdd(micro, s.CostMicro)
	for _, n := range fractions.Add(s.costFraction) {
		micro = satAdd(micro, n)
	}
	return micro
}

func (s Slice) Total() int64 {
	return satAdd(satAdd(s.Miss, s.CacheRead), satAdd(s.CacheCreate, s.Output))
}

type SourceVendor struct {
	costFraction                             price.Fractions
	Source, Vendor, SourceLabel, VendorLabel string
	Miss, CacheRead, CacheCreate, Output     int64
	Requests                                 int64
	Quality                                  event.Quality
	CostMicro                                int64
	StandardTierTokens, LongTierTokens       int64
	PricedTokens, UnpricedTokens             int64
	CostStatus                               string
}

func (s SourceVendor) Total() int64 {
	return satAdd(satAdd(s.Miss, s.CacheRead), satAdd(s.CacheCreate, s.Output))
}

type Summary struct {
	All            Slice
	BySource       []Slice
	ByVendor       []Slice
	BySourceVendor []SourceVendor
	ByModel        []ModelSlice
	Calendar       Calendar
	DrillAll       DrillPack
	DrillBySource  map[string]DrillPack
	DrillByVendor  map[string]DrillPack
}

// ModelSlice aggregates one model identity within one vendor.
// A priced event uses the normalized card id from price.Resolve.
// A measured model with no matching card keeps its raw id and a nil Rate.
// Only a blank model name uses Model "" and Label (未知模型).
// Rate is the first successful card for that identity. It names the card;
// per-event charges still decide which tokens are priced. Cost is never $0
// just because the rate is missing.
type ModelSlice struct {
	Slice
	Vendor, Model string
	Rate          *price.Rate
	MixedRates    bool
}

// UnitPriceView lists the card rates behind a model row, USD per 1M tokens.
// A nil component is unlisted on the card — distinct from a listed 0 (free,
// e.g. Z.ai cache-write storage).
type UnitPriceView struct {
	Miss        *float64 `json:"miss,omitempty"`
	CacheRead   *float64 `json:"cache_read,omitempty"`
	CacheCreate *float64 `json:"cache_create,omitempty"`
	Output      *float64 `json:"output,omitempty"`
}

type ModelView struct {
	SliceView
	Vendor     string        `json:"vendor"`
	MixedRates bool          `json:"mixed_rates,omitempty"`
	UnitPrices UnitPriceView `json:"unit_prices"`
}

func ViewModel(m ModelSlice) ModelView {
	v := ModelView{SliceView: View(m.Slice), Vendor: m.Vendor, MixedRates: m.MixedRates}
	// A partial row still carries the card for the priced events. Publishing
	// that rate, including a listed 0, would present it as the price of the
	// unpriced tokens too.
	if m.UnpricedTokens > 0 || m.MixedRates {
		return v
	}
	if r := m.Rate; r != nil {
		v.UnitPrices.Miss = listedRate(r.Miss)
		v.UnitPrices.CacheRead = listedRate(r.CacheRead)
		v.UnitPrices.Output = listedRate(r.Output)
		if r.CacheCreate > 0 || r.CreateFree {
			cc := r.CacheCreate
			v.UnitPrices.CacheCreate = &cc
		}
	}
	return v
}

// listedRate exposes a listed (>0) card rate; an unlisted component stays
// nil so the UI never mistakes missing pricing for free.
func listedRate(usdPerM float64) *float64 {
	if usdPerM <= 0 {
		return nil
	}
	return &usdPerM
}

type SliceView struct {
	StandardTierTokens int64 `json:"standard_fallback_tokens,omitempty"`
	LongTierTokens     int64 `json:"long_tier_tokens,omitempty"`

	ID                 string   `json:"id"`
	Label              string   `json:"label"`
	Miss               int64    `json:"miss"`
	CacheRead          int64    `json:"cache_read"`
	CacheCreate        int64    `json:"cache_create"`
	Output             int64    `json:"output"`
	Total              int64    `json:"total"`
	MissM              string   `json:"miss_m"`
	CacheReadM         string   `json:"cache_read_m"`
	CacheCreateM       string   `json:"cache_create_m"`
	OutputM            string   `json:"output_m"`
	TotalM             string   `json:"total_m"`
	HitRate            *float64 `json:"hit_rate"`
	HitRateText        string   `json:"hit_rate_text"`
	Requests           int64    `json:"requests"`
	UserTurns          int64    `json:"user_turns"`
	Records            int64    `json:"records,omitempty"`
	Derivation         string   `json:"derivation,omitempty"`
	Quality            string   `json:"quality"`
	Error              string   `json:"error,omitempty"`
	CostStatus         string   `json:"cost_status,omitempty"`
	CostUSD            string   `json:"cost_usd,omitempty"`
	MissCostUSD        string   `json:"miss_cost_usd,omitempty"`
	CacheReadCostUSD   string   `json:"cache_read_cost_usd,omitempty"`
	CacheCreateCostUSD string   `json:"cache_create_cost_usd,omitempty"`
	OutputCostUSD      string   `json:"output_cost_usd,omitempty"`
	PricedTokens       int64    `json:"priced_tokens"`
	CostCoverage       *float64 `json:"cost_coverage_pct,omitempty"`
	UnpricedTokens     int64    `json:"unpriced_tokens,omitempty"`
}

// CostCoverage measures the priced share of token volume, not request count.
func CostCoverage(priced, total int64) *float64 {
	if total <= 0 {
		return nil
	}
	p := float64(priced) * 100 / float64(total)
	return &p
}

func CoverageText(priced, total int64) string {
	p := CostCoverage(priced, total)
	if p == nil {
		return "—"
	}
	if priced > 0 && *p < .01 {
		return "<0.01%"
	}
	if priced < total && *p > 99.99 {
		return ">99.99%"
	}
	return fmt.Sprintf("%.2f%%", *p)
}

// TokenFacts separates a measured zero from missing usage. Total stays an
// integer either way: known false means that integer is not a measurement.
func TokenFacts(q event.Quality, total int64) (bool, string) {
	switch {
	case q == event.QualityAbsent, q == event.QualityDegraded && total == 0, q == event.QualityEstimated && total == 0:
		return false, "unavailable"
	case q == event.QualityDegraded, q == event.QualityEstimated:
		return true, "partial"
	default:
		return true, "available"
	}
}

func View(s Slice) SliceView {
	v := SliceView{
		ID:           s.ID,
		Label:        s.Label,
		Miss:         s.Miss,
		CacheRead:    s.CacheRead,
		CacheCreate:  s.CacheCreate,
		Output:       s.Output,
		Total:        s.Total(),
		MissM:        FormatM(s.Miss),
		CacheReadM:   FormatM(s.CacheRead),
		CacheCreateM: FormatM(s.CacheCreate),
		OutputM:      FormatM(s.Output),
		TotalM:       FormatM(s.Total()),
		HitRateText:  "—",
		Requests:     s.Requests,
		UserTurns:    s.UserTurns,
		Records:      s.Records,
		Derivation:   s.Derivation,
		Quality:      string(s.Quality),
	}
	if known, _ := TokenFacts(s.Quality, s.Total()); !known {
		v.TotalM = "不可用"
	}
	st := s.CostStatus
	if st == "" {
		st = price.Status(s.PricedTokens, s.UnpricedTokens)
	}
	v.CostStatus = st
	if usd := FormatCostUSD(st, s.CostMicro); usd != "" {
		v.CostUSD = usd
		v.MissCostUSD = formatCostPart(s.MissCostMicro)
		v.CacheReadCostUSD = formatCostPart(s.CacheReadCostMicro)
		v.CacheCreateCostUSD = formatCostPart(s.CacheCreateCostMicro)
		v.OutputCostUSD = formatCostPart(s.OutputCostMicro)
	}
	v.StandardTierTokens, v.LongTierTokens = s.StandardTierTokens, s.LongTierTokens
	v.PricedTokens = s.PricedTokens
	v.CostCoverage = CostCoverage(s.PricedTokens, s.Total())
	v.UnpricedTokens = s.UnpricedTokens
	if pct, ok := HitRate(s.Miss, s.CacheRead, s.CacheCreate); ok {
		v.HitRate = &pct
		v.HitRateText = fmt.Sprintf("%.1f%%", pct)
	}
	return v
}

func FormatCostUSD(status string, micro int64) string {
	if status != price.StatusComplete && !(status == price.StatusPartial && micro > 0) {
		return ""
	}
	return formatCostPart(micro)
}

func formatCostPart(micro int64) string {
	if micro <= 0 {
		return ""
	}
	return price.FormatUSD(micro)
}

// CostSlice merges and prices events without building calendar or drill.
func CostSlice(events []event.UsageEvent) Slice {
	return CanonicalEvents(events).CostSlice()
}

func (merged Requests) CostSlice() Slice {
	all := Slice{ID: "all", Label: "合计"}
	for _, e := range merged {
		addSlice(&all, e, price.Event(e))
	}
	finishCost(&all)
	return all
}

func Aggregate(events []event.UsageEvent, turns []event.TurnEvent) Summary {
	return AggregateAt(events, turns, time.Now(), time.Local)
}

// Requests is the result of reconciling a complete stream, before filtering.
// Subsets remain canonical. Never convert unmerged adapter rows to Requests.
type Requests []event.UsageEvent

// In selects complete requests. The receiver is read-only and may be reused
// for comparisons, so window queries cannot mutate the original scan.
func (rows Requests) In(w Window, loc *time.Location) Requests {
	if w.IsAll() {
		return rows
	}
	var out Requests
	for _, e := range rows {
		if w.Contains(e.Timestamp, loc) {
			out = append(out, e)
		}
	}
	return out
}

// CanonicalEvents collapses repeated stream rows for one source/request into
// the same max-per-component event used by AggregateAt. The canonical event
// is assigned to the latest row's timestamp, so every calendar/window places
// the entire request on one local day. The returned slice owns its storage.
func CanonicalEvents(events []event.UsageEvent) Requests {
	return mergeByRequest(events)
}

// AggregateAt is Aggregate with an explicit clock for the calendar window.
func AggregateAt(events []event.UsageEvent, turns []event.TurnEvent, now time.Time, loc *time.Location) Summary {
	return CanonicalEvents(events).AggregateAt(turns, now, loc)
}

// AggregateProjectionAt produces the same totals, calendar, sources, vendors,
// and models as AggregateAt, but omits drill-by-session maps. Public Profile
// snapshots never use drill tables: building hundreds of thousands of session
// maps five times per snapshot can consume minutes of CPU needlessly.
// Terminal model rows and portraits use DrillAll.Models, which both paths retain.
func AggregateProjectionAt(events []event.UsageEvent, turns []event.TurnEvent, now time.Time, loc *time.Location) Summary {
	return CanonicalEvents(events).ProjectionAt(turns, now, loc)
}

func (rows Requests) AggregateAt(turns []event.TurnEvent, now time.Time, loc *time.Location) Summary {
	return rows.aggregateAt(turns, now, loc, true)
}

func (rows Requests) ProjectionAt(turns []event.TurnEvent, now time.Time, loc *time.Location) Summary {
	return rows.aggregateAt(turns, now, loc, false)
}

func (merged Requests) aggregateAt(turns []event.TurnEvent, now time.Time, loc *time.Location, withDrill bool) Summary {
	if loc == nil {
		loc = time.Local
	}

	all := Slice{ID: "all", Label: "合计"}
	bySource := map[string]*Slice{}
	byVendor := map[string]*Slice{}
	byCross := map[string]*SourceVendor{}
	byModel := map[string]*ModelSlice{}
	srcDerive := map[string]map[string]struct{}{}
	allDerive := map[string]struct{}{}

	drill := newDrill()
	for _, e := range merged {
		ch, rate, modelID, matched := price.Quote(e)
		drill.add(e, ch, loc, withDrill)
		addSlice(&all, e, ch)
		src := getSlice(bySource, e.Source, sourceLabel(e.Source))
		addSlice(src, e, ch)
		src.Records++
		if e.Derivation != "" {
			if srcDerive[e.Source] == nil {
				srcDerive[e.Source] = map[string]struct{}{}
			}
			srcDerive[e.Source][e.Derivation] = struct{}{}
			allDerive[e.Derivation] = struct{}{}
		}
		vend := getSlice(byVendor, e.Vendor, vendor.Label(e.Vendor))
		addSlice(vend, e, ch)
		key := e.Source + "\x00" + e.Vendor
		cross := byCross[key]
		if cross == nil {
			cross = &SourceVendor{
				Source:      e.Source,
				Vendor:      e.Vendor,
				SourceLabel: sourceLabel(e.Source),
				VendorLabel: vendor.Label(e.Vendor),
			}
			byCross[key] = cross
		}
		cross.Miss = satAdd(cross.Miss, e.Miss)
		cross.CacheRead = satAdd(cross.CacheRead, e.CacheRead)
		cross.CacheCreate = satAdd(cross.CacheCreate, e.CacheCreate)
		cross.Output = satAdd(cross.Output, e.Output)
		if !e.SkipRequest {
			cross.Requests++
		}
		cross.Quality = CombinedQuality(cross.Quality, e.Quality)
		toks := satAdd(satAdd(e.Miss, e.CacheRead), satAdd(e.CacheCreate, e.Output))
		if ch.OK {
			cross.CostMicro = satAdd(cross.CostMicro, ch.Micro)
			for _, carry := range cross.costFraction.Add(ch.Fractions) {
				cross.CostMicro = satAdd(cross.CostMicro, carry)
			}
			cross.PricedTokens = satAdd(cross.PricedTokens, toks)
			if ch.StandardFallback {
				cross.StandardTierTokens = satAdd(cross.StandardTierTokens, toks)
			}
			if ch.LongTier {
				cross.LongTierTokens = satAdd(cross.LongTierTokens, toks)
			}
		} else if toks > 0 {
			cross.UnpricedTokens = satAdd(cross.UnpricedTokens, toks)
		}
		model := modelSlice(byModel, e, rate, modelID, matched)
		addSlice(&model.Slice, e, ch)
	}

	for _, t := range turns {
		all.UserTurns++
		src := getSlice(bySource, t.Source, sourceLabel(t.Source))
		src.UserTurns++
	}

	all.Records = int64(len(merged))
	all.Derivation = joinKeys(allDerive)
	finishCost(&all)
	sum := Summary{All: all}
	for _, s := range bySource {
		s.Derivation = joinKeys(srcDerive[s.ID])
		finishCost(s)
		sum.BySource = append(sum.BySource, *s)
	}
	for _, s := range byVendor {
		finishCost(s)
		sum.ByVendor = append(sum.ByVendor, *s)
	}
	for _, s := range byCross {
		s.CostStatus = price.Status(s.PricedTokens, s.UnpricedTokens)
		sum.BySourceVendor = append(sum.BySourceVendor, *s)
	}
	for _, s := range byModel {
		finishCost(&s.Slice)
		sum.ByModel = append(sum.ByModel, *s)
	}
	sort.Slice(sum.BySource, func(i, j int) bool {
		a, b := sum.BySource[i], sum.BySource[j]
		if a.Total() == b.Total() {
			return a.ID < b.ID
		}
		return a.Total() > b.Total()
	})
	sort.Slice(sum.ByVendor, func(i, j int) bool {
		a, b := sum.ByVendor[i], sum.ByVendor[j]
		if a.Total() == b.Total() {
			return a.ID < b.ID
		}
		return a.Total() > b.Total()
	})
	sort.Slice(sum.BySourceVendor, func(i, j int) bool {
		a, b := sum.BySourceVendor[i], sum.BySourceVendor[j]
		if a.Total() == b.Total() {
			return a.Source < b.Source || a.Source == b.Source && a.Vendor < b.Vendor
		}
		return a.Total() > b.Total()
	})
	sort.Slice(sum.ByModel, func(i, j int) bool {
		a, b := sum.ByModel[i], sum.ByModel[j]
		if a.Total() == b.Total() {
			return a.Model < b.Model || a.Model == b.Model && a.Vendor < b.Vendor
		}
		return a.Total() > b.Total()
	})
	sum.Calendar = BuildCalendar(merged, loc, now)
	sum.DrillAll, sum.DrillBySource, sum.DrillByVendor = drill.finish(turns, withDrill)
	return sum
}

func usableTokens(e event.UsageEvent) bool {
	return e.Miss >= 0 && e.CacheRead >= 0 && e.CacheCreate >= 0 && e.Output >= 0
}

func satAdd(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}

func mergeByRequest(events []event.UsageEvent) []event.UsageEvent {
	out := make([]event.UsageEvent, 0, len(events))
	type identity struct{ source, request string }
	index := make(map[identity]int, len(events))
	for _, e := range events {
		if !usableTokens(e) {
			continue
		}
		if e.RequestID == "" {
			out = append(out, e)
			continue
		}
		key := identity{e.Source, e.RequestID}
		if i, ok := index[key]; ok {
			out[i] = maxEvent(out[i], e)
			continue
		}
		index[key] = len(out)
		out = append(out, e)
	}
	return out
}

func maxEvent(a, b event.UsageEvent) event.UsageEvent {
	if a.GrokCalls != b.GrokCalls || a.Miss != b.Miss || a.CacheRead != b.CacheRead || a.CacheCreate != b.CacheCreate || a.Output != b.Output {
		a.GrokCalls = 0
	}
	a.SkipRequest = a.SkipRequest || b.SkipRequest
	if a.Derivation == "" {
		a.Derivation = b.Derivation
	}
	if a.Model == "" {
		a.Model = b.Model
	}
	if a.Vendor == "" {
		a.Vendor = b.Vendor
	}
	if b.Miss > a.Miss {
		a.Miss = b.Miss
	}
	if b.CacheRead > a.CacheRead {
		a.CacheRead = b.CacheRead
	}
	if b.CacheCreate > a.CacheCreate {
		a.CacheCreate = b.CacheCreate
	}
	if b.Output > a.Output {
		a.Output = b.Output
	}
	if b.Reasoning > a.Reasoning {
		a.Reasoning = b.Reasoning
	}
	a.Quality = CombinedQuality(a.Quality, b.Quality)
	if a.Timestamp.IsZero() || (!b.Timestamp.IsZero() && b.Timestamp.After(a.Timestamp)) {
		a.Timestamp = b.Timestamp
	}
	return a
}

// CombinedQuality retains degraded or estimated evidence in mixed buckets.
// It applies to observed rows. Missing sources are reported separately.
func CombinedQuality(a, b event.Quality) event.Quality {
	if qualityRank(b) > qualityRank(a) {
		return b
	}
	return a
}

func qualityRank(q event.Quality) int {
	switch q {
	case event.QualityDegraded:
		return 3
	case event.QualityEstimated:
		return 2
	case event.QualityAuthoritative:
		return 1
	default:
		return 0
	}
}

// addSlice folds one merged event into s. ch must be price.Event(e) for the
// same event; callers price once per event and share the charge across axes.
func addSlice(s *Slice, e event.UsageEvent, ch price.Charge) {
	s.Miss = satAdd(s.Miss, e.Miss)
	s.CacheRead = satAdd(s.CacheRead, e.CacheRead)
	s.CacheCreate = satAdd(s.CacheCreate, e.CacheCreate)
	s.Output = satAdd(s.Output, e.Output)
	if !e.SkipRequest {
		s.Requests++
	}
	s.Quality = CombinedQuality(s.Quality, e.Quality)
	toks := satAdd(satAdd(e.Miss, e.CacheRead), satAdd(e.CacheCreate, e.Output))
	if ch.OK {
		carry := s.costFraction.Add(ch.Fractions)
		s.CostMicro = satAdd(s.CostMicro, ch.Micro)
		for _, n := range carry {
			s.CostMicro = satAdd(s.CostMicro, n)
		}
		s.MissCostMicro = satAdd(satAdd(s.MissCostMicro, ch.Miss), carry[0])
		s.CacheReadCostMicro = satAdd(satAdd(s.CacheReadCostMicro, ch.CacheRead), carry[1])
		s.CacheCreateCostMicro = satAdd(satAdd(s.CacheCreateCostMicro, ch.CacheCreate), carry[2])
		s.OutputCostMicro = satAdd(satAdd(s.OutputCostMicro, ch.Output), carry[3])
		s.PricedTokens = satAdd(s.PricedTokens, toks)
		if ch.StandardFallback {
			s.StandardTierTokens = satAdd(s.StandardTierTokens, toks)
		}
		if ch.LongTier {
			s.LongTierTokens = satAdd(s.LongTierTokens, toks)
		}
		return
	}
	if toks > 0 {
		s.UnpricedTokens = satAdd(s.UnpricedTokens, toks)
	}
}

func finishCost(s *Slice) {
	s.CostStatus = price.Status(s.PricedTokens, s.UnpricedTokens)
}

func getSlice(m map[string]*Slice, id, label string) *Slice {
	if s, ok := m[id]; ok {
		return s
	}
	s := &Slice{ID: id, Label: label}
	m[id] = s
	return s
}

// unknownModelLabel is reserved for missing model identity. A measured model
// without a public price retains its raw id and unavailable cost.
const unknownModelLabel = "(未知模型)"

// Resolved aliases share the price card's normalized identity. Unpriced models
// retain their measured identity; price availability must never erase it.
func modelSlice(m map[string]*ModelSlice, e event.UsageEvent, rate price.Rate, norm string, priced bool) *ModelSlice {
	id := norm
	if !priced {
		id = strings.TrimSpace(e.Model)
	}
	key := e.Vendor + "\x00" + id
	if s, ok := m[key]; ok {
		// The same identity can precede its public card. Keep the first
		// successful rate even when the unpriced event arrived first.
		if priced && s.Rate != nil && *s.Rate != rate {
			s.MixedRates = true
		}
		if priced && s.Rate == nil {
			r := rate
			s.Rate = &r
		}
		return s
	}
	label := id
	if label == "" {
		label = unknownModelLabel
	}
	s := &ModelSlice{Vendor: e.Vendor, Model: id, Slice: Slice{ID: id, Label: label}}
	if priced {
		r := rate
		s.Rate = &r
	}
	m[key] = s
	return s
}

func sourceLabel(id string) string { return adapter.Label(id) }

func SourceLabel(id string) string { return sourceLabel(id) }

func KnownSourceIDs() []string { return adapter.KnownIDs() }

// Source aliases are static catalog data. Resolve them once at startup;
// otherwise Profile coverage checks would rebuild Catalog and normalize every
// catalog label for each of hundreds of thousands of usage events.
var sourceLookup = func() map[string]string {
	out := map[string]string{}
	for _, tool := range adapter.Catalog() {
		for _, alias := range []string{tool.ID, tool.Label} {
			key := compactName(alias)
			if key == "" {
				continue
			}
			// Preserve the registry's first-match behavior on collisions.
			if _, exists := out[key]; !exists {
				out[key] = tool.ID
			}
		}
	}
	return out
}()

func LookupSource(name string) (string, bool) {
	id, ok := sourceLookup[compactName(name)]
	return id, ok
}

func joinKeys(m map[string]struct{}) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func compactName(s string) string {
	var b []rune
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if r == ' ' || r == '-' || r == '_' {
			continue
		}
		b = append(b, r)
	}
	return string(b)
}
