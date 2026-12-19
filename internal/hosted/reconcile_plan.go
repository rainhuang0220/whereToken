package hosted

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

type usageDay struct{ tool, date string }
type usageKey struct {
	scope               syncagg.SourceScope
	hash, vendor, model string
}

func dayOf(r syncagg.DailyModel) usageDay { return usageDay{r.Tool, r.Date} }
func keyOf(r syncagg.DailyModel) usageKey {
	return usageKey{r.SourceScope, r.SourceKeyHash, r.Vendor, r.Model}
}

type dayComparison struct {
	before, after                    []syncagg.DailyModel
	writers                          map[usageKey]int64
	global                           string
	retired, otherAccount, ambiguous bool
}

// Only the submitting device and explicitly named account can participate.
// A missing day is not evidence of zero activity. Locking the user in
// withUserTx serializes even the first write to a previously unseen key.
func compareDays(ctx context.Context, tx *sql.Tx, userID, deviceID int64, rows []syncagg.DailyModel) (map[usageDay]*dayComparison, error) {
	days := map[usageDay]*dayComparison{}
	if len(rows) == 0 {
		return days, nil
	}
	from, to := rows[0].Date, rows[0].Date
	for _, r := range rows {
		from, to = min(from, r.Date), max(to, r.Date)
		day := dayOf(r)
		d := days[day]
		if d == nil {
			d = &dayComparison{writers: map[usageKey]int64{}}
			days[day] = d
		}
		if r.SourceScope == syncagg.ScopeAccountGlobal {
			if d.global != "" && d.global != r.SourceKeyHash {
				return nil, errInvalidReconciliation
			}
			d.global = r.SourceKeyHash
		}
		d.after = append(d.after, r)
	}
	// Legacy device_local rows have a physical owner even without a writer.
	// Shared rows always use device_id=0, which cannot authorize a rewrite.
	q, err := tx.QueryContext(ctx, `SELECT device_id,source_scope,tool,source_key_hash,date,vendor,model,miss,cache_read,cache_create,output,requests,user_turns,quality,derivation,revision,COALESCE(NULLIF(writer_device_id,0),device_id)
 FROM usage_daily_model WHERE user_id=? AND device_id IN (0,?) AND date BETWEEN ? AND ? ORDER BY date,tool,source_scope,source_key_hash,vendor,model`, userID, deviceID, from, to)
	if err != nil {
		return nil, err
	}
	defer q.Close()
	for q.Next() {
		var r syncagg.DailyModel
		var owner, writer int64
		var dateTime sql.NullTime
		if err := q.Scan(&owner, &r.SourceScope, &r.Tool, &r.SourceKeyHash, &dateTime, &r.Vendor, &r.Model, &r.Miss, &r.CacheRead, &r.CacheCreate, &r.Output, &r.Requests, &r.UserTurns, &r.Quality, &r.Derivation, &r.Revision, &writer); err != nil {
			return nil, err
		}
		r.Date = dateTime.Time.Format("2006-01-02")
		d := days[dayOf(r)]
		if d == nil {
			continue
		}
		if r.SourceScope == syncagg.ScopeAccountGlobal && r.SourceKeyHash != d.global {
			d.otherAccount = true
			continue
		}
		if owner != deviceFor(r, deviceID) {
			return nil, errInvalidReconciliation
		}
		d.before = append(d.before, r)
		d.writers[keyOf(r)] = writer
	}
	if err := q.Err(); err != nil {
		return nil, err
	}
	guards, err := tx.QueryContext(ctx, `SELECT tool,date,source_scope,source_key_hash,vendor,model,actor_device_id,revision FROM usage_retired_keys WHERE user_id=? AND device_id IN (0,?) AND date BETWEEN ? AND ?`, userID, deviceID, from, to)
	if err != nil {
		return nil, err
	}
	defer guards.Close()
	for guards.Next() {
		var day usageDay
		var k usageKey
		var date sql.NullTime
		var actor, revision int64
		if err := guards.Scan(&day.tool, &date, &k.scope, &k.hash, &k.vendor, &k.model, &actor, &revision); err != nil {
			return nil, err
		}
		day.date = date.Time.Format("2006-01-02")
		if d := days[day]; d != nil {
			for _, r := range d.after {
				if r.SourceScope == k.scope && r.SourceKeyHash == k.hash && strings.EqualFold(r.Vendor, k.vendor) && strings.EqualFold(r.Model, k.model) {
					d.retired = true
					if actor != deviceID || r.Revision <= revision {
						d.ambiguous = true
					}
					break
				}
			}
		}
	}
	return days, guards.Err()
}

func deviceFor(r syncagg.DailyModel, id int64) int64 {
	if r.SourceScope == syncagg.ScopeAccountGlobal {
		return 0
	}
	return id
}

func indexUsage(rows []syncagg.DailyModel) map[usageKey]syncagg.DailyModel {
	byKey := make(map[usageKey]syncagg.DailyModel, len(rows))
	for _, r := range rows {
		byKey[keyOf(r)] = r
	}
	return byKey
}

func hasTokens(r syncagg.DailyModel) bool {
	return r.Miss != 0 || r.CacheRead != 0 || r.CacheCreate != 0 || r.Output != 0
}
func decreased(before, after syncagg.DailyModel) bool {
	return before.Miss > after.Miss || before.CacheRead > after.CacheRead || before.CacheCreate > after.CacheCreate || before.Output > after.Output || before.Requests > after.Requests || before.UserTurns > after.UserTurns
}

// Normal v1 uploads may grow existing keys. A missing or regressed
// aggregate in a represented day cannot silently become a new baseline.
func (d *dayComparison) needsReview() (bool, error) {
	after := indexUsage(d.after)
	review := d.retired
	// A legacy client must not put retained tokens back on an existing
	// local request-only row alongside a global copy.
	if d.global != "" || d.otherAccount {
		for _, r := range d.after {
			if r.SourceScope == syncagg.ScopeDeviceLocal && r.Derivation == event.DeriveRetained && hasTokens(r) {
				d.ambiguous = true
				review = true
			}
		}
	}
	for _, old := range d.before {
		r, ok := after[keyOf(old)]
		if !ok {
			if old.Tool == "cursor" && old.SourceScope == syncagg.ScopeDeviceLocal && !hasTokens(old) && d.global != "" {
				// Account-only refreshes do not replace local request-only rows.
				continue
			}
			review = true
			continue
		}
		if r.Revision < old.Revision {
			return false, ErrStaleRevision
		}
		if r.Revision == old.Revision && r != old {
			return false, ErrRevisionClash
		}
		if decreased(old, r) {
			review = true
		}
	}
	return review, nil
}

func changesFor(days map[usageDay]*dayComparison, dev Device, user User) (syncagg.ReconcileResult, error) {
	result := syncagg.ReconcileResult{Status: "unchanged", Changes: []syncagg.ReconcileChange{}}
	for day, d := range days {
		review, err := d.needsReview()
		if err != nil {
			return result, err
		}
		if !review {
			continue
		}
		if !validLocalSources(d.before, dev, user) {
			d.ambiguous = true
		}
		reason := d.prove(dev.ID)
		if reason == "" {
			reason = "insufficient_evidence"
			result.Status = "blocked"
		} else if result.Status != "blocked" {
			result.Status = "ready"
		}
		result.Changes = append(result.Changes, syncagg.ReconcileChange{Tool: day.tool, Date: day.date, Reason: reason, Before: d.before, After: d.after})
	}
	sort.Slice(result.Changes, func(i, j int) bool {
		a, b := result.Changes[i], result.Changes[j]
		return a.Date < b.Date || a.Date == b.Date && a.Tool < b.Tool
	})
	return result, nil
}

// Compare nonnegative components independently. A matching grand total
// cannot establish that cache reads, output or requests were preserved.
type measures struct {
	tokens          [4]int64
	requests, turns int64
}

func (m *measures) add(r syncagg.DailyModel) bool {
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

func (d *dayComparison) prove(deviceID int64) string {
	if d.ambiguous || len(d.before) == 0 || len(d.after) == 0 {
		return ""
	}
	before, after := indexUsage(d.before), indexUsage(d.after)
	var oldTotals, newTotals measures
	var removed, added, unrelatedChange bool
	var localKey, reason string
	revision := d.after[0].Revision
	for _, r := range d.after {
		if r.Revision != revision || !newTotals.add(r) {
			return ""
		}
		if r.SourceScope == syncagg.ScopeDeviceLocal {
			localKey = r.SourceKeyHash
		}
		if _, ok := before[keyOf(r)]; !ok {
			added = true
		}
	}
	for _, old := range d.before {
		k := keyOf(old)
		incoming, kept := after[k]
		if revision <= old.Revision {
			return ""
		}
		if !kept {
			removed = true
		}
		if old.SourceScope == syncagg.ScopeDeviceLocal && old.SourceKeyHash != localKey && !(old.Tool == "cursor" && old.Derivation == event.DeriveRetained && localKey == "") {
			return ""
		}
		if old.SourceScope == syncagg.ScopeAccountGlobal && kept && !decreased(old, incoming) && !decreased(incoming, old) {
			// A global row may belong to a second writer. It is read-only
			// evidence, not a row this device can withdraw or claim.
			for i, r := range d.after {
				if keyOf(r) == k {
					d.after[i] = old
					break
				}
			}
		} else if d.writers[k] != deviceID {
			return ""
		}
		if d.global != "" && old.Tool == "cursor" && old.SourceScope == syncagg.ScopeDeviceLocal && hasTokens(old) && (!kept || decreased(old, incoming)) {
			if old.Derivation != event.DeriveRetained || d.otherAccount || hasTokens(incoming) || old.Requests != incoming.Requests || old.UserTurns != incoming.UserTurns {
				return ""
			}
			target := usageKey{syncagg.ScopeAccountGlobal, d.global, old.Vendor, old.Model}
			g, ok := after[target]
			if !ok || (g.Derivation != event.DeriveProviderAPI && g.Derivation != event.DeriveRetained) || g.Requests != 0 || g.UserTurns != 0 || g.Miss != old.Miss || g.Output != old.Output || g.CacheRead != old.CacheRead || g.CacheCreate != old.CacheCreate {
				return ""
			}
			if prior, already := before[target]; already {
				if decreased(prior, g) || decreased(g, prior) {
					return ""
				}
				// Remove only the proven duplicate. The existing account row
				// stays byte-for-byte unchanged, including its original writer.
				old.Miss, old.CacheRead, old.CacheCreate, old.Output = 0, 0, 0, 0
				reason = "cursor_duplicate"
			} else if reason == "" {
				reason = "cursor_scope"
			}
		} else if kept && decreased(old, incoming) {
			// A rename elsewhere cannot authorize a reduction on a retained key.
			return ""
		} else if !kept || decreased(incoming, old) {
			unrelatedChange = true
		}
		if !oldTotals.add(old) {
			return ""
		}
	}
	if oldTotals != newTotals {
		return ""
	}
	if reason != "" {
		if unrelatedChange {
			return ""
		}
		return reason
	}
	if !removed || !added {
		return ""
	}
	// A pure rekey cannot change scope or transfer between accounts.
	for _, old := range d.before {
		if old.SourceScope != d.after[0].SourceScope || old.SourceKeyHash != d.after[0].SourceKeyHash {
			return ""
		}
	}
	for _, next := range d.after {
		if next.SourceScope != d.before[0].SourceScope || next.SourceKeyHash != d.before[0].SourceKeyHash {
			return ""
		}
	}
	return "model_rekey"
}
