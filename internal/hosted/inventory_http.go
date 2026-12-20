package hosted

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

var errUsageTimezone = errors.New("usage timezone mismatch")
var zoneName = regexp.MustCompile(`^[a-zA-Z0-9_+-]+(/[a-zA-Z0-9_+-]+)*$`)

func (s *server) syncInventory(w http.ResponseWriter, r *http.Request) {
	s.syncDelta(w, r, false)
}

func (s *server) syncAdvance(w http.ResponseWriter, r *http.Request) {
	s.syncDelta(w, r, true)
}

// Neither a read nor a failed conditional write enrolls a source, updates
// device activity, or changes the user's timezone.
func (s *server) syncDelta(w http.ResponseWriter, r *http.Request, advance bool) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	if !s.limit(r, r.URL.Path, 30) {
		http.Error(w, "rate limited", 429)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		writeDeviceLookupError(w, ErrUnauthorized)
		return
	}
	store, ctx := s.opts.Store, r.Context()
	dev, user, err := store.lookupDevice(ctx, token, false)
	if err == nil {
		dev, err = store.usageDevice(ctx, dev)
	}
	if err != nil {
		writeDeviceLookupError(w, err)
		return
	}

	var req syncagg.AdvanceRequest
	var dst any = &req.InventoryRequest
	var size int64 = 1024
	if advance {
		size += 2 << 20
		dst = &req
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, size))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF ||
		req.DeviceID != dev.PublicID || len(req.Timezone) > 64 || !zoneName.MatchString(req.Timezone) ||
		req.CursorSource != "" && !syncagg.ValidReviewID(req.CursorSource) ||
		advance && !validAdvance(req, dev, user) {
		http.Error(w, "invalid sync request", 400)
		return
	}
	var result syncagg.Inventory
	var timezone, tool string
	if advance {
		tool = req.Batch.DailyModelUsage[0].Tool
	}
	err = store.withUserTx(ctx, user.ID, func(tx *sql.Tx) error {
		if err := checkUsageWriter(ctx, tx, user.ID, dev); err != nil {
			return err
		}
		if err := checkLedgerBinding(ctx, tx, dev, r.Header.Get("X-WhereToken-Usage-Source"), true); err != nil {
			return err
		}
		timezone, err = inventoryTimezone(ctx, tx, user.ID, req.Timezone)
		if err != nil {
			return err
		}
		sources, err := inventorySources(ctx, tx, user, dev, req.CursorSource, tool)
		if err != nil {
			return err
		}
		if !advance {
			result = sources.inventory()
			return nil
		}
		// The receipt covers the precondition as well as the submitted
		// counters. A full-batch replay is a different operation.
		body, err := json.Marshal(req)
		if err != nil {
			return err
		}
		if err := sources.checkAdvance(&req); err != nil {
			return err
		}
		return store.commitBatch(ctx, tx, user.ID, dev, req.Batch, sha256.Sum256(body), false)
	})
	switch err {
	case nil:
		if advance {
			w.WriteHeader(200)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(result)
	case ErrUnauthorized:
		writeDeviceLookupError(w, err)
	case errSyncPaused:
		writeSyncPaused(w)
	case errSourceConflict:
		w.Header().Set("X-WhereToken-Usage-Source", "required")
		http.Error(w, "original ledger required", 409)
	case errUsageTimezone:
		if zoneName.MatchString(timezone) {
			w.Header().Set("X-WhereToken-Timezone", timezone)
		}
		http.Error(w, "usage timezone mismatch", 409)
	case errInvalidReconciliation:
		http.Error(w, "invalid sync keys", 400)
	case errReconciliationRequired:
		w.Header().Set("X-WhereToken-Reconcile", "required")
		http.Error(w, "reconciliation required", 409)
	case errReconciliationChanged, ErrRevisionClash, ErrStaleRevision, ErrIdempotency:
		http.Error(w, "history changed or requires review", 409)
	default:
		http.Error(w, "server error", 500)
	}
}

// Legacy interactive reviews still work before enrollment. Conditional
// writes and automatic reviews must always prove an enrolled source.
func checkLedgerBinding(ctx context.Context, tx *sql.Tx, dev Device, binding string, required bool) error {
	var expected []byte
	err := tx.QueryRowContext(ctx, "SELECT binding_hash FROM usage_source_devices WHERE user_id=? AND device_id=? FOR UPDATE", dev.UserID, dev.writer()).Scan(&expected)
	if err == sql.ErrNoRows && !required {
		return nil
	}
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	raw, decodeErr := hex.DecodeString(binding)
	if err == sql.ErrNoRows || decodeErr != nil || len(raw) != 32 || !bytes.Equal(expected, hashBytes(raw)) {
		return errSourceConflict
	}
	return nil
}

// UTC is also the schema default for new accounts. Only an entirely
// unpopulated account can adopt its first writer's timezone. Never map
// "Local" to the server's location or infer offsets from today's date.
func inventoryTimezone(ctx context.Context, tx *sql.Tx, uid int64, want string) (string, error) {
	var current string
	if err := tx.QueryRowContext(ctx, "SELECT timezone FROM users WHERE id=?", uid).Scan(&current); err != nil {
		return "", err
	}
	if current == want {
		return current, nil
	}
	if current == "UTC" {
		var exists bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_daily_model WHERE user_id=?)
            OR EXISTS(SELECT 1 FROM usage_retired_keys WHERE user_id=?)
            OR EXISTS(SELECT 1 FROM usage_history_repairs WHERE user_id=? AND reverted_at IS NULL)
            OR EXISTS(SELECT 1 FROM usage_reconciliations WHERE user_id=?)
            OR EXISTS(SELECT 1 FROM usage_codex_proofs WHERE user_id=?)`, uid, uid, uid, uid, uid).Scan(&exists)
		if err != nil || !exists {
			return current, err
		}
	}
	return current, errUsageTimezone
}

func validAdvance(req syncagg.AdvanceRequest, dev Device, user User) bool {
	b := req.Batch
	rows := b.DailyModelUsage
	if !syncagg.ValidReviewID(req.Version) || b.Timezone != req.Timezone || b.Validate() != nil || !validBatchOwner(b, dev, user) ||
		len(rows) == 0 || len(rows) > 20000 || len(b.Sources) > 1 {
		return false
	}
	first := rows[0]
	if first.Tool != "codex" && len(b.CodexReceipts) > 0 {
		return false
	}
	for _, state := range b.Sources {
		if state.Tool != first.Tool || state.SourceScope != first.SourceScope || state.SourceKeyHash != first.SourceKeyHash {
			return false
		}
	}
	for _, r := range rows {
		if r.Tool != first.Tool || r.SourceScope != first.SourceScope || r.SourceKeyHash != first.SourceKeyHash ||
			!hasTokens(r) && r.Requests == 0 && r.UserTurns == 0 ||
			r.Tool == "cursor" && r.SourceScope == syncagg.ScopeDeviceLocal && hasTokens(r) {
			return false
		}
	}
	return first.SourceScope != syncagg.ScopeAccountGlobal || syncagg.CursorRows(rows, req.CursorSource)
}
