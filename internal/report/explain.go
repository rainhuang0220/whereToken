package report

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
)

// Explanation is an allowlist. It never carries an event, account, file,
// request/session key, error string or prompt into the report.
type Explanation struct {
	Miss           int64          `json:"miss"`
	CacheRead      int64          `json:"cache_read"`
	CacheCreate    int64          `json:"cache_create"`
	Output         int64          `json:"output"`
	UnpricedTokens int64          `json:"unpriced_tokens"`
	Contributions  []Contribution `json:"contributions"`
}

type Contribution struct {
	Source string `json:"source"`
	Origin string `json:"origin"`
	Total  int64  `json:"total"`
}

func originOf(e event.UsageEvent) string {
	switch {
	case e.Derivation == event.DeriveRetained:
		return "retained"
	case e.Derivation == event.DeriveProviderAPI || e.Source == "trae" && strings.HasPrefix(e.RequestID, "trae-api:"):
		return "account"
	default:
		return "local"
	}
}

// The window, canonical requests and price coverage must be identical to
// those of the parent report. Never show an equation on saturated totals.
func explain(rows metric.Requests, all metric.Slice) *Explanation {
	if all.Total() == math.MaxInt64 {
		return nil
	}
	x := &Explanation{Miss: all.Miss, CacheRead: all.CacheRead, CacheCreate: all.CacheCreate, Output: all.Output, UnpricedTokens: all.Total() - all.PricedTokens, Contributions: []Contribution{}}
	type sourceOrigin struct{ source, origin string }
	totals := make(map[sourceOrigin]int64)
	for _, e := range rows {
		n := (metric.Slice{Miss: e.Miss, CacheRead: e.CacheRead, CacheCreate: e.CacheCreate, Output: e.Output}).Total()
		if n > 0 {
			totals[sourceOrigin{e.Source, originOf(e)}] += n
		}
	}
	for key, n := range totals {
		x.Contributions = append(x.Contributions, Contribution{key.source, key.origin, n})
	}
	slices.SortFunc(x.Contributions, func(a, b Contribution) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.Source, b.Source), cmp.Compare(a.Origin, b.Origin))
	})
	return x
}

func writeExplanation(b *strings.Builder, snap Snapshot, width int) {
	x := snap.Explanation
	b.WriteByte('\n')
	title := "核算明细 · " + snap.Period
	if snap.Coverage == "partial" {
		title += " · 仅含已知用量"
	}
	writeWrapped(b, title, width)
	writeWrapped(b, "未命中输入 + 缓存读取 + 缓存写入 + 输出（推理不重复计入）", width)
	writeWrapped(b, fmt.Sprintf("%d + %d + %d + %d = %d", x.Miss, x.CacheRead, x.CacheCreate, x.Output, snap.Total), width)
	labels := map[string]string{"local": "本机账本", "account": "账号明细", "retained": "保留历史"}
	for _, row := range x.Contributions {
		writeWrapped(b, fmt.Sprintf("  %s · %s  %d", metric.SourceLabel(row.Source), labels[row.Origin], row.Total), width)
	}
	if x.UnpricedTokens > 0 {
		writeWrapped(b, fmt.Sprintf("缺少完整单价的 %d Token 已计入用量，未计入估价。", x.UnpricedTokens), width)
	}
}
