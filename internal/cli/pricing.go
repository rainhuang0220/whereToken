package cli

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/price"
	"github.com/rainhuang0220/whereToken/internal/table"
	"github.com/rainhuang0220/whereToken/internal/vendor"
)

// `wheretoken pricing` prints the baked-in list-price card with its official
// sources. It reads the same table the cost calculator uses — there is no
// second, drift-prone copy.

type pricingModelJSON struct {
	LongFrom         int64    `json:"long_from_input_tokens,omitempty"`
	LongInputFactor  float64  `json:"long_input_factor,omitempty"`
	LongOutputFactor float64  `json:"long_output_factor,omitempty"`
	ProductOnly      bool     `json:"product_only,omitempty"`
	Source           string   `json:"source,omitempty"`
	Verified         string   `json:"verified,omitempty"`
	From             string   `json:"from,omitempty"`
	To               string   `json:"to,omitempty"`
	Model            string   `json:"model"`
	Input            float64  `json:"input"`
	CacheRead        *float64 `json:"cache_read"`
	CacheCreate      *float64 `json:"cache_create"`
	CacheCreateFree  bool     `json:"cache_create_free,omitempty"`
	Output           float64  `json:"output"`
}

type pricingVendorJSON struct {
	Vendor   string             `json:"vendor"`
	Label    string             `json:"label"`
	Source   string             `json:"source"`
	Verified string             `json:"verified"`
	Models   []pricingModelJSON `json:"models"`
}

type pricingJSON struct {
	Card      string              `json:"card"`
	Unit      string              `json:"unit"`
	Providers []pricingVendorJSON `json:"providers"`
	// Usage is set only by `pricing --usage --json`; plain --json keeps the
	// original card-only shape.
	Usage *usageJSON `json:"usage,omitempty"`
}

// usageJSON is the additive `pricing --usage --json` block: the local
// ledger's per-model usage priced against the same public card.
type usageJSON struct {
	Period  string            `json:"period"`
	Vendors []usageVendorJSON `json:"vendors"`
	Total   usageTotalJSON    `json:"total"`
	Notes   []string          `json:"notes,omitempty"`
}

type usageVendorJSON struct {
	StandardTierTokens int64 `json:"standard_fallback_tokens,omitempty"`
	LongTierTokens     int64 `json:"long_tier_tokens,omitempty"`

	CostCoverage   *float64           `json:"cost_coverage_pct,omitempty"`
	PricedTokens   int64              `json:"priced_tokens"`
	UnpricedTokens int64              `json:"unpriced_tokens,omitempty"`
	Vendor         string             `json:"vendor"`
	Label          string             `json:"label"`
	Models         []metric.ModelView `json:"models"`
}

type usageTotalJSON struct {
	StandardTierTokens int64 `json:"standard_fallback_tokens,omitempty"`
	LongTierTokens     int64 `json:"long_tier_tokens,omitempty"`

	PricedTokens int64    `json:"priced_tokens"`
	CostCoverage *float64 `json:"cost_coverage_pct,omitempty"`

	Total          int64  `json:"total"`
	TotalM         string `json:"total_m"`
	CostStatus     string `json:"cost_status"`
	CostUSD        string `json:"cost_usd,omitempty"`
	UnpricedTokens int64  `json:"unpriced_tokens,omitempty"`
}

type pricingGroup struct {
	meta price.SourceMeta
	rows []price.Rate
}

// collectPricing groups the card by vendor, keeping table order, after
// applying the --vendor / --model filters.
func collectPricing(vend, model string) []pricingGroup {
	q := price.Canonical(model)
	var out []pricingGroup
	idx := map[string]int{}
	for _, r := range price.Rates() {
		if vend != "" && r.Vendor != vend {
			continue
		}
		if q != "" && !strings.Contains(r.Model, q) && !price.MatchModel(q, r.Model) {
			continue
		}
		i, ok := idx[r.Vendor]
		if !ok {
			meta, _ := price.SourceFor(r.Source)
			meta.Vendor = r.Vendor
			out = append(out, pricingGroup{meta: meta})
			i = len(out) - 1
			idx[r.Vendor] = i
		}
		out[i].rows = append(out[i].rows, r)
	}
	return out
}

// formatRate prints a USD/1M rate with 2–4 decimals: $5.00, $0.50, $0.0750
// stays exact, never scientific notation.
func formatRate(v float64) string {
	s := strconv.FormatFloat(v, 'f', 4, 64)
	s = strings.TrimRight(s, "0")
	i := strings.IndexByte(s, '.')
	for dec := len(s) - i - 1; dec < 2; dec++ {
		s += "0"
	}
	return "$" + s
}

// rateCell renders one rate component. An unlisted component is "—"
// (unknown, not $0); a card that lists cache write as free shows $0.00 限免.
func rateCell(usd float64, free bool) string {
	if usd > 0 {
		return formatRate(usd)
	}
	if free {
		return formatRate(0) + " 限免"
	}
	return "—"
}

// ratePtr renders an unlisted component as null; a card that lists cache
// write as free keeps the real 0 so free is never confused with unknown.
func ratePtr(v float64) *float64 {
	if v <= 0 {
		return nil
	}
	f := v
	return &f
}

func ratePtrFree(v float64, free bool) *float64 {
	if v > 0 {
		return &v
	}
	if free {
		z := float64(0)
		return &z
	}
	return nil
}

func (a *App) runPricing(flags Flags, home adapter.Home) int {
	if flags.Usage {
		return a.runPricingUsage(flags, home)
	}
	groups := collectPricing(flags.Vendor, flags.Model)
	if flags.JSON {
		if err := a.writePricingJSON(catalogPayload(groups)); err != nil {
			fmt.Fprintln(a.Stderr, err.Error())
			return ExitFail
		}
		return ExitOK
	}

	if len(groups) == 0 {
		fmt.Fprintln(a.Stdout, "没有匹配的价目行：该厂家未收录或该模型无公开价（无公开价 ≠ $0）。")
		return ExitOK
	}
	ascii := table.UseASCII(flags.ASCII, a.GOOS, a.LookupEnv)
	color := table.UseColor(flags.NoColor, a.StdoutTTY, a.LookupEnv)
	style := table.BoxUnicode
	if ascii {
		style = table.BoxASCII
	}
	width := resolveWidth(flags.Width, a.LookupEnv, a.termWidth)

	var b strings.Builder
	fmt.Fprintf(&b, "whereToken pricing · 价目卡 %s · 单位 USD / 1M tokens\n", price.CardVersion)
	for _, g := range groups {
		fmt.Fprintf(&b, "\n%s（%s）\n", vendor.Label(g.meta.Vendor), g.meta.Vendor)
		fmt.Fprintf(&b, "来源 %s · 核验 %s\n", g.meta.URL, g.meta.Verified)
		headers := []string{"模型", "输入", "缓存读", "缓存写", "输出"}
		align := []table.Align{table.AlignLeft, table.AlignRight, table.AlignRight, table.AlignRight, table.AlignRight}
		if color {
			for i, h := range headers {
				headers[i] = table.Lemon(h, true)
			}
		}
		body := make([][]string, 0, len(g.rows))
		for _, r := range g.rows {
			label := r.Model
			if r.ProductOnly {
				label += " (产品价)"
			}
			if !r.To.IsZero() {
				label += " (截至 " + rateTime(r.To) + ")"
			}
			if r.Verified != "" {
				label += " (" + r.Verified + ")"
			}
			add := func(label string, row price.Rate) {
				body = append(body, []string{label, rateCell(row.Miss, false), rateCell(row.CacheRead, false), rateCell(row.CacheCreate, row.CreateFree), rateCell(row.Output, false)})
			}
			add(label, r)
			if r.LongFrom > 0 {
				add(fmt.Sprintf("  输入 ≥%d", r.LongFrom), r.LongRate())
			}
		}
		b.WriteString(table.FitRankedTable(headers, body, align, style, width))
	}
	b.WriteString("\n长档按单次输入分档，仅对应工具按产品价估算。行内日期为单独核验日，历史有效期见 --json。\n— = 该档无公开价（不会当成 $0）；限免 = 官方列出限时免费。\n")
	b.WriteString("估价按 API 或产品公开标价，不是订阅账单；核验日期是维护者核验日，不是运行日期。\n")
	fmt.Fprint(a.Stdout, b.String())
	return ExitOK
}

func rateTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func catalogPayload(groups []pricingGroup) pricingJSON {
	payload := pricingJSON{
		Card:      price.CardVersion,
		Unit:      "usd_per_1m_tokens",
		Providers: []pricingVendorJSON{},
	}
	for _, g := range groups {
		pv := pricingVendorJSON{
			Vendor:   g.meta.Vendor,
			Label:    vendor.Label(g.meta.Vendor),
			Source:   g.meta.URL,
			Verified: g.meta.Verified,
			Models:   []pricingModelJSON{},
		}
		for _, r := range g.rows {
			pv.Models = append(pv.Models, pricingModelJSON{
				LongFrom: r.LongFrom, LongInputFactor: r.LongInputFactor, LongOutputFactor: r.LongOutputFactor, ProductOnly: r.ProductOnly, Source: r.URL, Verified: r.Verified,
				From: rateTime(r.From), To: rateTime(r.To),
				Model:           r.Model,
				Input:           r.Miss,
				CacheRead:       ratePtr(r.CacheRead),
				CacheCreate:     ratePtrFree(r.CacheCreate, r.CreateFree),
				CacheCreateFree: r.CacheCreate <= 0 && r.CreateFree,
				Output:          r.Output,
			})
		}
		payload.Providers = append(payload.Providers, pv)
	}
	return payload
}

func (a *App) writePricingJSON(payload pricingJSON) error {
	enc := json.NewEncoder(a.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}

// runPricingUsage scans local ledgers exactly like the report does, then
// prices every normalized model against the same public card the catalog
// prints. Unpriced usage stays unavailable — it is never rewritten as $0.
func (a *App) runPricingUsage(flags Flags, home adapter.Home) int {
	stop := a.beginWait(flags, reportWaitLabel)
	defer func() { stop() }()
	res, cached := a.cachedReport(home)
	if !cached {
		stop()
		res = a.doScan(home, flags.Quiet, flags.Offline, flags.ASCII)
		stop = a.beginWait(flags, reportWaitLabel)
	}
	if res.Failure != "" {
		return a.scanFailure(res)
	}
	if a.Scan == nil {
		restoreBoundCursorHistoryForReport(home, &res)
	}
	now := a.Now()
	win, err := metric.ParseWindow(flags.Today, flags.Since, flags.From, flags.To, now, a.Loc)
	if err != nil {
		fmt.Fprintln(a.Stderr, err.Error())
		return ExitUsage
	}
	var events metric.Requests
	for _, e := range metric.CanonicalEvents(res.Events) {
		if win.Contains(e.Timestamp, a.Loc) && (flags.Vendor == "" || e.Vendor == flags.Vendor) {
			events = append(events, e)
		}
	}
	// Prefer a measured raw identity before alias grouping can erase effort
	// variants. Family/catalog queries keep the existing normalized lookup.
	modelQuery := flags.Model
	if exact := exactUsageModelEvents(events, modelQuery); len(exact) > 0 {
		events, modelQuery = exact, ""
	}
	sum := events.ProjectionAt(nil, now, a.Loc)
	rows := filterUsageModels(sum.ByModel, flags.Vendor, modelQuery)
	stop()
	if flags.JSON {
		payload := catalogPayload(collectPricing(flags.Vendor, flags.Model))
		payload.Usage = usagePayload(rows, win.Label)
		if cached {
			payload.Usage.Notes = []string{cachedReportNotice}
		}
		if err := a.writePricingJSON(payload); err != nil {
			fmt.Fprintln(a.Stderr, err.Error())
			return ExitFail
		}
		return ExitOK
	}
	if cached {
		fmt.Fprintln(a.Stdout, cachedReportNotice)
	}
	a.printUsageBreakdown(flags, rows, win.Label)
	return ExitOK
}

func exactUsageModelEvents(events []event.UsageEvent, query string) []event.UsageEvent {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil
	}
	var full []event.UsageEvent
	for _, e := range events {
		raw := strings.TrimSpace(e.Model)
		if strings.EqualFold(raw, query) {
			full = append(full, e)
		}
	}
	// Only a full raw id skips alias aggregation. A short query such as
	// "k3" or "grok-4.6" stays on filterUsageModels so a path-shaped or
	// longer effort id is not treated as that exact model.
	return full
}

// filterUsageModels keeps the --vendor / --model slice. A priced row matches
// the normalized card id the same fuzzy way the catalog filter matches card
// rows. An unpriced measured id is selected only by exactUsageModelEvents,
// so a shorter or path-basename query cannot add a different model's tokens.
// The unknown-model bucket matches no query.
func usageModelMatches(m metric.ModelSlice, q string) bool {
	if m.Model == "" || m.Rate == nil {
		return false
	}
	canon := price.Canonical(m.Model)
	return strings.Contains(canon, q) || price.MatchModel(q, m.Model)
}
func filterUsageModels(rows []metric.ModelSlice, vend, model string) []metric.ModelSlice {
	q := price.Canonical(model)
	var out []metric.ModelSlice
	for _, m := range rows {
		if vend != "" && m.Vendor != vend {
			continue
		}
		if q != "" && !usageModelMatches(m, q) {
			continue
		}
		out = append(out, m)
	}
	return out
}

type usageVendorGroup struct {
	id   string
	rows []metric.ModelSlice
}

// groupUsageByVendor folds the globally total-sorted ByModel rows into vendor
// sections, keeping first-appearance order (heaviest vendor first).
func groupUsageByVendor(rows []metric.ModelSlice) []usageVendorGroup {
	var out []usageVendorGroup
	idx := map[string]int{}
	for _, m := range rows {
		i, ok := idx[m.Vendor]
		if !ok {
			out = append(out, usageVendorGroup{id: m.Vendor})
			i = len(out) - 1
			idx[m.Vendor] = i
		}
		out[i].rows = append(out[i].rows, m)
	}
	return out
}

// usageTotals accumulates the 总计 row. Summed over every model row it equals
// the dashboard estimate for the window; unpriced tokens are tracked so the
// total never looks complete when part of the usage has no public price.
type usageTotals struct {
	standard, long                  int64
	fractions                       price.Fractions
	tokens, priced, unpriced, micro int64
}

func (t *usageTotals) add(m metric.ModelSlice) {
	t.standard += m.StandardTierTokens
	t.long += m.LongTierTokens
	t.tokens += m.Slice.Total()
	t.priced += m.Slice.PricedTokens
	t.unpriced += m.Slice.UnpricedTokens
	t.micro = m.Slice.AddCost(t.micro, &t.fractions)
}

func (t usageTotals) status() string { return price.Status(t.priced, t.unpriced) }

// costText renders a cost with the unavailable semantics the whole CLI
// shares: a real price, or — plus the reason when tokens have no public price.
func costText(status string, micro, unpriced int64) string {
	usd := metric.FormatCostUSD(status, micro)
	if unpriced > 0 {
		if usd == "" {
			return "— · 未计价"
		}
		return usd + " · 部分用量未计价"
	}
	if usd == "" {
		return "—"
	}
	return usd
}

func usagePayload(rows []metric.ModelSlice, period string) *usageJSON {
	u := &usageJSON{Period: period, Vendors: []usageVendorJSON{}}
	var tot usageTotals
	for _, g := range groupUsageByVendor(rows) {
		var vendorTotal usageTotals
		vg := usageVendorJSON{Vendor: g.id, Label: vendor.Label(g.id), Models: []metric.ModelView{}}
		for _, m := range g.rows {
			tot.add(m)
			vendorTotal.add(m)
			vg.Models = append(vg.Models, metric.ViewModel(m))
		}
		vg.StandardTierTokens, vg.LongTierTokens = vendorTotal.standard, vendorTotal.long
		vg.CostCoverage = metric.CostCoverage(vendorTotal.priced, vendorTotal.tokens)
		vg.PricedTokens, vg.UnpricedTokens = vendorTotal.priced, vendorTotal.unpriced
		u.Vendors = append(u.Vendors, vg)
	}
	u.Total = usageTotalJSON{
		StandardTierTokens: tot.standard, LongTierTokens: tot.long,
		Total:        tot.tokens,
		TotalM:       metric.FormatM(tot.tokens),
		CostStatus:   tot.status(),
		CostUSD:      metric.FormatCostUSD(tot.status(), tot.micro),
		PricedTokens: tot.priced, CostCoverage: metric.CostCoverage(tot.priced, tot.tokens),
		UnpricedTokens: tot.unpriced,
	}
	return u
}

func (a *App) printUsageBreakdown(flags Flags, rows []metric.ModelSlice, period string) {
	ascii := table.UseASCII(flags.ASCII, a.GOOS, a.LookupEnv)
	color := table.UseColor(flags.NoColor, a.StdoutTTY, a.LookupEnv)
	style := table.BoxUnicode
	if ascii {
		style = table.BoxASCII
	}
	width := resolveWidth(flags.Width, a.LookupEnv, a.termWidth)

	var b strings.Builder
	b.WriteString("单价单位：美元 / 每百万 tokens（USD per 1M tokens）\n")
	fmt.Fprintf(&b, "周期：%s\n", period)
	if len(rows) == 0 {
		b.WriteString("\n该范围没有可估价的用量。\n")
		fmt.Fprint(a.Stdout, b.String())
		return
	}
	var tot usageTotals
	for _, g := range groupUsageByVendor(rows) {
		var subtotal usageTotals
		for _, m := range g.rows {
			subtotal.add(m)
		}
		fmt.Fprintf(&b, "\n%s（%s） · 估价覆盖率 %s\n", vendor.Label(g.id), g.id, metric.CoverageText(subtotal.priced, subtotal.tokens))
		headers := []string{"模型", "未命中", "缓存读", "缓存写", "输出", "覆盖率", "估价"}
		align := []table.Align{table.AlignLeft, table.AlignRight, table.AlignRight, table.AlignRight, table.AlignRight, table.AlignRight, table.AlignRight}
		if color {
			for i, h := range headers {
				headers[i] = table.Lemon(h, true)
			}
		}
		body := make([][]string, 0, len(g.rows))
		for _, m := range g.rows {
			tot.add(m)
			body = append(body, usageModelRow(m))
		}
		b.WriteString(table.FitRankedTable(headers, body, align, style, width))
	}
	fmt.Fprintf(&b, "\n总计 %s · 估价 %s\n", metric.FormatM(tot.tokens), costText(tot.status(), tot.micro, tot.unpriced))
	fmt.Fprintf(&b, "估价覆盖率 %s · 已计价 %s / %s\n", metric.CoverageText(tot.priced, tot.tokens), metric.FormatM(tot.priced), metric.FormatM(tot.tokens))
	if tot.standard > 0 {
		fmt.Fprintf(&b, "其中 %s 无法逐次分档，按对应模型基础档估算。\n", metric.FormatM(tot.standard))
	}
	if tot.long > 0 {
		fmt.Fprintf(&b, "已确认长档 %s（含该次输出）。\n", metric.FormatM(tot.long))
	}
	b.WriteString("单元格显示用量 × 单价。多档或部分计价时不列统一单价。未匹配型号、缺单价的用量未计价。\n")
	b.WriteString("估价按 API 或产品公开标价，不是订阅账单；只计入有公开价的用量。\n")
	fmt.Fprint(a.Stdout, b.String())
}

func usageModelRow(m metric.ModelSlice) []string {
	var miss, cacheRead, cacheCreate, output float64
	free := false
	// A partial row mixes priced and unpriced events. Showing the card rate
	// beside the whole component would price tokens the card does not cover.
	if r := m.Rate; r != nil && !m.MixedRates && m.Slice.UnpricedTokens == 0 {
		miss, cacheRead, cacheCreate, output = r.Miss, r.CacheRead, r.CacheCreate, r.Output
		free = r.CreateFree
	}
	suffix := ""
	if m.MixedRates {
		suffix = " · 分档"
	}
	if m.StandardTierTokens > 0 {
		suffix += " · 含基础档估算"
	}
	return []string{
		table.Truncate(m.Slice.Label, 36),
		usageCell(m.Slice.Miss, miss, false),
		usageCell(m.Slice.CacheRead, cacheRead, false),
		usageCell(m.Slice.CacheCreate, cacheCreate, free),
		usageCell(m.Slice.Output, output, false),
		metric.CoverageText(m.PricedTokens, m.Total()),
		costText(m.Slice.CostStatus, m.Slice.CostMicro, m.Slice.UnpricedTokens) + suffix,
	}
}

// usageCell pairs the tokens burned in one category with the card rate behind
// them. No tokens is — (nothing burned); tokens without a listed rate end in
// × — (unknown, never $0); a card-listed free component says 限免.
func usageCell(tokens int64, usdPerM float64, free bool) string {
	if tokens <= 0 {
		return "—"
	}
	return metric.FormatM(tokens) + " × " + rateCell(usdPerM, free)
}
