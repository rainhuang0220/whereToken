package hosted

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

type inventoryKey struct {
	tool  string
	scope syncagg.SourceScope
}

type inventorySource struct {
	digest       syncagg.SourceDigest
	days         map[string][]syncagg.DailyModel
	alternatives map[string]string
}

type sourceSet map[inventoryKey]*inventorySource

func (sources sourceSet) get(key inventoryKey, hash string) *inventorySource {
	src := sources[key]
	if src == nil {
		src = &inventorySource{
			digest:       syncagg.SourceDigest{Tool: key.tool, Scope: key.scope, SourceKeyHash: hash, Days: []syncagg.DayDigest{}},
			days:         map[string][]syncagg.DailyModel{},
			alternatives: map[string]string{},
		}
		sources[key] = src
	}
	return src
}

// A missing source must mean absent, not truncated or owned by another
// writer. Return an explicit block for ambiguous scopes without exposing
// any foreign date, model, source hash or amount.
func inventorySources(ctx context.Context, tx *sql.Tx, user User, dev Device, account, tool string) (sourceSet, error) {
	sources := sourceSet{}
	shared := inventoryKey{"cursor", syncagg.ScopeAccountGlobal}
	localHashes := map[string]string{}
	query := usageRowsSQL
	args := []any{user.ID, dev.ID}
	if tool != "" {
		query += " AND tool=?"
		args = append(args, tool)
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY tool,source_scope,source_key_hash,date,vendor,model LIMIT 20001", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
		if n > 20000 {
			return nil, errReconciliationChanged
		}
		r, owner, writer, err := scanUsageRow(rows)
		if err != nil {
			return nil, err
		}
		if tool != "" && tool != r.Tool {
			return nil, errReconciliationChanged
		}
		key := inventoryKey{r.Tool, r.SourceScope}
		var source *inventorySource
		switch r.SourceScope {
		case syncagg.ScopeAccountGlobal:
			if account == "" {
				continue
			}
			source = sources.get(shared, account)
			if key != shared || owner != 0 || r.Requests != 0 || r.UserTurns != 0 {
				source.digest.Blocked = true
			}
		case syncagg.ScopeDeviceLocal:
			if r.Tool == "cursor" && hasTokens(r) && account != "" {
				// A legacy device fallback can overlap the shared account,
				// including on another device. Never upload both.
				sources.get(shared, account).digest.Blocked = true
			}
			if owner != dev.ID {
				continue
			}
			if localHashes[r.Tool] == "" {
				hash, err := syncagg.SourceKeyHash(user.SourceHMACKey, r.Tool, r.SourceScope, dev.PublicID)
				if err != nil {
					return nil, err
				}
				localHashes[r.Tool] = hash
			}
			source = sources.get(key, localHashes[r.Tool])
			if r.Tool == "cursor" && hasTokens(r) {
				source.digest.Blocked = true
			}
		default:
			return nil, errReconciliationChanged
		}
		if r.SourceKeyHash != source.digest.SourceKeyHash || writer != dev.ID {
			source.digest.Blocked = true
			continue
		}
		source.days[r.Date] = append(source.days[r.Date], r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := sources.addRepairs(ctx, tx, user.ID, dev.ID, tool); err != nil {
		return nil, err
	}
	return sources, nil
}

// Revision checks still cover the physical row after a real model takes
// over its turns. Only the accounting digest omits the redundant placeholder.
func visibleInventoryRows(rows []syncagg.DailyModel) []syncagg.DailyModel {
	for i, r := range rows {
		if r.TurnsOnly() && coversTurns(r, rows) {
			return slices.Delete(slices.Clone(rows), i, i+1)
		}
	}
	return rows
}

func (src *inventorySource) summary(includeDays bool) syncagg.SourceDigest {
	out := src.digest
	if out.Blocked {
		out.Version = syncagg.EmptyVersion
		return out
	}
	// Include exact revisions, annotations and retained zero placeholders in
	// the CAS even though they never create a visible accounting difference.
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, date := range slices.Sorted(maps.Keys(src.days)) {
		rows := src.days[date]
		_ = enc.Encode(rows)
		_ = enc.Encode(src.alternatives[date])
		if !includeDays {
			continue
		}
		if hash := syncagg.DayHash(visibleInventoryRows(rows)); hash != emptyDayHash {
			out.Days = append(out.Days, syncagg.DayDigest{Date: date, Hash: hash, Alternative: src.alternatives[date]})
		}
	}
	out.Version = hex.EncodeToString(h.Sum(nil))
	return out
}

var emptyDayHash = syncagg.DayHash(nil)

func (sources sourceSet) inventory() syncagg.Inventory {
	out := syncagg.Inventory{Sources: make([]syncagg.SourceDigest, 0, len(sources))}
	for _, src := range sources {
		out.Sources = append(out.Sources, src.summary(true))
	}
	slices.SortFunc(out.Sources, func(a, b syncagg.SourceDigest) int {
		return cmp.Or(cmp.Compare(a.Tool, b.Tool), cmp.Compare(a.Scope, b.Scope))
	})
	return out
}

func (sources sourceSet) checkVersion(first syncagg.DailyModel, version string) (*inventorySource, error) {
	src := sources[inventoryKey{first.Tool, first.SourceScope}]
	if src == nil {
		if version != syncagg.EmptyVersion {
			return nil, errReconciliationChanged
		}
		return nil, nil
	}
	if src.digest.Blocked || src.digest.SourceKeyHash != first.SourceKeyHash || src.summary(false).Version != version {
		return nil, errReconciliationChanged
	}
	return src, nil
}

func (sources sourceSet) checkAdvance(req *syncagg.AdvanceRequest) error {
	rows := req.Batch.DailyModelUsage
	src, err := sources.checkVersion(rows[0], req.Version)
	if err != nil || src == nil {
		return err
	}
	incoming := map[string][]syncagg.DailyModel{}
	for _, r := range rows {
		incoming[r.Date] = append(incoming[r.Date], r)
	}
	for date, day := range incoming {
		before := src.days[date]
		if hash := syncagg.DayHash(day); hash == syncagg.DayHash(visibleInventoryRows(before)) || hash == src.alternatives[date] {
			return errReconciliationChanged
		}
		// Preserve old zero placeholders without forcing clients to upload
		// invisible keys. Every nonzero key still goes through applyChecked.
		submitted := indexUsage(day)
		for _, old := range before {
			if _, ok := submitted[keyOf(old)]; !ok && !hasTokens(old) && old.Requests == 0 && old.UserTurns == 0 {
				req.Batch.DailyModelUsage = append(req.Batch.DailyModelUsage, old)
			}
		}
	}
	return nil
}

func (sources sourceSet) addRepairs(ctx context.Context, tx *sql.Tx, uid, did int64, tool string) error {
	query := `SELECT tool,date,source_key_hash,stored_json,reported_json FROM usage_history_repairs WHERE user_id=? AND device_id=? AND reverted_at IS NULL`
	args := []any{uid, did}
	if tool != "" {
		query += " AND tool=?"
		args = append(args, tool)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, hash, stored, reported string
		var date time.Time
		if err := rows.Scan(&name, &date, &hash, &stored, &reported); err != nil {
			return err
		}
		src := sources[inventoryKey{name, syncagg.ScopeDeviceLocal}]
		if src == nil || src.digest.Blocked {
			continue
		}
		day := date.Format(time.DateOnly)
		if _, exists := src.alternatives[day]; exists {
			// protectHistory rejects multiple active approvals for a day.
			src.alternatives[day] = ""
			continue
		}
		src.alternatives[day] = approvedDayHash(src.days[day], hash, stored, reported)
	}
	return rows.Err()
}

// Reconstruct just the approved counters from the canonical repair tuple.
// Reuse the write guard so an invalid approval cannot hide a token change.
func approvedDayHash(before []syncagg.DailyModel, source, stored, reported string) string {
	var counters [][]json.RawMessage
	if len(before) == 0 || json.Unmarshal([]byte(reported), &counters) != nil || len(counters) > len(before) {
		return ""
	}
	first := before[0]
	var proposed []syncagg.DailyModel
	for _, c := range counters {
		r := syncagg.DailyModel{Tool: first.Tool, SourceScope: first.SourceScope, SourceKeyHash: first.SourceKeyHash, Date: first.Date}
		fields := []any{&r.Vendor, &r.Model, &r.Miss, &r.CacheRead, &r.CacheCreate, &r.Output, &r.Requests, &r.UserTurns}
		if len(c) != len(fields) {
			return ""
		}
		for i, field := range fields {
			if json.Unmarshal(c[i], field) != nil {
				return ""
			}
		}
		proposed = append(proposed, r)
	}
	if historyCounters(proposed) != reported || !approvedMeasures(before, proposed, source, stored, reported) {
		return ""
	}
	return syncagg.DayHash(proposed)
}
