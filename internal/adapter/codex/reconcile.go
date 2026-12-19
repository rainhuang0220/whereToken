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

type prefixKey struct {
	model string
	total event.CodexCounts
}

// PrefixIndex resolves a unique earlier counter in another session. The
// parser and historical evidence check share the same matching rule.
type PrefixIndex struct {
	rows  []event.UsageEvent
	prior map[prefixKey]int
}

func IndexPrefixes(rows []event.UsageEvent) PrefixIndex {
	prior := make(map[prefixKey]int)
	for i, e := range rows {
		p := e.Codex
		if e.Source != "codex" || p == nil || !p.Inclusive || !valid(p.Total) || e.Model == "" || e.SessionID == "" || e.Timestamp.IsZero() {
			continue
		}
		k := prefixKey{e.Model, p.Total}
		if _, ok := prior[k]; ok {
			prior[k] = -1
		} else {
			prior[k] = i
		}
	}
	return PrefixIndex{rows, prior}
}

func (p PrefixIndex) Match(child event.UsageEvent, base event.CodexCounts) (event.UsageEvent, bool) {
	j, ok := p.prior[prefixKey{child.Model, base}]
	if !ok || j < 0 || p.rows[j].SessionID == child.SessionID || !p.rows[j].Timestamp.Before(child.Timestamp) {
		return event.UsageEvent{}, false
	}
	return p.rows[j], true
}

// Reconcile works on the complete batch, not file traversal order. The
// per-file checkpoint retains the full cumulative counters for ledger CAS.
func Reconcile(rows []event.UsageEvent) {
	prior := IndexPrefixes(rows)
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
		if _, ok := prior.Match(*e, base); !ok {
			continue
		}
		resolved.Inherited = true
		e.Miss = p.Last.InputTokens - p.Last.CachedInputTokens
		e.CacheRead = p.Last.CachedInputTokens
		e.Output = p.Last.OutputTokens
		e.Reasoning = p.Last.ReasoningOutputTokens
	}
}

// CorrectionCounters verifies the raw counter origin for a historical
// correction. A last-only observation starts at zero. For an inherited
// prefix the origin is the parent counter, which the ledger must also match
// against a distinct, earlier session.
func CorrectionCounters(p *event.CodexProof) (anchor, total event.CodexCounts, ok bool) {
	if p == nil || p.Unresolved || p.Format != event.CodexFormat || !consistent(p.Delta) {
		return
	}
	total = p.Total
	if p.Standalone {
		if p.Total != (event.CodexCounts{}) || p.Mixed != 0 || p.Inherited {
			return
		}
		total = p.Delta
	}
	anchor = difference(total, p.Delta)
	if !consistent(total) || !consistent(anchor) || p.Inclusive != (valid(total) && valid(p.Delta) && (anchor == (event.CodexCounts{}) || valid(anchor))) {
		return
	}
	if p.Inherited {
		if !p.First || !p.Inclusive || p.Mixed != 0 || p.Total != p.Delta || !valid(p.Last) || p.Last.InputTokens == 0 || p.Last.OutputTokens == 0 {
			return
		}
		anchor = difference(total, p.Last)
		if !valid(anchor) || anchor.InputTokens == 0 || anchor.CachedInputTokens == 0 || anchor.OutputTokens == 0 || anchor.ReasoningOutputTokens == 0 {
			return
		}
	}
	return anchor, total, true
}
