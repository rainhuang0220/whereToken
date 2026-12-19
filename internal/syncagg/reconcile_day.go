package syncagg

import (
	"math"
	"slices"

	"github.com/rainhuang0220/whereToken/internal/event"
)

// Compare nonnegative components independently. A matching grand total
// cannot establish that cache reads, output or requests were preserved.
type measures struct {
	tokens          [4]int64
	requests, turns int64
}

func (m *measures) add(r DailyModel) bool {
	for i, n := range [4]int64{r.Miss, r.CacheRead, r.CacheCreate, r.Output} {
		if n < 0 || n > math.MaxInt64-m.tokens[i] {
			return false
		}
		m.tokens[i] += n
	}
	if r.Requests < 0 || r.Requests > math.MaxInt64-m.requests || r.UserTurns < 0 {
		return false
	}
	m.requests += r.Requests
	m.turns = max(m.turns, r.UserTurns)
	return true
}

func reviewKey(r DailyModel) rowKey {
	return rowKey{r.SourceScope, r.Tool, r.SourceKeyHash, r.Date, r.Vendor, r.Model}
}

func sameMeasures(a, b DailyModel) bool {
	return a.Miss == b.Miss && a.CacheRead == b.CacheRead && a.CacheCreate == b.CacheCreate && a.Output == b.Output && a.Requests == b.Requests && a.UserTurns == b.UserTurns
}

func hasTokens(r DailyModel) bool {
	return r.Miss != 0 || r.CacheRead != 0 || r.CacheCreate != 0 || r.Output != 0
}

// ReviewDay checks the complete submitted tool-day against the old aggregates.
// It returns a fresh slice: matching global rows retain their original metadata,
// including the revision and derivation of the other device's observation.
func ReviewDay(before, submitted []DailyModel) ([]DailyModel, string) {
	if len(before) == 0 || len(submitted) == 0 {
		return nil, ""
	}
	day := submitted[0]
	revision := day.Revision
	var oldTotals, newTotals measures
	prior := make(map[rowKey]DailyModel, len(before))
	next := make(map[rowKey]DailyModel, len(submitted))
	hashes := map[SourceScope]string{}
	check := func(r DailyModel) bool {
		if r.Tool != day.Tool || r.Date != day.Date || r.SourceKeyHash == "" {
			return false
		}
		if hash := hashes[r.SourceScope]; hash != "" && hash != r.SourceKeyHash {
			return false
		}
		hashes[r.SourceScope] = r.SourceKeyHash
		return true
	}
	for _, r := range before {
		if !check(r) || r.Revision <= 0 || revision <= r.Revision {
			return nil, ""
		}
		prior[reviewKey(r)] = r
	}
	after := slices.Clone(submitted)
	var added, removed, unrelated bool
	for i, r := range submitted {
		if !check(r) || revision != r.Revision || !newTotals.add(r) {
			return nil, ""
		}
		k := reviewKey(r)
		next[k] = r
		if old, ok := prior[k]; !ok {
			added = true
		} else if r.SourceScope == ScopeAccountGlobal && sameMeasures(old, r) {
			after[i] = old
		}
	}
	if len(prior) != len(before) || len(next) != len(submitted) {
		return nil, ""
	}

	var reason string
	for _, old := range before {
		k := reviewKey(old)
		r, kept := next[k]
		if !kept {
			removed = true
		}
		// A retained token observation may move to a matching Cursor
		// account row. Local requests and turns may not move with it.
		if global := hashes[ScopeAccountGlobal]; global != "" && old.Tool == "cursor" && old.SourceScope == ScopeDeviceLocal && hasTokens(old) && !hasTokens(r) {
			if old.Derivation != event.DeriveRetained || old.Requests != r.Requests || old.UserTurns != r.UserTurns {
				return nil, ""
			}
			k.scope, k.hash = ScopeAccountGlobal, global
			g, ok := next[k]
			if !ok || (g.Derivation != event.DeriveProviderAPI && g.Derivation != event.DeriveRetained) || g.Requests != 0 || g.UserTurns != 0 || g.Miss != old.Miss || g.CacheRead != old.CacheRead || g.CacheCreate != old.CacheCreate || g.Output != old.Output {
				return nil, ""
			}
			if existing, ok := prior[k]; ok {
				if !sameMeasures(existing, g) || (existing.Derivation != event.DeriveProviderAPI && existing.Derivation != event.DeriveRetained) {
					return nil, ""
				}
				old.Miss, old.CacheRead, old.CacheCreate, old.Output = 0, 0, 0, 0
				reason = "cursor_duplicate"
			} else if reason == "" {
				reason = "cursor_scope"
			}
		} else if kept && (r.Miss < old.Miss || r.CacheRead < old.CacheRead || r.CacheCreate < old.CacheCreate || r.Output < old.Output || r.Requests < old.Requests || r.UserTurns < old.UserTurns) {
			// An unrelated rename cannot authorize a drop on a retained key.
			return nil, ""
		} else if !kept || !sameMeasures(old, r) {
			unrelated = true
		}
		if !oldTotals.add(old) {
			return nil, ""
		}
	}
	if oldTotals != newTotals {
		return nil, ""
	}
	if reason != "" && !unrelated {
		return after, reason
	}
	if reason == "" && removed && added && len(hashes) == 1 {
		return after, "model_rekey"
	}
	return nil, ""
}
