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
)

const usageSourceMigration = `CREATE TABLE IF NOT EXISTS usage_source_devices (
  device_id BIGINT NOT NULL,
  user_id BIGINT NOT NULL,
  source_device_id BIGINT NOT NULL,
  binding_hash BINARY(32) NOT NULL,
  PRIMARY KEY (device_id),
  KEY idx_usage_source (user_id,binding_hash)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`

// A credential always revokes and reports activity as itself. Only usage
// rows, idempotency, and correction receipts follow the durable source.
func (dev Device) writer() int64 {
	if dev.writerID != 0 {
		return dev.writerID
	}
	return dev.ID
}

func (s *Store) usageDevice(ctx context.Context, dev Device) (Device, error) {
	var id int64
	var public string
	err := s.db.QueryRowContext(ctx, `SELECT d.id,d.public_id FROM usage_source_devices b
 JOIN devices d ON d.id=b.source_device_id AND d.user_id=b.user_id
 WHERE b.user_id=? AND b.device_id=?`, dev.UserID, dev.writer()).Scan(&id, &public)
	if errors.Is(err, sql.ErrNoRows) {
		return dev, nil
	}
	if err != nil {
		return Device{}, err
	}
	dev.writerID, dev.ID, dev.PublicID = dev.writer(), id, public
	return dev, nil
}

// Re-check after acquiring the user lock. Revocation or a competing
// registration may have won since the HTTP bearer check.
func checkUsageWriter(ctx context.Context, tx *sql.Tx, userID int64, dev Device) error {
	var source int64
	var paused bool
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(b.source_device_id,d.id),d.sync_paused FROM devices d
 LEFT JOIN usage_source_devices b ON d.id=b.device_id AND b.user_id=d.user_id
 WHERE d.user_id=? AND d.id=? AND d.revoked_at IS NULL FOR UPDATE`, userID, dev.writer()).Scan(&source, &paused)
	if errors.Is(err, sql.ErrNoRows) || err == nil && source != dev.ID {
		return ErrUnauthorized
	}
	if err == nil && paused {
		return errSyncPaused
	}
	return err
}

var (
	errSyncPaused     = errors.New("usage sync paused after deletion")
	errSourceChoice   = errors.New("existing usage needs source confirmation")
	errSourceConflict = errors.New("incompatible usage source")
)

// A fully withdrawn day can have no aggregate left. Its audit trail
// must still prevent a fresh pairing from bypassing the withdrawal.
const sourceHistory = `(
 SELECT device_id,date FROM usage_daily_model WHERE user_id=? AND device_id>0
 UNION ALL SELECT actor_device_id,date FROM usage_retired_keys WHERE user_id=?
 UNION ALL SELECT device_id,date FROM usage_codex_proofs WHERE user_id=?
 UNION ALL SELECT device_id,DATE(applied_at) FROM usage_reconciliations WHERE user_id=?
 UNION ALL SELECT device_id,date FROM usage_history_repairs WHERE user_id=? AND reverted_at IS NULL
) h`

func sourceOwnership(ctx context.Context, tx *sql.Tx, uid, id int64) (own, other bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(h.device_id=?),0),COALESCE(MAX(h.device_id<>?),0) FROM `+sourceHistory, id, id, uid, uid, uid, uid, uid).Scan(&own, &other)
	return
}

// A legacy writer may continue its own rows, or bootstrap an empty
// account. Only explicit enrollment may add another local history.
func checkBatchBinding(ctx context.Context, tx *sql.Tx, dev Device, binding string) error {
	if binding != "" {
		id, err := bindSourceTx(ctx, tx, dev, binding, "")
		if err != nil {
			return err
		}
		if id != dev.PublicID {
			return errSourceConflict
		}
		return nil
	}
	var enrolled bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM usage_source_devices WHERE user_id=? AND device_id=?)", dev.UserID, dev.writer()).Scan(&enrolled); err != nil {
		return err
	}
	if enrolled {
		return errSourceConflict
	}
	own, other, err := sourceOwnership(ctx, tx, dev.UserID, dev.ID)
	if err == nil && !own && other {
		return errSourceChoice
	}
	return err
}

// An approved device may enroll its own history, follow its ledger across
// pairings or explicitly adopt a revoked source belonging to this user.
// Never guess from amounts, date overlap, device labels, or login names.
func (s *Store) bindSource(ctx context.Context, dev Device, binding, choice string) (string, error) {
	var public string
	err := s.withUserTx(ctx, dev.UserID, func(tx *sql.Tx) error {
		var err error
		public, err = bindSourceTx(ctx, tx, dev, binding, choice)
		return err
	})
	return public, err
}

func bindSourceTx(ctx context.Context, tx *sql.Tx, dev Device, binding, choice string) (string, error) {
	raw, err := hex.DecodeString(binding)
	if err != nil || len(raw) != 32 {
		return "", errSourceConflict
	}
	digest := hashBytes(raw)
	writer := dev.writer()
	var current int64
	var saved []byte
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(b.source_device_id,d.id),b.binding_hash FROM devices d
  LEFT JOIN usage_source_devices b ON d.id=b.device_id AND b.user_id=d.user_id
  WHERE d.id=? AND d.user_id=? AND d.revoked_at IS NULL FOR UPDATE`, writer, dev.UserID).Scan(&current, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUnauthorized
	}
	if err != nil {
		return "", err
	}
	if saved != nil && !bytes.Equal(saved, digest) {
		return "", errSourceConflict
	}
	if saved == nil {
		own, others, err := sourceOwnership(ctx, tx, dev.UserID, writer)
		if err != nil {
			return "", err
		}
		var linked int64
		err = tx.QueryRowContext(ctx, `SELECT source_device_id FROM usage_source_devices WHERE user_id=? AND binding_hash=? LIMIT 1`, dev.UserID, digest).Scan(&linked)
		switch {
		case err == nil:
			if own && linked != writer {
				return "", errSourceConflict
			}
			current = linked
		case !errors.Is(err, sql.ErrNoRows):
			return "", err
		case choice != "" && choice != "new":
			if own {
				return "", errSourceConflict
			}
			// A bare public ID never authorizes access. Require this user's
			// reviewed, inactive source. An active alias must also be revoked.
			err = tx.QueryRowContext(ctx, `SELECT d.id FROM devices d WHERE d.user_id=? AND d.public_id=? AND d.revoked_at IS NOT NULL
    AND EXISTS(SELECT 1 FROM `+sourceHistory+` WHERE h.device_id=d.id)
    AND NOT EXISTS(SELECT 1 FROM usage_source_devices b JOIN devices a ON a.id=b.device_id
      WHERE b.user_id=d.user_id AND b.source_device_id=d.id AND a.revoked_at IS NULL) FOR UPDATE`, dev.UserID, choice, dev.UserID, dev.UserID, dev.UserID, dev.UserID, dev.UserID).Scan(&current)
			if errors.Is(err, sql.ErrNoRows) {
				return "", errSourceConflict
			}
			if err != nil {
				return "", err
			}
			// Rotate only after every credential for this source has
			// been revoked. A stale backup cannot silently rejoin.
			if _, err = tx.ExecContext(ctx, `DELETE FROM usage_source_devices WHERE user_id=? AND source_device_id=?`, dev.UserID, current); err != nil {
				return "", err
			}
		case !own && others && choice != "new":
			return "", errSourceChoice
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO usage_source_devices (device_id,user_id,source_device_id,binding_hash) VALUES(?,?,?,?)`, writer, dev.UserID, current, digest); err != nil {
			return "", err
		}
	}
	var public string
	if err := tx.QueryRowContext(ctx, "SELECT public_id FROM devices WHERE user_id=? AND id=?", dev.UserID, current).Scan(&public); err != nil {
		return "", err
	}
	if choice != "" && choice != "new" && public != choice || choice == "new" && current != writer {
		return "", errSourceConflict
	}
	return public, nil
}

type usageSourceOption struct {
	ID   string `json:"device_id"`
	From string `json:"from"`
	To   string `json:"to"`
}

func (s *Store) usageSourceOptions(ctx context.Context, userID int64) ([]usageSourceOption, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.public_id,DATE_FORMAT(MIN(h.date),'%Y-%m-%d'),DATE_FORMAT(MAX(h.date),'%Y-%m-%d')
 FROM `+sourceHistory+` JOIN devices d ON d.id=h.device_id WHERE d.user_id=? GROUP BY d.public_id ORDER BY MAX(h.date) DESC LIMIT 32`, userID, userID, userID, userID, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []usageSourceOption
	for rows.Next() {
		var item usageSourceOption
		if err = rows.Scan(&item.ID, &item.From, &item.To); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *server) bindUsageSource(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	if !s.limit(r, "usage-source", 30) {
		http.Error(w, "rate limited", 429)
		return
	}
	dev, _, err := s.deviceFromBearer(r)
	if err != nil {
		writeDeviceLookupError(w, err)
		return
	}
	var in struct {
		Binding string `json:"binding"`
		Choice  string `json:"choice"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid request", 400)
		return
	}
	id, err := s.opts.Store.bindSource(r.Context(), dev, in.Binding, in.Choice)
	switch err {
	case nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"device_id": id})
	case errSourceChoice:
		options, e := s.opts.Store.usageSourceOptions(r.Context(), dev.UserID)
		if e != nil {
			writeDeviceLookupError(w, e)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"sources": options})
	case errSourceConflict:
		http.Error(w, "source conflict", 409)
	default:
		writeDeviceLookupError(w, err)
	}
}
