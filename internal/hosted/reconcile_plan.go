package hosted

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"strings"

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
	codex                                                []syncagg.CodexProof
	before, after                                        []syncagg.DailyModel
	writers                                              map[usageKey]int64
	global                                               string
	retired, otherAccount, ambiguous, withdraw, repaired bool
}

// A shared-only Cursor upload does not own the device's request history.
// Missing all-zero account placeholders (old measured quiet days) are also
// outside the change. Keep them in storage, preserving their exact revisions.
// Submitted keys always participate, including updates to a former zero.
func (d *dayComparison) preserveCursorMetadata() {
	if d.global == "" {
		return
	}
	hasLocal := slices.ContainsFunc(d.after, func(next syncagg.DailyModel) bool {
		return next.SourceScope == syncagg.ScopeDeviceLocal
	})
	submitted := indexUsage(d.after)
	d.before = slices.DeleteFunc(d.before, func(r syncagg.DailyModel) bool {
		if hasTokens(r) {
			return false
		}
		if r.SourceScope == syncagg.ScopeDeviceLocal {
			return !hasLocal
		}
		_, present := submitted[keyOf(r)]
		return !present && r.Requests == 0 && r.UserTurns == 0
	})
}

// A late measurement can carry an earlier turn-only day's full count.
// Require every measured local model for the source to preserve it. An
// account total, a quiet placeholder or a different device is no evidence.
func coversTurns(old syncagg.DailyModel, rows []syncagg.DailyModel) bool {
	covered := false
	for _, r := range rows {
		if r.Tool != old.Tool || r.Date != old.Date || r.SourceScope != old.SourceScope || r.SourceKeyHash != old.SourceKeyHash ||
			!hasTokens(r) && r.Requests == 0 {
			continue
		}
		if r.UserTurns < old.UserTurns || r.Revision < old.Revision {
			return false
		}
		covered = true
	}
	return covered
}

// Keep the original row in storage. Exclude it from the change only when
// later measured keys fully cover it. A same-key update still goes through
// ordinary revision and component checks.
func (d *dayComparison) preserveTurns() {
	d.before = slices.DeleteFunc(d.before, func(old syncagg.DailyModel) bool {
		if !old.TurnsOnly() {
			return false
		}
		for _, next := range d.after {
			if keyOf(next) == keyOf(old) {
				return false
			}
		}
		if coversTurns(old, d.after) {
			return true
		}
		d.ambiguous = true
		return false
	})
}

const usageRowsSQL = `SELECT device_id,source_scope,tool,source_key_hash,date,vendor,model,miss,cache_read,cache_create,output,requests,user_turns,quality,derivation,revision,COALESCE(NULLIF(writer_device_id,0),device_id)
 FROM usage_daily_model WHERE user_id=? AND (device_id IN (0,?)
    OR (tool='cursor' AND source_scope='device_local' AND (miss<>0 OR cache_read<>0 OR cache_create<>0 OR output<>0)))`

func scanUsageRow(q *sql.Rows) (syncagg.DailyModel, int64, int64, error) {
	var r syncagg.DailyModel
	var owner, writer int64
	var dateTime sql.NullTime
	if err := q.Scan(&owner, &r.SourceScope, &r.Tool, &r.SourceKeyHash, &dateTime, &r.Vendor, &r.Model, &r.Miss, &r.CacheRead, &r.CacheCreate, &r.Output, &r.Requests, &r.UserTurns, &r.Quality, &r.Derivation, &r.Revision, &writer); err != nil {
		return r, 0, 0, err
	}
	r.Date = dateTime.Time.Format("2006-01-02")
	return r, owner, writer, nil
}

// Only the submitting device and explicitly named account can participate.
// A missing day is not evidence of zero activity. Locking the user in
// withUserTx serializes even the first write to a previously unseen key.
func compareDays(ctx context.Context, tx *sql.Tx, userID, deviceID int64, rows []syncagg.DailyModel, extra ...usageDay) (map[usageDay]*dayComparison, error) {
	days := map[usageDay]*dayComparison{}
	if len(rows) == 0 && len(extra) == 0 {
		return days, nil
	}
	from, to := "9999-12-31", "1000-01-01"
	for _, day := range extra {
		days[day] = &dayComparison{writers: map[usageKey]int64{}}
		from, to = min(from, day.date), max(to, day.date)
	}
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
	// A fallback on a different device can overlap a new account upload.
	// Only use it to block the day. Never expose its rows to this device.
	q, err := tx.QueryContext(ctx, usageRowsSQL+`
    AND date BETWEEN ? AND ? ORDER BY date,tool,source_scope,source_key_hash,vendor,model`, userID, deviceID, from, to)
	if err != nil {
		return nil, err
	}
	defer q.Close()
	for q.Next() {
		r, owner, writer, err := scanUsageRow(q)
		if err != nil {
			return nil, err
		}
		d := days[dayOf(r)]
		if d == nil {
			continue
		}
		if r.SourceScope == syncagg.ScopeAccountGlobal && r.SourceKeyHash != d.global {
			d.otherAccount = true
			continue
		}
		if owner != deviceFor(r, deviceID) {
			if owner > 0 && r.Tool == "cursor" && r.SourceScope == syncagg.ScopeDeviceLocal && hasTokens(r) {
				if d.global != "" {
					d.ambiguous = true
				}
				continue
			}
			return nil, errInvalidReconciliation
		}
		d.before = append(d.before, r)
		d.writers[keyOf(r)] = writer
	}
	if err := q.Err(); err != nil {
		return nil, err
	}
	for key, d := range days {
		if key.tool == "cursor" {
			d.preserveCursorMetadata()
		}
		d.preserveTurns()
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
	if err := guards.Err(); err != nil {
		return nil, err
	}
	return days, protectHistory(ctx, tx, userID, deviceID, from, to, days)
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
	review := d.retired || d.ambiguous || d.withdraw
	// A local fallback can overlap a shared account even when it
	// comes from another model or device. Only request and turn counts
	// can coexist with those account tokens, regardless of derivation.
	if d.global != "" || d.otherAccount {
		for _, r := range d.after {
			if r.SourceScope == syncagg.ScopeDeviceLocal && hasTokens(r) {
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
		if !syncagg.LocalSourcesMatch(d.before, dev.PublicID, user.SourceHMACKey) {
			d.ambiguous = true
		}
		reason := d.prove(dev.ID)
		var proofs []syncagg.CodexProof
		if len(d.codex) > 0 || d.withdraw {
			reason = ""
			if !d.repaired && d.authorizedCorrection(dev.ID, user.SourceHMACKey) {
				proofs = d.codex
				reason = "codex_ledger_correction"
			}
		}
		if reason == "" {
			reason = "insufficient_evidence"
			result.Status = "blocked"
		} else if result.Status != "blocked" {
			result.Status = "ready"
		}
		result.Changes = append(result.Changes, syncagg.ReconcileChange{Tool: day.tool, Date: day.date, Reason: reason, Before: d.before, After: d.after, Codex: proofs})
	}
	sort.Slice(result.Changes, func(i, j int) bool {
		a, b := result.Changes[i], result.Changes[j]
		return a.Date < b.Date || a.Date == b.Date && a.Tool < b.Tool
	})
	return result, nil
}

// Hosted alone can attest writer ownership, unrelated accounts and retired
// keys. The component and scope checks are shared with the reviewing client.
func (d *dayComparison) prove(deviceID int64) string {
	if d.ambiguous {
		return ""
	}
	after, reason := syncagg.ReviewDay(d.before, d.after)
	if reason == "" || (d.otherAccount && reason != "model_rekey") {
		return ""
	}
	candidate := indexUsage(after)
	for _, old := range d.before {
		k := keyOf(old)
		if candidate[k] != old && d.writers[k] != deviceID {
			return ""
		}
	}
	d.after = after
	return reason
}
