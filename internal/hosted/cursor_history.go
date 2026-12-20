package hosted

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"time"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

// This opt-in exchange is for an existing account, never initial enrollment.
// Both initial review and receipt replay run under the same user lock.
// Also examine dates absent on the client. A matching total is not identity.
func cursorHistoryPrefix(ctx context.Context, tx *sql.Tx, userID, deviceID int64, req syncagg.ReconcileRequest) (map[string][]syncagg.DailyModel, error) {
	source := req.CursorSource()
	first := "9999-12-31"
	dates := make(map[string]bool)
	for _, r := range req.Batch.DailyModelUsage {
		first = min(first, r.Date)
		dates[r.Date] = true
	}
	q, err := tx.QueryContext(ctx, `SELECT date,vendor,model,miss,cache_read,cache_create,output,requests,user_turns,quality,derivation,revision,source_scope,source_key_hash,device_id,COALESCE(writer_device_id,0)
 FROM usage_daily_model WHERE user_id=? AND tool='cursor'
 AND (source_scope='account_global' OR miss<>0 OR cache_read<>0 OR cache_create<>0 OR output<>0)
 ORDER BY date,vendor,model LIMIT 20001`, userID)
	if err != nil {
		return nil, err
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
			return nil, err
		}
		if n > 20000 || device != 0 || r.SourceScope != syncagg.ScopeAccountGlobal || r.SourceKeyHash != source || r.Requests != 0 || r.UserTurns != 0 {
			return nil, errSourceConflict
		}
		if !hasTokens(r) {
			continue
		}
		r.Date = day.Format(time.DateOnly)
		if dates[r.Date] {
			overlap = true
			continue
		}
		// Only a disjoint prefix can be restored without guessing whether
		// missing dates inside a window are a timezone or attribution change.
		if !syncagg.CursorPrefixSeparated(r.Date, first) || writer != deviceID {
			return nil, errReconciliationChanged
		}
		older[r.Date] = append(older[r.Date], r)
	}
	if err := q.Err(); err != nil {
		return nil, err
	}
	if !overlap {
		return nil, errSourceConflict
	}
	return older, nil
}

// A lost apply response can be retried after a later write. The original
// receipt authorizes the client to import these rows, so replay it only if
// the same writer still owns the exact prefix, including all model revisions.
func checkCursorReplay(ctx context.Context, tx *sql.Tx, userID, deviceID int64, req syncagg.ReconcileRequest, changes []syncagg.ReconcileChange) error {
	if !slices.ContainsFunc(changes, func(c syncagg.ReconcileChange) bool { return c.Reason == "cursor_prefix" }) {
		return nil
	}
	older, err := cursorHistoryPrefix(ctx, tx, userID, deviceID, req)
	if err == errSourceConflict {
		return errReconciliationChanged
	}
	if err != nil {
		return err
	}
	for _, c := range changes {
		if c.Reason != "cursor_prefix" {
			continue
		}
		if !slices.Equal(older[c.Date], c.After) {
			return errReconciliationChanged
		}
		delete(older, c.Date)
	}
	if len(older) != 0 {
		return errReconciliationChanged
	}
	return nil
}

func cursorHistoryChanges(ctx context.Context, tx *sql.Tx, userID, deviceID int64, req syncagg.ReconcileRequest, days map[usageDay]*dayComparison) (syncagg.ReconcileResult, error) {
	var result syncagg.ReconcileResult
	result.Changes = []syncagg.ReconcileChange{}
	older, err := cursorHistoryPrefix(ctx, tx, userID, deviceID, req)
	if err != nil {
		return result, err
	}
	source := req.CursorSource()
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
