package hosted

import (
	"context"
	"database/sql"
	"slices"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

// Retain consumed correction IDs even after undo. A rollback must not
// authorize the same withdrawal again under a fresh batch revision.
const codexProofMigration = `CREATE TABLE IF NOT EXISTS usage_codex_proofs (
  user_id BIGINT NOT NULL,
  device_id BIGINT NOT NULL,
  proof_id CHAR(64) NOT NULL,
  plan_id CHAR(64) NOT NULL,
  date DATE NOT NULL,
  vendor VARCHAR(32) NOT NULL,
  model VARCHAR(128) NOT NULL,
  PRIMARY KEY (user_id,proof_id),
  KEY idx_codex_proof_day (user_id,device_id,date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`

// Called under the same user lock for v1 sync and explicit review. Old
// clients have no receipts. Their higher revisions must not resurrect an
// amount which this device already withdrew.
func checkCodexHistory(ctx context.Context, tx *sql.Tx, userID, deviceID int64, days map[usageDay]*dayComparison, receipts []string, proofs []syncagg.CodexProof) error {
	var hasCodex bool
	for day := range days {
		if day.tool == "codex" {
			hasCodex = true
			break
		}
	}
	if !hasCodex {
		if len(proofs) > 0 {
			return errInvalidReconciliation
		}
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.proof_id,c.device_id,c.date,c.vendor,c.model,r.reverted_at
	FROM usage_codex_proofs c JOIN usage_reconciliations r ON r.user_id=c.user_id AND r.device_id=c.device_id AND r.plan_id=c.plan_id
	WHERE c.user_id=?`, userID)
	if err != nil {
		return err
	}
	defer rows.Close()
	consumed := map[string]bool{}
	for rows.Next() {
		var id, vendor, model string
		var actor int64
		var date, reverted sql.NullTime
		if err := rows.Scan(&id, &actor, &date, &vendor, &model, &reverted); err != nil {
			return err
		}
		consumed[id] = true
		if actor != deviceID || reverted.Valid {
			continue
		}
		d := days[usageDay{"codex", date.Time.Format("2006-01-02")}]
		if d == nil {
			continue
		}
		if _, ok := slices.BinarySearch(receipts, id); ok {
			continue
		}
		// After a whole-row withdrawal, subsequent days may contain
		// unrelated models without a receipt for the absent model.
		for _, r := range d.after {
			if r.Vendor == vendor && r.Model == model {
				d.ambiguous = true
				break
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range proofs {
		d := days[usageDay{"codex", p.Date}]
		if d == nil {
			return errInvalidReconciliation
		}
		if !consumed[p.ID] {
			p.UsePrior = p.PriorID != "" && !consumed[p.PriorID]
			d.codex = append(d.codex, p)
		}
	}
	return nil
}

func (d *dayComparison) authorizedCorrection(deviceID int64, key []byte) bool {
	if d.ambiguous || d.retired {
		return false
	}
	for _, old := range d.before {
		if d.writers[keyOf(old)] != deviceID {
			return false
		}
	}
	if syncagg.ReviewCodex(d.before, d.after, d.codex, key) {
		return true
	}
	// A user may have first synced at v2, after the output adjustment.
	// Never guess a subset of prior revisions to fit an arbitrary decline.
	retry := false
	for i, p := range d.codex {
		if p.UsePrior {
			retry = true
			d.codex[i].UsePrior = false
		}
	}
	return retry && syncagg.ReviewCodex(d.before, d.after, d.codex, key)
}
