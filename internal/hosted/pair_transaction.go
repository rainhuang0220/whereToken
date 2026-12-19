package hosted

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

var errPairClosed = errors.New("pairing challenge expired or already decided")

// A pending approval contains only public IDs. A challenge
// consumed by an earlier release has no reservation and stays consumed.
type pairMeta struct {
	DeviceMeta
	Reserved    string `json:"reserved_device_id,omitempty"`
	ApprovedFor string `json:"approved_for,omitempty"`
}

type pairState struct {
	secret           []byte
	owner            sql.NullInt64
	meta             pairMeta
	expires          time.Time
	consumed, denied sql.NullTime
}

func readPair(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, code string, lock bool) (pairState, error) {
	var p pairState
	q := `SELECT secret_hash,user_id,device_meta,expires_at,consumed_at,denied_at FROM pairing_challenges WHERE display_code=?`
	if lock {
		q += " FOR UPDATE"
	}
	var raw []byte
	err := db.QueryRowContext(ctx, q, code).Scan(&p.secret, &p.owner, &raw, &p.expires, &p.consumed, &p.denied)
	if err == sql.ErrNoRows {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(raw, &p.meta)
	return p, err
}

func pairUpdated(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errPairClosed
	}
	return nil
}

// Always lock the account before the challenge, as account deletion does.
// A direct ConsumePair closes a challenge. Only the authenticated browser
// path can additionally reserve a credential for the polling device.
func (s *Store) decidePair(ctx context.Context, code string, userID int64, sess *Session, accept bool, clock func() time.Time) (pairMeta, error) {
	var result pairMeta
	err := s.withUserTx(ctx, userID, func(tx *sql.Tx) error {
		var accountID string
		if err := tx.QueryRowContext(ctx, "SELECT public_id FROM users WHERE id=? AND deleted_at IS NULL", userID).Scan(&accountID); err != nil {
			return err
		}
		var sessionExpiry time.Time
		if sess != nil {
			var csrf []byte
			err := tx.QueryRowContext(ctx, "SELECT expires_at,csrf_hash FROM web_sessions WHERE id=? AND user_id=? FOR UPDATE", sess.ID, userID).Scan(&sessionExpiry, &csrf)
			if err != nil {
				return err
			}
			if !hmac.Equal(sess.CSRFHash, csrf) {
				return ErrUnauthorized
			}
		}
		p, err := readPair(ctx, tx, code, true)
		if err != nil {
			return err
		}
		now := clock()
		if sess != nil && !sessionExpiry.After(now) {
			return ErrUnauthorized
		}
		if p.consumed.Valid || p.denied.Valid || p.owner.Valid || !p.expires.After(now) {
			return errPairClosed
		}
		result.DeviceMeta = p.meta.DeviceMeta
		if !accept {
			return pairUpdated(tx.ExecContext(ctx, `UPDATE pairing_challenges SET user_id=?,denied_at=? WHERE display_code=? AND user_id IS NULL AND consumed_at IS NULL AND denied_at IS NULL AND expires_at>?`, userID, now, code, now))
		}
		if sess != nil {
			result.ApprovedFor = accountID
			result.Reserved, err = newUUID4()
			if err != nil {
				return err
			}
		}
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return pairUpdated(tx.ExecContext(ctx, `UPDATE pairing_challenges SET user_id=?,consumed_at=?,device_meta=? WHERE display_code=? AND user_id IS NULL AND consumed_at IS NULL AND denied_at IS NULL AND expires_at>?`, userID, now, raw, code, now))
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrUnauthorized
	}
	return result, err
}

func (p pairState) status(now time.Time) string {
	switch {
	case p.denied.Valid:
		return "denied"
	case p.consumed.Valid && p.meta.Reserved == "":
		return "consumed"
	case !p.expires.After(now):
		return "expired"
	case p.consumed.Valid:
		return "approved"
	default:
		return "pending"
	}
}

// Read-only polls need no locks. A ready exchange rechecks everything
// after acquiring the same user/challenge locks as confirmation. Inserting
// the device and spending the reservation commit or roll back together.
func (s *Store) pollPair(ctx context.Context, code, secret string, clock func() time.Time) (string, pairPending, error) {
	var delivery pairPending
	initial, err := readPair(ctx, s.db, code, false)
	if err != nil {
		return "", delivery, err
	}
	digest := hashBytes([]byte(secret))
	if !hmac.Equal(initial.secret, digest) {
		return "", delivery, ErrUnauthorized
	}
	status := initial.status(clock())
	if status != "approved" {
		return status, delivery, nil
	}
	if !initial.owner.Valid {
		return "", delivery, ErrUnauthorized
	}
	id := initial.owner.Int64
	err = s.withUserTx(ctx, id, func(tx *sql.Tx) error {
		p, err := readPair(ctx, tx, code, true)
		if err != nil {
			return err
		}
		if p.owner != initial.owner || !hmac.Equal(p.secret, digest) {
			return ErrUnauthorized
		}
		status = p.status(clock())
		if status != "approved" {
			return nil
		}
		if p.meta != initial.meta || p.meta.ApprovedFor == "" {
			return ErrUnauthorized
		}
		if err := tx.QueryRowContext(ctx, "SELECT github_login,source_hmac_key FROM users WHERE id=? AND public_id=? AND deleted_at IS NULL", id, p.meta.ApprovedFor).Scan(&delivery.login, &delivery.hmacKey); err != nil {
			return err
		}
		dev, raw, err := s.insertDevice(ctx, tx, id, p.meta.Reserved, p.meta.DeviceMeta)
		if err != nil {
			return err
		}
		delivery.deviceID, delivery.rawToken = dev.PublicID, raw
		meta, err := json.Marshal(p.meta.DeviceMeta)
		if err != nil {
			return err
		}
		return pairUpdated(tx.ExecContext(ctx, `UPDATE pairing_challenges SET device_meta=? WHERE display_code=? AND user_id=? AND consumed_at IS NOT NULL AND denied_at IS NULL AND expires_at>?`, meta, code, id, clock()))
	})
	if errors.Is(err, errPairClosed) {
		return "expired", pairPending{}, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrUnauthorized
	}
	if err != nil {
		return "", pairPending{}, err
	}
	return status, delivery, nil
}
