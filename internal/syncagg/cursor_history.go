package syncagg

import (
	"math"
	"slices"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

// A Cursor history exchange can carry only positive account measurements.
// Request and turn counts remain on the original device.
func CursorRows(rows []DailyModel, source string) bool {
	if len(rows) == 0 || !ValidReviewID(source) {
		return false
	}
	var total int64
	for _, r := range rows {
		if r.Tool != "cursor" || r.SourceScope != ScopeAccountGlobal || r.SourceKeyHash != source ||
			r.Requests != 0 || r.UserTurns != 0 || !hasTokens(r) || (r.Derivation != event.DeriveRetained && r.Derivation != event.DeriveProviderAPI) {
			return false
		}
		for _, n := range []int64{r.Miss, r.CacheRead, r.CacheCreate, r.Output} {
			if n < 0 || n > math.MaxInt64-total {
				return false
			}
			total += n
		}
	}
	return true
}

// CursorDay allows growth under unchanged keys, or a one-to-one relabel
// that preserves every old four-component vector. Mixing a relabel and
// growth would make an old model disappearing indistinguishable from loss.
func CursorDay(old, proposed []DailyModel) ([]DailyModel, bool) {
	if len(proposed) == 0 {
		return nil, false
	}
	first := proposed[0]
	if !CursorRows(proposed, first.SourceKeyHash) || len(old) > 0 && !CursorRows(old, first.SourceKeyHash) {
		return nil, false
	}
	var latest int64
	prior := map[rowKey]DailyModel{}
	for _, r := range old {
		latest = max(latest, r.Revision)
		if r.Date != first.Date {
			return nil, false
		}
		prior[reviewKey(r)] = r
	}
	after := slices.Clone(proposed)
	var additions []DailyModel
	grew := false
	for i, r := range proposed {
		if r.Date != first.Date || r.Revision != first.Revision {
			return nil, false
		}
		k := reviewKey(r)
		if prev, ok := prior[k]; ok {
			delete(prior, k)
			if sameMeasures(prev, r) {
				after[i] = prev
				continue
			}
			if prev.Miss > r.Miss || prev.CacheRead > r.CacheRead || prev.CacheCreate > r.CacheCreate || prev.Output > r.Output {
				return nil, false
			}
			grew = true
		} else {
			additions = append(additions, r)
		}
	}
	if (grew || len(additions) > 0 || len(prior) > 0) && latest >= first.Revision {
		return nil, false
	}
	if len(prior) == 0 {
		return after, true
	}
	if grew || len(additions) != len(prior) {
		return nil, false
	}
	vector := func(r DailyModel) [4]int64 { return [4]int64{r.Miss, r.CacheRead, r.CacheCreate, r.Output} }
	counts := map[[4]int64]int{}
	for _, r := range prior {
		counts[vector(r)]++
	}
	for _, r := range additions {
		v := vector(r)
		counts[v]--
		if counts[v] < 0 {
			return nil, false
		}
	}
	return after, true
}

func (req ReconcileRequest) CursorSource() string {
	b := req.Batch
	if !req.CursorHistory || len(req.Codex)+len(req.Withdraw)+len(b.CodexReceipts)+len(b.Sources) != 0 || len(b.DailyModelUsage) == 0 {
		return ""
	}
	hash := b.DailyModelUsage[0].SourceKeyHash
	if !CursorRows(b.DailyModelUsage, hash) {
		return ""
	}
	return hash
}

// CursorPrefixSeparated rejects days that could represent the same instant
// when legacy aggregates have no per-row timezone. At UTC-12 and UTC+14
// a request can have calendar labels two days apart.
func CursorPrefixSeparated(prior, first string) bool {
	p, err := time.Parse(time.DateOnly, prior)
	f, err2 := time.Parse(time.DateOnly, first)
	return err == nil && err2 == nil && p.AddDate(0, 0, 2).Before(f)
}
