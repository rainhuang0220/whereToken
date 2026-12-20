package report

import (
	"fmt"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
)

// Coverage and the last day with tokens are separate facts. A current
// API window may include cached days, and a retained day can use a synthetic
// noon timestamp. Neither proves when the latest collection succeeded.
type cursorAccountHistory struct {
	retained, measured bool
	last               time.Time
}

func (h *cursorAccountHistory) observe(e event.UsageEvent) {
	if e.Derivation != event.DeriveRetained && e.Derivation != event.DeriveProviderAPI {
		return
	}
	h.measured = true
	h.retained = h.retained || e.Derivation == event.DeriveRetained
	if (e.Miss > 0 || e.CacheRead > 0 || e.CacheCreate > 0 || e.Output > 0) && e.Timestamp.After(h.last) {
		h.last = e.Timestamp
	}
}

func (h cursorAccountHistory) note(loc *time.Location) string {
	msg := "Cursor · Token 列含历史保留账号用量"
	if !h.last.IsZero() {
		msg += "，最近有用量的账号记录日 " + h.last.In(loc).Format(time.DateOnly)
	}
	return msg + "，缺失日期的用量未知。请求和回合按本机记录。"
}

// cursorHistoryNote describes only the canonical events in the current
// report filters. The retained marker proves no model attribution; a
// normal unknown model is not, by itself, unallocated historical usage.
func cursorHistoryNote(events []event.UsageEvent) string {
	var total int64
	var first, last time.Time
	for _, e := range events {
		if e.Source != "cursor" || strings.TrimSpace(e.Model) != "" || !strings.Contains(e.RequestID, "history-unallocated") {
			continue
		}
		// Match aggregation's saturated addition and exclude reasoning.
		for _, value := range [...]int64{e.Miss, e.CacheRead, e.CacheCreate, e.Output} {
			total = (metric.Slice{Miss: total, Output: value}).Total()
		}
		if e.Timestamp.IsZero() {
			continue
		}
		stamp := e.Timestamp.UTC()
		if first.IsZero() || stamp.Before(first) {
			first = stamp
		}
		if last.IsZero() || stamp.After(last) {
			last = stamp
		}
	}
	if total == 0 {
		return ""
	}
	if first.IsZero() {
		return fmt.Sprintf("Cursor · 历史未分配 %s Token；UTC 记录日未知（非完整覆盖）", metric.FormatCount(total))
	}
	return fmt.Sprintf("Cursor · 历史未分配 %s Token；UTC 记录日 %s … %s（仅有记录日，非完整覆盖）", metric.FormatCount(total), first.Format("2006-01-02"), last.Format("2006-01-02"))
}
