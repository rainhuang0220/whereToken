package hosted

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"time"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

// An operator can restore a closed day from independently verified records.
// The client has no endpoint for creating or changing these approvals. Only
// an exact repeat of the reviewed counters may leave the restored day intact.
const historyRepairMigration = `CREATE TABLE IF NOT EXISTS usage_history_repairs (
 user_id BIGINT NOT NULL,
 device_id BIGINT NOT NULL,
 tool VARCHAR(32) NOT NULL,
 date DATE NOT NULL,
 source_key_hash CHAR(64) NOT NULL,
 repair_id CHAR(64) NOT NULL,
 reason VARCHAR(48) NOT NULL,
 before_json MEDIUMTEXT NOT NULL,
 stored_json MEDIUMTEXT NOT NULL,
 reported_json MEDIUMTEXT NOT NULL,
 applied_at DATETIME NOT NULL,
 reverted_at DATETIME NULL,
 PRIMARY KEY(user_id,device_id,tool,date,repair_id),
 KEY repair_batch (user_id,device_id,repair_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`

func historyCounters(rows []syncagg.DailyModel) string {
	ordered := append([]syncagg.DailyModel(nil), rows...)
	sort.Slice(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if a.Vendor != b.Vendor {
			return a.Vendor < b.Vendor
		}
		return a.Model < b.Model
	})
	counters := make([][8]any, 0, len(ordered))
	for _, r := range ordered {
		counters = append(counters, [8]any{r.Vendor, r.Model, r.Miss, r.CacheRead, r.CacheCreate, r.Output, r.Requests, r.UserTurns})
	}
	data, _ := json.Marshal(counters)
	return string(data)
}

// Evaluate inside the same user transaction as compareDays. Retained
// metadata can cover an absent request-only row, never an absent token row.
// Ignore the upload only if every measured component is already stored.
func (d *dayComparison) matchesRepair(deviceID int64, source, stored, reported string) bool {
	if d.retired || d.ambiguous || d.otherAccount || d.global != "" || d.withdraw {
		return false
	}
	for _, r := range d.before {
		if d.writers[keyOf(r)] != deviceID {
			return false
		}
	}
	before := indexUsage(d.before)
	for _, r := range d.after {
		old, ok := before[keyOf(r)]
		if !ok || r.Revision < old.Revision || (r.Revision == old.Revision && r != old) {
			return false
		}
	}
	return approvedMeasures(d.before, d.after, source, stored, reported)
}

// A read-only inventory has no new scan revision. Compare accounting
// facts separately after the caller has verified the actual writers.
func approvedMeasures(prior, incomingRows []syncagg.DailyModel, source, stored, reported string) bool {
	if len(prior) == 0 || len(incomingRows) == 0 {
		return false
	}
	if historyCounters(prior) != stored {
		return false
	}
	incoming := historyCounters(incomingRows)
	if incoming != reported && incoming != stored {
		return false
	}
	before := indexUsage(prior)
	if len(before) != len(prior) {
		return false
	}
	for _, r := range prior {
		if r.SourceScope != syncagg.ScopeDeviceLocal || r.SourceKeyHash != source {
			return false
		}
	}
	for _, r := range incomingRows {
		key := keyOf(r)
		old, ok := before[key]
		if !ok ||
			r.Miss != old.Miss || r.CacheRead != old.CacheRead || r.CacheCreate != old.CacheCreate || r.Output != old.Output ||
			r.Requests < 0 || r.UserTurns < 0 || r.Requests > old.Requests || r.UserTurns > old.UserTurns {
			return false
		}
		delete(before, key)
	}
	for _, r := range before {
		if hasTokens(r) {
			return false
		}
	}
	return true
}

func protectHistory(ctx context.Context, tx *sql.Tx, userID, deviceID int64, from, to string, days map[usageDay]*dayComparison) error {
	rows, err := tx.QueryContext(ctx, `SELECT tool,date,source_key_hash,stored_json,reported_json FROM usage_history_repairs WHERE user_id=? AND device_id=? AND date BETWEEN ? AND ? AND reverted_at IS NULL`, userID, deviceID, from, to)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var tool, source, stored, reported string
		var date time.Time
		if err := rows.Scan(&tool, &date, &source, &stored, &reported); err != nil {
			return err
		}
		d := days[usageDay{tool, date.Format(time.DateOnly)}]
		if d == nil {
			continue
		}
		if d.repaired {
			return errReconciliationChanged
		}
		d.repaired = true
		if !d.matchesRepair(deviceID, source, stored, reported) {
			d.ambiguous = true
			continue
		}
		// Keep the original revision, provenance and request / turn counts.
		d.after = d.before
	}
	return rows.Err()
}
