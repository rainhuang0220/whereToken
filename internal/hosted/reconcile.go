package hosted

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

var (
	errInvalidReconciliation  = errors.New("invalid usage reconciliation")
	errReconciliationRequired = errors.New("usage reconciliation required")
	errReconciliationChanged  = errors.New("usage reconciliation changed")
)

func validBatchOwner(batch syncagg.Batch, device Device, user User) bool {
	if batch.DeviceID != device.PublicID || strings.TrimSpace(batch.IdempotencyKey) == "" {
		return false
	}
	return syncagg.LocalSourcesMatch(batch.DailyModelUsage, device.PublicID, user.SourceHMACKey)
}

func (s *server) reconcileUsage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	if !s.limit(r, "sync-reconcile", 30) {
		http.Error(w, "rate limited", 429)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		http.Error(w, "unauthorized", 401)
		return
	}
	// Even device last_seen_at must remain unchanged during a dry run.
	dev, user, err := s.opts.Store.lookupDevice(r.Context(), token, false)
	if errors.Is(err, ErrUnauthorized) {
		http.Error(w, "unauthorized", 401)
		return
	}
	if err != nil {
		http.Error(w, "server error", 500)
		return
	}
	dev, err = s.opts.Store.usageDevice(r.Context(), dev)
	if err != nil {
		http.Error(w, "server error", 500)
		return
	}
	var req syncagg.ReconcileRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, (2<<20)+1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || !validReconcileRequest(req, dev, user) {
		http.Error(w, "invalid reconciliation request", 400)
		return
	}
	result, err := s.opts.Store.reconcile(r.Context(), user, dev, req, r.Header.Get("X-WhereToken-Usage-Source"))
	switch err {
	case nil:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(result)
	case ErrUnauthorized:
		http.Error(w, "unauthorized", 401)
	case errSyncPaused:
		writeSyncPaused(w)
	case errSourceConflict:
		http.Error(w, "original ledger required", 403)
	case errInvalidReconciliation:
		http.Error(w, "invalid reconciliation request", 400)
	case errUsageTimezone, errReconciliationChanged, ErrRevisionClash, ErrStaleRevision, ErrIdempotency:
		http.Error(w, "history changed; generate a new plan", 409)
	default:
		http.Error(w, "server error", 500)
	}
}

func validReconcileRequest(req syncagg.ReconcileRequest, dev Device, user User) bool {
	if req.CursorHistory && (req.CursorSource() == "" || req.Action == "undo") {
		return false
	}
	switch req.Action {
	case "plan":
		if req.PlanID != "" {
			return false
		}
	case "apply", "undo":
		if !syncagg.ValidReviewID(req.PlanID) {
			return false
		}
		if req.Action == "undo" {
			return req.InventoryVersion == "" && len(req.Withdraw) == 0 && len(req.Codex) == 0 && req.Batch.ReviewHash() == (syncagg.Batch{}).ReviewHash()
		}
	default:
		return false
	}
	b := req.Batch
	_, proofsOK := req.CorrectionMap()
	if req.InventoryVersion != "" {
		if !proofsOK || len(b.Sources) > 0 || len(b.Timezone) > 64 || !zoneName.MatchString(b.Timezone) {
			return false
		}
		return validAdvance(syncagg.AdvanceRequest{
			InventoryRequest: syncagg.InventoryRequest{DeviceID: b.DeviceID, Timezone: b.Timezone, CursorSource: req.CursorSource()},
			Version:          req.InventoryVersion, Batch: b,
		}, dev, user)
	}
	return proofsOK && b.Validate() == nil && validBatchOwner(b, dev, user) && len(b.DailyModelUsage) <= 20000 && len(b.Sources) <= 32
}

// The plan binds the submitting device, the exact batch and all reviewed
// before/after rows (including revisions). It is a concurrency check, not
// a credential. The bearer and database ownership checks are independent.
func (s *Store) reconcile(ctx context.Context, user User, dev Device, req syncagg.ReconcileRequest, binding string) (syncagg.ReconcileResult, error) {
	userID := user.ID
	var result syncagg.ReconcileResult
	batchHash, err := hex.DecodeString(req.ReviewHash())
	if err != nil {
		return result, err
	}
	err = s.withUserTx(ctx, userID, func(tx *sql.Tx) error {
		if err := checkUsageWriter(ctx, tx, userID, dev); err != nil {
			return err
		}
		if err := checkLedgerBinding(ctx, tx, dev, binding, req.InventoryVersion != ""); err != nil {
			return err
		}
		if req.InventoryVersion != "" {
			if _, err := inventoryTimezone(ctx, tx, userID, req.Batch.Timezone); err != nil {
				return err
			}
			first := req.Batch.DailyModelUsage[0]
			sources, err := inventorySources(ctx, tx, user, dev, req.CursorSource(), first.Tool)
			if err != nil {
				return err
			}
			if _, err = sources.checkVersion(first, req.InventoryVersion); err != nil {
				return err
			}
		}
		if req.PlanID != "" {
			var stored, entries []byte
			var reverted sql.NullTime
			err := tx.QueryRowContext(ctx, `SELECT batch_hash,changes_json,reverted_at FROM usage_reconciliations WHERE user_id=? AND device_id=? AND plan_id=?`, userID, dev.ID, req.PlanID).Scan(&stored, &entries, &reverted)
			switch err {
			case nil:
				if err := json.Unmarshal(entries, &result.Changes); err != nil {
					return err
				}
				result.PlanID = req.PlanID
				result.BatchHash = hex.EncodeToString(stored)
				if result.ExpectedID(dev.PublicID) != req.PlanID {
					return errReconciliationChanged
				}
				if req.Action == "apply" {
					if reverted.Valid || !bytes.Equal(stored, batchHash) {
						return errReconciliationChanged
					}
					if req.CursorHistory {
						if err := checkCursorReplay(ctx, tx, userID, dev.ID, req, result.Changes); err != nil {
							return err
						}
					}
					result.Status = "applied"
					return nil
				}
				result.Status = "reverted"
				if reverted.Valid {
					return nil
				}
				if err := s.revertUsage(ctx, tx, userID, dev.ID, result); err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `UPDATE usage_reconciliations SET reverted_at=? WHERE user_id=? AND device_id=? AND plan_id=?`, s.clock(), userID, dev.ID, req.PlanID)
				return err
			case sql.ErrNoRows:
				if req.Action == "undo" {
					return errReconciliationChanged
				}
			default:
				return err
			}
		}
		var used int
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sync_revisions WHERE device_id=? AND idempotency_key=?) OR EXISTS(SELECT 1 FROM usage_reconciliations WHERE device_id=? AND idempotency_key=?)`, dev.ID, req.Batch.IdempotencyKey, dev.ID, req.Batch.IdempotencyKey).Scan(&used); err != nil {
			return err
		}
		if used != 0 {
			return ErrIdempotency
		}
		var extra []usageDay
		for _, w := range req.Withdraw {
			extra = append(extra, usageDay{"codex", w.Date})
		}
		days, err := compareDays(ctx, tx, userID, dev.ID, req.Batch.DailyModelUsage, extra...)
		if err != nil {
			return err
		}
		// An explicitly missing model cannot be accidentally approved
		// as a balanced rename into another model on the same day.
		for _, w := range req.Withdraw {
			d := days[usageDay{"codex", w.Date}]
			for _, old := range d.before {
				if old.Vendor == w.Vendor && old.Model == w.Model {
					d.withdraw = true
					break
				}
			}
		}
		if err := checkCodexHistory(ctx, tx, userID, dev.ID, days, req.Batch.CodexReceipts, req.Codex); err != nil {
			return err
		}
		if req.CursorHistory {
			result, err = cursorHistoryChanges(ctx, tx, userID, dev.ID, req, days)
		} else {
			result, err = changesFor(days, dev, user)
		}
		if err != nil {
			return err
		}
		entries, err := json.Marshal(result.Changes)
		if err != nil {
			return err
		}
		result.BatchHash = hex.EncodeToString(batchHash)
		if result.Status == "ready" {
			result.PlanID = result.ExpectedID(dev.PublicID)
		}
		if req.Action == "plan" {
			return nil
		}
		if result.Status != "ready" || req.PlanID != result.PlanID {
			return errReconciliationChanged
		}
		for _, change := range result.Changes {
			for _, p := range change.Codex {
				ids := []string{p.ID}
				if p.UsePrior {
					ids = append(ids, p.PriorID)
				}
				for _, proofID := range ids {
					if _, err := tx.ExecContext(ctx, `INSERT INTO usage_codex_proofs (user_id,device_id,proof_id,plan_id,date,vendor,model) VALUES (?,?,?,?,?,?,?)`, userID, dev.ID, proofID, result.PlanID, p.Date, p.Vendor, p.Model); err != nil {
						return err
					}
				}
			}
			if err := s.replaceReviewed(ctx, tx, userID, dev.ID, result.PlanID, change.Before, change.After, false); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO usage_reconciliations (user_id,device_id,plan_id,idempotency_key,batch_hash,changes_json,applied_at) VALUES (?,?,?,?,?,?,?)`, userID, dev.ID, result.PlanID, req.Batch.IdempotencyKey, batchHash, entries, s.clock())
		result.Status = "applied"
		return err
	})
	return result, err
}

func (s *Store) revertUsage(ctx context.Context, tx *sql.Tx, userID, deviceID int64, result syncagg.ReconcileResult) error {
	var rows []syncagg.DailyModel
	var extra []usageDay
	for _, c := range result.Changes {
		if len(c.After) == 0 {
			extra = append(extra, usageDay{c.Tool, c.Date})
		}
		rows = append(rows, c.After...)
	}
	days, err := compareDays(ctx, tx, userID, deviceID, rows, extra...)
	if err != nil {
		return err
	}
	for _, c := range result.Changes {
		day := days[usageDay{c.Tool, c.Date}]
		if day == nil || day.repaired || len(day.before) != len(c.After) {
			return errReconciliationChanged
		}
		// Restoring local tokens beside an unrelated account added since
		// the original migration could double count the same usage.
		if day.otherAccount {
			for _, old := range c.Before {
				if old.Tool == "cursor" && old.SourceScope == syncagg.ScopeDeviceLocal && hasTokens(old) {
					return errReconciliationChanged
				}
			}
		}
		current := indexUsage(day.before)
		for _, r := range c.After {
			if current[keyOf(r)] != r {
				return errReconciliationChanged
			}
		}
		if err := s.replaceReviewed(ctx, tx, userID, deviceID, result.PlanID, c.After, c.Before, true); err != nil {
			return err
		}
	}
	return nil
}

const usageWhere = "user_id=? AND device_id=? AND source_scope=? AND tool=? AND source_key_hash=? AND date=? AND vendor=? AND model=?"

func usageArgs(userID, deviceID int64, r syncagg.DailyModel) []any {
	return []any{userID, deviceFor(r, deviceID), r.SourceScope, r.Tool, r.SourceKeyHash, r.Date, r.Vendor, r.Model}
}

// Archive exact rows in the audit record and keep separate tombstones so
// legacy clients cannot restore withdrawn keys, even with higher revisions.
// A shared account row from a different device is never modified here.
func (s *Store) replaceReviewed(ctx context.Context, tx *sql.Tx, userID, deviceID int64, id string, from, to []syncagg.DailyModel, undo bool) error {
	before, after := indexUsage(from), indexUsage(to)
	var revision int64
	for _, r := range to {
		revision = max(revision, r.Revision)
	}
	for _, r := range from {
		revision = max(revision, r.Revision)
	}
	for _, r := range from {
		if after[keyOf(r)] == r {
			continue
		}
		args := usageArgs(userID, deviceID, r)
		res, err := tx.ExecContext(ctx, "DELETE FROM usage_daily_model WHERE "+usageWhere+" AND revision=? AND COALESCE(NULLIF(writer_device_id,0),device_id)=?", append(args, r.Revision, deviceID)...)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errReconciliationChanged
		}
		if _, kept := after[keyOf(r)]; kept {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_retired_keys (user_id,device_id,source_scope,tool,source_key_hash,date,vendor,model,plan_id,revision,actor_device_id) VALUES (?,?,?,?,?,?,?,?,?,?,?)`, append(args, id, revision, deviceID)...); err != nil {
			return err
		}
	}
	for _, r := range to {
		if before[keyOf(r)] == r {
			continue
		}
		args := usageArgs(userID, deviceID, r)
		var actor, revision int64
		var retiredBy string
		err := tx.QueryRowContext(ctx, "SELECT plan_id,actor_device_id,revision FROM usage_retired_keys WHERE "+usageWhere, args...).Scan(&retiredBy, &actor, &revision)
		switch err {
		case nil:
			if actor != deviceID || (undo && retiredBy != id) || (!undo && r.Revision <= revision) {
				return errReconciliationChanged
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM usage_retired_keys WHERE "+usageWhere, args...); err != nil {
				return err
			}
		case sql.ErrNoRows:
			if _, kept := before[keyOf(r)]; undo && !kept {
				return errReconciliationChanged
			}
		default:
			return err
		}
		if err := insertUsage(ctx, tx, userID, deviceID, r, s.clock()); err != nil {
			return err
		}
	}
	return nil
}
