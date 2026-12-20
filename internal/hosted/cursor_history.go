package hosted

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

// This opt-in exchange is for an existing account, never initial enrollment.
// compareDays has already locked the user's history and checked retired keys.
// Also examine dates absent on the client. A matching total is not identity.
func cursorHistoryChanges(ctx context.Context, tx *sql.Tx, userID, deviceID int64, source string, days map[usageDay]*dayComparison) (syncagg.ReconcileResult, error) {
	var result syncagg.ReconcileResult
	result.Changes = []syncagg.ReconcileChange{}
	first := "9999-12-31"
	for k := range days {
		first = min(first, k.date)
	}
	q, err := tx.QueryContext(ctx, `SELECT date,vendor,model,miss,cache_read,cache_create,output,requests,user_turns,quality,derivation,revision,source_scope,source_key_hash,device_id,COALESCE(writer_device_id,0)
 FROM usage_daily_model WHERE user_id=? AND tool='cursor'
 AND (source_scope='account_global' OR miss<>0 OR cache_read<>0 OR cache_create<>0 OR output<>0)
 ORDER BY date,vendor,model LIMIT 20001`, userID)
	if err != nil {
		return result, err
	}
	defer q.Close()
	older := map[string][]syncagg.DailyModel{}
	overlap, n := false, 0
	for q.Next() {
		n++
		var day time.Time
		var device, writer int64
		r := syncagg.DailyModel{Tool: "cursor"}
		if err := q.Scan(&day, &r.Vendor, &r.Model, &r.Miss, &r.CacheRead, &r.CacheCreate, &r.Output, &r.Requests, &r.UserTurns, &r.Quality, &r.Derivation, &r.Revision, &r.SourceScope, &r.SourceKeyHash, &device, &writer); err != nil {
			return result, err
		}
		if n > 20000 || device != 0 || r.SourceScope != syncagg.ScopeAccountGlobal || r.SourceKeyHash != source || r.Requests != 0 || r.UserTurns != 0 {
			return result, errSourceConflict
		}
		if !hasTokens(r) {
			continue
		}
		r.Date = day.Format(time.DateOnly)
		if _, ok := days[dayOf(r)]; ok {
			overlap = true
			continue
		}
		// Only a disjoint prefix can be restored without guessing whether
		// missing dates inside a window are a timezone or attribution change.
		if r.Date >= first || writer != deviceID {
			return result, errReconciliationChanged
		}
		older[r.Date] = append(older[r.Date], r)
	}
	if err := q.Err(); err != nil {
		return result, err
	}
	if !overlap {
		return result, errSourceConflict
	}
	for day, rows := range older {
		if !syncagg.CursorRows(rows, source) {
			return result, errReconciliationChanged
		}
		result.Changes = append(result.Changes, syncagg.ReconcileChange{Tool: "cursor", Date: day, Reason: "cursor_prefix", Before: rows, After: rows})
	}
	for k, d := range days {
		if d.ambiguous || d.retired || d.repaired || d.otherAccount || d.global != source {
			return result, errReconciliationChanged
		}
		after, ok := syncagg.CursorDay(d.before, d.after)
		if !ok {
			return result, errReconciliationChanged
		}
		next := indexUsage(after)
		changed := len(after) != len(d.before)
		for _, old := range d.before {
			if next[keyOf(old)] != old {
				if d.writers[keyOf(old)] != deviceID {
					return result, errSourceConflict
				}
				changed = true
			}
		}
		if changed {
			result.Changes = append(result.Changes, syncagg.ReconcileChange{Tool: "cursor", Date: k.date, Reason: "cursor_push", Before: d.before, After: after})
		}
	}
	sort.Slice(result.Changes, func(i, j int) bool { return result.Changes[i].Date < result.Changes[j].Date })
	result.Status = "unchanged"
	if len(result.Changes) > 0 {
		result.Status = "ready"
	}
	return result, nil
}
