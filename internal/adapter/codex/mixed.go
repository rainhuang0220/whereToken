package codex

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

const MixedWarning = "codex: MIXED_COUNTERS_UNRESOLVED"

// The legacy parser assigned a key only to emitted records. Keep that
// sequence independent of the new parser, including skipped duplicates,
// resets and rows now fully represented by the preceding calls.
type legacyKeys struct {
	total, last         tokenUsage
	haveTotal, haveLast bool
	seq, ordinal        int
}

func (k *legacyKeys) next(total, last *tokenUsage) string {
	k.ordinal++
	switch {
	case total != nil:
		if k.haveTotal && !total.advances(k.total) {
			return "v4-" + strconv.Itoa(k.ordinal)
		}
		k.total, k.haveTotal = *total, true
	case last != nil:
		if k.haveLast && k.last == *last {
			return "v4-" + strconv.Itoa(k.ordinal)
		}
		k.last, k.haveLast = *last, true
		if !k.haveTotal {
			k.total, k.haveTotal = *last, true
		}
	}
	k.seq++
	return strconv.Itoa(k.seq)
}

type rolloutState struct {
	keys            legacyKeys
	model           string
	turn            int
	turnID          string
	seenIDs         map[string]tokenUsage
	duplicates      []*event.CodexProof
	base            tokenUsage
	anchored, reset bool
	pending         int
	lastID          string
	lastTurn        int
}

func (s *rolloutState) count(path string, ts time.Time, p eventPayload, rows *[]event.UsageEvent) {
	total, last := p.Info.Total, p.Info.Last
	if total == nil && last == nil {
		return
	}
	key := s.keys.next(total, last)
	id := p.RequestID
	if id == "" {
		id = p.ResponseID
	}
	if id == "" {
		id = p.Info.RequestID
	}
	n := len(*rows)
	if total == nil {
		conflict := false
		if id != "" {
			if s.seenIDs == nil {
				s.seenIDs = map[string]tokenUsage{}
			}
			if prior, ok := s.seenIDs[id]; ok {
				if prior == *last && strings.HasPrefix(key, "v4-") {
					return
				}
				// An old persisted row or a changed payload needs review.
				conflict = true
			} else {
				s.seenIDs[id] = *last
			}
		}
		if n > 0 && !s.reset {
			prev := (*rows)[n-1]
			sameID := id != "" && id == s.lastID
			if prev.Codex.Standalone && prev.Codex.Delta == event.CodexCounts(*last) && (sameID || id == "" && s.lastID == "" && s.turn == s.lastTurn) {
				// An identical unkeyed payload is not proof of another call. Flag
				// different timestamps instead of silently asserting an identity.
				if !sameID && !ts.Equal(prev.Timestamp) && !prev.Codex.Unresolved {
					s.duplicates = append(s.duplicates, prev.Codex)
					prev.Codex.Unresolved = true
				}
				return
			}
		}
		ev := proof(tokenUsage{}, *last, nil, false)
		ev.Total = event.CodexCounts{}
		ev.Standalone = true
		ev.Unresolved = conflict || !coherent(ev.Delta)
		*rows = append(*rows, newUsage(path, s.model, ts, key, tokenUsage{}, *last, ev))
		s.lastID, s.lastTurn = id, s.turn
		if !s.anchored || s.reset {
			// Retain the established last-only bootstrap. The first later total
			// can confirm it but cannot prove an earlier pre-rollout prefix.
			s.base, s.anchored, s.reset = *last, true, false
		} else {
			s.pending++
		}
		return
	}
	cur := *total
	if cur == (tokenUsage{}) {
		// A recorded zero is an explicit new counter origin. A smaller
		// nonzero snapshot alone cannot distinguish a reset from stale data.
		s.base, s.pending, s.reset, s.anchored = cur, 0, true, true
		s.duplicates = nil
		return
	}
	if s.anchored && !cur.advances(s.base) {
		if cur != s.base && n > 0 {
			(*rows)[n-1].Codex.Unresolved = true
		}
		return
	}
	ev := proof(s.base, cur, last, !s.anchored)
	row := newUsage(path, s.model, ts, key, s.base, cur, ev)
	*rows = append(*rows, row)
	if !coherent(ev.Delta) {
		ev.Unresolved = true
	}
	if s.pending > 0 {
		// A later snapshot can settle unkeyed copies. On a conflict
		// keep the warning on the closing snapshot instead.
		for _, prior := range s.duplicates {
			prior.Unresolved = false
		}
		s.duplicates = nil
		ev.Mixed = s.pending
		_, net, ok := MixedAmounts(*rows, n)
		if !ok || net.Derivation == event.CodexReplay && id != "" && s.lastID != "" && id != s.lastID {
			ev.Mixed = 0
			ev.Unresolved = true
		} else {
			(*rows)[n] = net
		}
	}
	s.base, s.anchored, s.pending, s.reset = cur, true, 0, false
	s.lastID = ""
}

func coherent(c event.CodexCounts) bool {
	return c.InputTokens >= 0 && c.CachedInputTokens >= 0 && c.CachedInputTokens <= c.InputTokens && c.CacheWriteInputTokens >= 0 && c.OutputTokens >= 0 && c.ReasoningOutputTokens >= 0
}

// A declared total on either side must agree with a supported counting
// convention. Missing totals carry no evidence about reasoning inclusion.
func consistent(c event.CodexCounts) bool {
	if !coherent(c) || c.InputTokens > math.MaxInt64-c.OutputTokens || c.OutputTokens > math.MaxInt64-c.ReasoningOutputTokens {
		return false
	}
	if c.TotalTokens == 0 {
		return true
	}
	remainder := c.TotalTokens - (c.InputTokens + c.OutputTokens)
	return c.TotalTokens > 0 && (remainder == 0 || remainder == c.ReasoningOutputTokens)
}

// MixedAmounts reconstructs the old contribution and the unallocated
// remainder using the complete per-file proof. It is used again at the
// ledger boundary before authorizing any downward correction.
func MixedAmounts(rows []event.UsageEvent, i int) (old, net event.UsageEvent, ok bool) {
	e := rows[i]
	p := e.Codex
	if p == nil || p.Format != event.CodexFormat || p.Mixed <= 0 || p.Mixed >= i || p.First || p.Standalone || p.Unresolved || e.Timestamp.IsZero() || !coherent(p.Delta) {
		return
	}
	anchor := rows[i-p.Mixed-1]
	if anchor.Codex == nil || anchor.Codex.Unresolved || anchor.Codex.Format != event.CodexFormat || anchor.Source != "codex" || anchor.SessionID != e.SessionID || anchor.Timestamp.IsZero() {
		return
	}
	base := anchor.Codex.Total
	if anchor.Codex.Standalone {
		base = anchor.Codex.Delta
	}
	if !consistent(base) || !consistent(p.Total) || !consistent(p.Last) || difference(p.Total, base) != p.Delta {
		return
	}
	old = e
	old.SkipRequest = false
	old.Derivation = event.DeriveDerived
	d := p.Delta
	old.Miss, old.CacheRead, old.CacheCreate = d.InputTokens-d.CachedInputTokens, d.CachedInputTokens, d.CacheWriteInputTokens
	old.Output, old.Reasoning = d.OutputTokens, d.ReasoningOutputTokens
	if !p.Inclusive {
		old.Output += old.Reasoning
	}
	net = old
	prev := anchor.Timestamp
	for _, part := range rows[i-p.Mixed : i] {
		q := part.Codex
		if part.Source != "codex" || part.SessionID != e.SessionID || q == nil || q.Format != event.CodexFormat || !q.Standalone || q.Unresolved || !consistent(q.Delta) || part.Timestamp.Before(prev) || part.Timestamp.After(e.Timestamp) {
			return
		}
		d = difference(d, q.Delta)
		if !coherent(d) || part.Miss < 0 || part.CacheRead < 0 || part.CacheCreate < 0 || part.Output < 0 || part.Reasoning < 0 || net.Miss < part.Miss || net.CacheRead < part.CacheRead || net.CacheCreate < part.CacheCreate || net.Output < part.Output || net.Reasoning < part.Reasoning {
			return
		}
		net.Miss -= part.Miss
		net.CacheRead -= part.CacheRead
		net.CacheCreate -= part.CacheCreate
		net.Output -= part.Output
		net.Reasoning -= part.Reasoning
		prev = part.Timestamp
	}
	empty := net.Miss == 0 && net.CacheRead == 0 && net.CacheCreate == 0 && net.Output == 0 && net.Reasoning == 0
	if p.Last != (event.CodexCounts{}) {
		// A final explicit call can be either the last pending call or a
		// separate call contributing to the remaining cumulative delta.
		if empty && p.Last != rows[i-1].Codex.Delta || !empty && !coherent(difference(d, p.Last)) {
			return
		}
	}
	if empty {
		net.Derivation = event.CodexReplay
		net.SkipRequest = true
	}
	return old, net, true
}

// Visible removes reconciliation markers only after the ledger has had
// the opportunity to restore a reverted correction or a conflicting fact.
func Visible(rows []event.UsageEvent) ([]event.UsageEvent, int) {
	out := rows[:0]
	pending := 0
	for _, e := range rows {
		if e.Source == "codex" {
			if e.Codex != nil && e.Codex.Unresolved {
				pending++
			}
			if e.Derivation == event.CodexReplay {
				continue
			}
		}
		out = append(out, e)
	}
	return out, pending
}

// MarkLegacyMixed identifies a standalone-to-cumulative transition in a
// pre-v4 checkpoint. It lacks IDs, resets and skipped observations, so only
// rereading the rollout can authorize a correction.
func MarkLegacyMixed(rows []event.UsageEvent) {
	var previous string
	for i, e := range rows {
		p := e.Codex
		if e.Source != "codex" || p == nil || p.Format >= event.CodexFormat {
			previous = ""
			continue
		}
		if p.Total == (event.CodexCounts{}) && p.Delta != (event.CodexCounts{}) {
			previous = e.SessionID
			continue
		}
		if previous != "" && previous == e.SessionID {
			q := *p
			q.Unresolved = true
			rows[i].Codex = &q
		}
		previous = ""
	}
}
