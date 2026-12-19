package codex

import (
	"math"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func valid(u event.CodexCounts) bool {
	// With cache writes, the total's inclusion convention is ambiguous.
	return u.InputTokens >= 0 && u.CachedInputTokens >= 0 && u.CachedInputTokens <= u.InputTokens &&
		u.CacheWriteInputTokens == 0 && u.OutputTokens >= 0 && u.ReasoningOutputTokens >= 0 &&
		u.ReasoningOutputTokens <= u.OutputTokens && u.TotalTokens > 0 &&
		u.InputTokens <= math.MaxInt64-u.OutputTokens && u.TotalTokens == u.InputTokens+u.OutputTokens
}

func difference(a, b event.CodexCounts) event.CodexCounts {
	return event.CodexCounts{InputTokens: a.InputTokens - b.InputTokens, CachedInputTokens: a.CachedInputTokens - b.CachedInputTokens,
		CacheWriteInputTokens: a.CacheWriteInputTokens - b.CacheWriteInputTokens, OutputTokens: a.OutputTokens - b.OutputTokens,
		ReasoningOutputTokens: a.ReasoningOutputTokens - b.ReasoningOutputTokens, TotalTokens: a.TotalTokens - b.TotalTokens}
}

func proof(prev, cur tokenUsage, last *tokenUsage, first bool) *event.CodexProof {
	p := &event.CodexProof{Total: event.CodexCounts(cur), First: first}
	if last != nil {
		p.Last = event.CodexCounts(*last)
	}
	before := event.CodexCounts(prev)
	p.Delta = difference(p.Total, before)
	p.Inclusive = valid(p.Total) && (prev == (tokenUsage{}) || valid(before)) && valid(p.Delta)
	return p
}

// Reconcile works on the complete batch, not file traversal order. The
// per-file checkpoint retains the full cumulative counters for ledger CAS.
func Reconcile(rows []event.UsageEvent) {
	type key struct {
		model string
		total event.CodexCounts
	}
	prior := make(map[key]int)
	for i, e := range rows {
		p := e.Codex
		if e.Source != "codex" || p == nil || !p.Inclusive || !valid(p.Total) || e.Model == "" || e.SessionID == "" || e.Timestamp.IsZero() {
			continue
		}
		k := key{e.Model, p.Total}
		if _, ok := prior[k]; ok {
			prior[k] = -1
		} else {
			prior[k] = i
		}
	}
	for i := range rows {
		e := &rows[i]
		p := e.Codex
		if e.Source != "codex" || p == nil || !p.Inclusive || p.Mixed > 0 {
			continue
		}
		// Never mutate the proof shared with the per-file checkpoint.
		resolved := *p
		resolved.Inherited = false
		e.Codex = &resolved
		// Reasoning is a subset only when the source's declared total proves it.
		e.Output = p.Delta.OutputTokens
		e.Miss = p.Delta.InputTokens - p.Delta.CachedInputTokens
		e.CacheRead = p.Delta.CachedInputTokens
		e.Reasoning = p.Delta.ReasoningOutputTokens
		if !p.First || !valid(p.Last) || p.Last.InputTokens == 0 || p.Last.OutputTokens == 0 || e.Timestamp.IsZero() {
			continue
		}
		base := difference(p.Total, p.Last)
		if !valid(base) || base.InputTokens == 0 || base.CachedInputTokens == 0 || base.OutputTokens == 0 || base.ReasoningOutputTokens == 0 {
			continue
		}
		j, ok := prior[key{e.Model, base}]
		if !ok || j < 0 || rows[j].SessionID == e.SessionID || !rows[j].Timestamp.Before(e.Timestamp) {
			continue
		}
		resolved.Inherited = true
		e.Miss = p.Last.InputTokens - p.Last.CachedInputTokens
		e.CacheRead = p.Last.CachedInputTokens
		e.Output = p.Last.OutputTokens
		e.Reasoning = p.Last.ReasoningOutputTokens
	}
}
