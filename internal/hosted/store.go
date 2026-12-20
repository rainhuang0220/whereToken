package hosted

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/syncagg"

	_ "github.com/go-sql-driver/mysql"
)

var (
	ErrNotFound      = errors.New("not found")
	errVerifiedMoved = errors.New("verified publication moved")
	errPublishBusy   = errors.New("publish busy")
	ErrStaleRevision = errors.New("stale revision")
	ErrRevisionClash = errors.New("revision conflict")
	ErrIdempotency   = errors.New("idempotency key reused with different body")
	ErrUnauthorized  = errors.New("unauthorized")
)

type GitHubIdentity struct {
	ID        int64
	Login     string
	AvatarURL string
}

type User struct {
	ID            int64
	PublicID      string
	GitHubID      int64
	Login         string
	AvatarURL     string
	ProfileSeed   string
	SourceHMACKey []byte
}

type Session struct {
	ID        int64
	UserID    int64
	CSRFToken string
	CSRFHash  []byte
	ExpiresAt time.Time
}

type DeviceMeta struct {
	Label         string
	OS            string
	Arch          string
	ClientVersion string
}

type Device struct {
	writerID      int64
	ID            int64
	UserID        int64
	PublicID      string
	Label         string
	OS            string
	Arch          string
	ClientVersion string
	LastSeenAt    time.Time
	LastSyncAt    time.Time
	Revoked       bool
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func Open(dsn string) (*Store, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, now: time.Now}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Store) UpsertGitHubUser(ctx context.Context, id GitHubIdentity) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT id, public_id, github_id, github_login, avatar_url, profile_seed, source_hmac_key FROM users WHERE github_id=? AND deleted_at IS NULL`, id.ID).Scan(
		&u.ID, &u.PublicID, &u.GitHubID, &u.Login, &u.AvatarURL, &u.ProfileSeed, &u.SourceHMACKey,
	)
	now := s.clock()
	if err == sql.ErrNoRows {
		publicID, err := newUUID4()
		if err != nil {
			return User{}, err
		}
		seed, err := newUUID4()
		if err != nil {
			return User{}, err
		}
		key, err := randomBytes(32)
		if err != nil {
			return User{}, err
		}
		res, err := s.db.ExecContext(ctx, `INSERT INTO users (public_id, github_id, github_login, avatar_url, profile_seed, source_hmac_key, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?)`,
			publicID, id.ID, id.Login, id.AvatarURL, seed, key, now, now)
		if err != nil {
			return User{}, err
		}
		pk, err := res.LastInsertId()
		if err != nil {
			return User{}, err
		}
		return User{ID: pk, PublicID: publicID, GitHubID: id.ID, Login: id.Login, AvatarURL: id.AvatarURL, ProfileSeed: seed, SourceHMACKey: key}, nil
	}
	if err != nil {
		return User{}, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE users SET github_login=?, avatar_url=?, updated_at=? WHERE id=?`, id.Login, id.AvatarURL, now, u.ID); err != nil {
		return User{}, err
	}
	u.Login = id.Login
	u.AvatarURL = id.AvatarURL
	return u, nil
}

func (s *Store) CreateSession(ctx context.Context, userID int64, ttl time.Duration) (string, Session, error) {
	raw, hash, err := newOpaqueToken()
	if err != nil {
		return "", Session{}, err
	}
	csrfRaw, csrfHash, err := newOpaqueToken()
	if err != nil {
		return "", Session{}, err
	}
	now := s.clock()
	exp := now.Add(ttl)
	res, err := s.db.ExecContext(ctx, `INSERT INTO web_sessions (user_id, token_hash, csrf_hash, expires_at, created_at, last_seen_at) VALUES (?,?,?,?,?,?)`,
		userID, hash, csrfHash, exp, now, now)
	if err != nil {
		return "", Session{}, err
	}
	pk, err := res.LastInsertId()
	if err != nil {
		return "", Session{}, err
	}
	return raw, Session{ID: pk, UserID: userID, CSRFToken: csrfRaw, ExpiresAt: exp}, nil
}

func (s *Store) LookupSession(ctx context.Context, raw string) (Session, error) {
	if raw == "" {
		return Session{}, ErrNotFound
	}
	hash := hashBytes([]byte(raw))
	var sess Session
	err := s.db.QueryRowContext(ctx, `SELECT id, user_id, expires_at, csrf_hash FROM web_sessions WHERE token_hash=?`, hash).Scan(&sess.ID, &sess.UserID, &sess.ExpiresAt, &sess.CSRFHash)
	if err == sql.ErrNoRows {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	if !sess.ExpiresAt.After(s.clock()) {
		return Session{}, ErrNotFound
	}
	return sess, nil
}

func (s *Store) DeleteSession(ctx context.Context, raw string) error {
	hash := hashBytes([]byte(raw))
	_, err := s.db.ExecContext(ctx, `DELETE FROM web_sessions WHERE token_hash=?`, hash)
	return err
}

func (s *Store) InsertDevice(ctx context.Context, userID int64, meta DeviceMeta) (Device, string, error) {
	publicID, err := newUUID4()
	if err != nil {
		return Device{}, "", err
	}
	return s.insertDevice(ctx, s.db, userID, publicID, meta)
}

func (s *Store) insertDevice(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, userID int64, publicID string, meta DeviceMeta) (Device, string, error) {
	raw, hash, err := newDeviceToken()
	if err != nil {
		return Device{}, "", err
	}
	now := s.clock()
	if meta.Label == "" {
		meta.Label = meta.OS + " " + meta.Arch
	}
	if len(meta.ClientVersion) > 64 {
		meta.ClientVersion = meta.ClientVersion[:64]
	}
	res, err := db.ExecContext(ctx, `INSERT INTO devices (user_id, public_id, label, os, arch, client_version, token_hash, token_version, created_at, last_seen_at) VALUES (?,?,?,?,?,?,?,1,?,?)`,
		userID, publicID, meta.Label, meta.OS, meta.Arch, meta.ClientVersion, hash, now, now)
	if err != nil {
		return Device{}, "", err
	}
	pk, err := res.LastInsertId()
	if err != nil {
		return Device{}, "", err
	}
	return Device{ID: pk, UserID: userID, PublicID: publicID, Label: meta.Label, OS: meta.OS, Arch: meta.Arch, ClientVersion: meta.ClientVersion}, raw, nil
}

// Serialize a user's competing device writes even when no aggregate or
// projection row exists yet. Callers keep network I/O outside this lock.
func (s *Store) withUserTx(ctx context.Context, userID int64, write func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	if err := tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id=? FOR UPDATE", userID).Scan(&id); err != nil {
		return err
	}
	if err := write(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ApplyUsage(ctx context.Context, userID, deviceID int64, rows []syncagg.DailyModel) error {
	return s.withUserTx(ctx, userID, func(tx *sql.Tx) error {
		return s.applyChecked(ctx, tx, userID, deviceID, rows, nil)
	})
}

func (s *Store) applyChecked(ctx context.Context, tx *sql.Tx, userID, deviceID int64, rows []syncagg.DailyModel, receipts []string) error {
	days, err := compareDays(ctx, tx, userID, deviceID, rows)
	if err != nil {
		return err
	}
	if err := checkCodexHistory(ctx, tx, userID, deviceID, days, receipts, nil); err != nil {
		return err
	}
	for _, day := range days {
		review, err := day.needsReview()
		if err != nil {
			return err
		}
		if review {
			return errReconciliationRequired
		}
	}
	// compareDays already read all relevant rows under the user lock.
	// A second SELECT per row would repeat the stale/revision checks.
	now := s.clock()
	for _, day := range days {
		before := indexUsage(day.before)
		for _, r := range day.after {
			k := keyOf(r)
			old, exists := before[k]
			if !exists {
				if err := insertUsage(ctx, tx, userID, deviceID, r, now); err != nil {
					return err
				}
				continue
			}
			if old == r {
				continue
			}
			// Replaying a shared aggregate must not let another device
			// claim the right to withdraw it. Mixed ownership stays unknown.
			var writer any = deviceID
			if day.writers[k] != deviceID {
				writer = nil
			}
			args := []any{r.Miss, r.CacheRead, r.CacheCreate, r.Output, r.Requests, r.UserTurns, r.Quality, r.Derivation, r.Revision, writer, now}
			args = append(args, usageArgs(userID, deviceID, r)...)
			res, err := tx.ExecContext(ctx, `UPDATE usage_daily_model SET miss=?,cache_read=?,cache_create=?,output=?,requests=?,user_turns=?,quality=?,derivation=?,revision=?,writer_device_id=?,updated_at=? WHERE `+usageWhere+" AND revision=?", append(args, old.Revision)...)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return ErrRevisionClash
			}
		}
	}
	return nil
}

func insertUsage(ctx context.Context, tx *sql.Tx, userID, deviceID int64, row syncagg.DailyModel, now time.Time) error {
	// Compare with the actual primary-key collation too. A spelling variant
	// of a retired model must not reappear as a new aggregate.
	key := usageArgs(userID, deviceID, row)
	args := append(key, row.Miss, row.CacheRead, row.CacheCreate, row.Output, row.Requests, row.UserTurns, row.Quality, row.Derivation, row.Revision, deviceID, now)
	res, err := tx.ExecContext(ctx, `INSERT INTO usage_daily_model (user_id,device_id,source_scope,tool,source_key_hash,date,vendor,model,miss,cache_read,cache_create,output,requests,user_turns,quality,derivation,revision,writer_device_id,updated_at)
 SELECT ?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,? FROM DUAL
 WHERE NOT EXISTS(SELECT 1 FROM usage_retired_keys WHERE `+usageWhere+")", append(args, key...)...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errReconciliationRequired
	}
	return nil
}

func (s *Store) SyncBatch(ctx context.Context, userID, deviceID int64, batch syncagg.Batch) error {
	return s.syncAuthorized(ctx, userID, Device{ID: deviceID, UserID: userID}, batch, "")
}

func (s *Store) syncAuthorized(ctx context.Context, userID int64, dev Device, batch syncagg.Batch, binding string) error {
	return s.syncBatchMode(ctx, userID, dev, batch, binding, false)
}

func (s *Store) syncBatchMode(ctx context.Context, userID int64, dev Device, batch syncagg.Batch, binding string, manual bool) error {
	body, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	return s.withUserTx(ctx, userID, func(tx *sql.Tx) error {
		if err := checkUsageWriter(ctx, tx, userID, dev); err != nil {
			if err != errSyncPaused || !manual {
				return err
			}
			// Only this physical credential resumes. A failed binding,
			// receipt or usage check rolls back the change as well.
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET sync_paused=0 WHERE user_id=? AND id=?`, userID, dev.writer()); err != nil {
				return err
			}
		}
		if err := checkBatchBinding(ctx, tx, dev, binding); err != nil {
			return err
		}
		return s.commitBatch(ctx, tx, userID, dev, batch, sum, true)
	})
}

// Both full uploads and conditional advances use the same revision,
// receipt, idempotency and source metadata checks under the user lock.
func (s *Store) commitBatch(ctx context.Context, tx *sql.Tx, userID int64, dev Device, batch syncagg.Batch, sum [sha256.Size]byte, allowReplay bool) error {
	deviceID := dev.ID
	var existing []byte
	err := tx.QueryRowContext(ctx, `SELECT body_hash FROM sync_revisions WHERE device_id=? AND idempotency_key=?`, deviceID, batch.IdempotencyKey).Scan(&existing)
	if err == nil {
		if !allowReplay {
			// A conditional write always needs a fresh inventory version.
			return ErrIdempotency
		}
		if string(existing) == string(sum[:]) {
			return nil
		}
		// Older successful batches stored a row-only hash. Recognize a
		// replay without applying any metadata from the new request.
		rows, err := json.Marshal(batch.DailyModelUsage)
		if err != nil {
			return err
		}
		legacy := sha256.Sum256(rows)
		if string(existing) == string(legacy[:]) {
			return nil
		}
		return ErrIdempotency
	}
	if err != sql.ErrNoRows {
		return err
	}
	var used int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_reconciliations WHERE user_id=? AND device_id=? AND idempotency_key=?`, userID, deviceID, batch.IdempotencyKey).Scan(&used); err != nil {
		return err
	}
	if used != 0 {
		return ErrIdempotency
	}
	if err := s.applyChecked(ctx, tx, userID, deviceID, batch.DailyModelUsage, batch.CodexReceipts); err != nil {
		return err
	}
	if tz := strings.TrimSpace(batch.Timezone); tz != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET timezone=? WHERE id=?`, tz, userID); err != nil {
			return err
		}
	}
	now := s.clock()
	for _, src := range batch.Sources {
		_, err := tx.ExecContext(ctx, `INSERT INTO source_states (user_id, device_id, tool, source_scope, source_key_hash, status, quality, detected, updated_at) VALUES (?,?,?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE status=VALUES(status), quality=VALUES(quality), detected=VALUES(detected), updated_at=VALUES(updated_at)`,
			userID, deviceID, src.Tool, string(src.SourceScope), src.SourceKeyHash, src.Status, src.Quality, boolToInt(src.Detected), now)
		if err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE devices SET last_sync_at=?, last_seen_at=? WHERE id=? AND user_id=?`, now, now, dev.writer(), userID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sync_revisions (user_id, device_id, idempotency_key, body_hash, schema_version, created_at) VALUES (?,?,?,?,?,?)`,
		userID, deviceID, batch.IdempotencyKey, sum[:], batch.SchemaVersion, now)
	return err
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (s *Store) ListUsage(ctx context.Context, userID int64, from, to string) ([]syncagg.DailyModel, error) {
	q := `SELECT device_id, source_scope, tool, source_key_hash, date, vendor, model, miss, cache_read, cache_create, output, requests, user_turns, quality, derivation, revision FROM usage_daily_model WHERE user_id=? AND date>=? AND date<=?`
	rows, err := s.db.QueryContext(ctx, q, userID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []syncagg.DailyModel
	for rows.Next() {
		var deviceID int64
		var date time.Time
		var row syncagg.DailyModel
		var scope string
		if err := rows.Scan(&deviceID, &scope, &row.Tool, &row.SourceKeyHash, &date, &row.Vendor, &row.Model, &row.Miss, &row.CacheRead, &row.CacheCreate, &row.Output, &row.Requests, &row.UserTurns, &row.Quality, &row.Derivation, &row.Revision); err != nil {
			return nil, err
		}
		row.SourceScope = syncagg.SourceScope(scope)
		row.Date = date.Format("2006-01-02")
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) HasUsage(ctx context.Context, userID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_daily_model WHERE user_id=?`, userID).Scan(&n)
	return n > 0, err
}

func (s *Store) UserTimezone(ctx context.Context, userID int64) string {
	var tz string
	if err := s.db.QueryRowContext(ctx, `SELECT timezone FROM users WHERE id=?`, userID).Scan(&tz); err != nil || tz == "" {
		return "UTC"
	}
	return tz
}

func (s *Store) ListDevices(ctx context.Context, userID int64) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, public_id, label, os, arch, client_version, last_seen_at, last_sync_at, revoked_at FROM devices WHERE user_id=? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		var seen, syncAt, rev sql.NullTime
		if err := rows.Scan(&d.ID, &d.UserID, &d.PublicID, &d.Label, &d.OS, &d.Arch, &d.ClientVersion, &seen, &syncAt, &rev); err != nil {
			return nil, err
		}
		d.LastSeenAt = seen.Time
		d.LastSyncAt = syncAt.Time
		d.Revoked = rev.Valid
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) SumUsage(ctx context.Context, userID int64, from, to string) (map[string]int64, error) {
	q := `SELECT tool, SUM(miss+cache_read+cache_create+output) FROM usage_daily_model WHERE user_id=? AND date>=? AND date<=? GROUP BY tool`
	rows, err := s.db.QueryContext(ctx, q, userID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var tool string
		var total int64
		if err := rows.Scan(&tool, &total); err != nil {
			return nil, err
		}
		out[tool] = total
	}
	return out, rows.Err()
}

func (s *Store) DeviceByToken(ctx context.Context, raw string) (Device, User, error) {
	return s.lookupDevice(ctx, raw, true)
}

func (s *Store) lookupDevice(ctx context.Context, raw string, touch bool) (Device, User, error) {
	if raw == "" {
		return Device{}, User{}, ErrUnauthorized
	}
	if s == nil || s.db == nil {
		return Device{}, User{}, errors.New("device store unavailable")
	}
	hash := hashBytes([]byte(raw))
	var d Device
	var revoked sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT id, user_id, public_id, label, os, arch, client_version, revoked_at FROM devices WHERE token_hash=?`, hash).Scan(
		&d.ID, &d.UserID, &d.PublicID, &d.Label, &d.OS, &d.Arch, &d.ClientVersion, &revoked,
	)
	if err == sql.ErrNoRows {
		return Device{}, User{}, ErrUnauthorized
	}
	if err != nil {
		return Device{}, User{}, err
	}
	if revoked.Valid {
		return Device{}, User{}, ErrUnauthorized
	}
	u, err := s.UserByID(ctx, d.UserID)
	if errors.Is(err, ErrNotFound) {
		return Device{}, User{}, ErrUnauthorized
	}
	if err != nil {
		return Device{}, User{}, err
	}
	if touch {
		_, _ = s.db.ExecContext(ctx, `UPDATE devices SET last_seen_at=? WHERE id=?`, s.clock(), d.ID)
	}
	return d, u, nil
}

func (s *Store) RevokeDevice(ctx context.Context, userID int64, publicID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE devices SET revoked_at=? WHERE user_id=? AND public_id=? AND revoked_at IS NULL`, s.clock(), userID, publicID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 0 {
		return err
	}
	// Another request can revoke the device after both authenticate.
	// Confirm the same owner and preserve the first revocation timestamp.
	var revoked int
	err = s.db.QueryRowContext(ctx, `SELECT 1 FROM devices WHERE user_id=? AND public_id=? AND revoked_at IS NOT NULL`, userID, publicID).Scan(&revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT id, public_id, github_id, github_login, avatar_url, profile_seed, source_hmac_key FROM users WHERE id=? AND deleted_at IS NULL`, id).Scan(
		&u.ID, &u.PublicID, &u.GitHubID, &u.Login, &u.AvatarURL, &u.ProfileSeed, &u.SourceHMACKey,
	)
	if err == sql.ErrNoRows {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) PutOAuthState(ctx context.Context, stateHash, verifierHash []byte, exp time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO oauth_states (state_hash, code_verifier_hash, expires_at, created_at) VALUES (?,?,?,?)`,
		stateHash, verifierHash, exp, s.clock())
	return err
}

func (s *Store) TakeOAuthState(ctx context.Context, stateHash, verifierHash []byte) error {
	var stored []byte
	var exp time.Time
	err := s.db.QueryRowContext(ctx, `SELECT code_verifier_hash, expires_at FROM oauth_states WHERE state_hash=?`, stateHash).Scan(&stored, &exp)
	if err == sql.ErrNoRows {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM oauth_states WHERE state_hash=?`, stateHash); err != nil {
		return err
	}
	if !exp.After(s.clock()) || !hmacEqual(stored, verifierHash) {
		return ErrNotFound
	}
	return nil
}

type pairRow struct {
	SecretHash []byte
	Meta       DeviceMeta
	ExpiresAt  time.Time
	ConsumedAt sql.NullTime
	DeniedAt   sql.NullTime
}

func (s *Store) CreatePairChallenge(ctx context.Context, code string, secretHash []byte, meta DeviceMeta, exp time.Time) error {
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO pairing_challenges (display_code, secret_hash, device_meta, expires_at, created_at) VALUES (?,?,?,?,?)`,
		code, secretHash, raw, exp, s.clock())
	return err
}

func (s *Store) GetPairChallenge(ctx context.Context, code string) (pairRow, error) {
	var row pairRow
	var meta []byte
	err := s.db.QueryRowContext(ctx, `SELECT secret_hash, device_meta, expires_at, consumed_at, denied_at FROM pairing_challenges WHERE display_code=?`, code).Scan(
		&row.SecretHash, &meta, &row.ExpiresAt, &row.ConsumedAt, &row.DeniedAt,
	)
	if err == sql.ErrNoRows {
		return pairRow{}, ErrNotFound
	}
	if err != nil {
		return pairRow{}, err
	}
	_ = json.Unmarshal(meta, &row.Meta)
	return row, nil
}

func (s *Store) DenyPair(ctx context.Context, code string, userID int64) error {
	_, err := s.decidePair(ctx, code, userID, nil, false, s.clock)
	return err
}

func (s *Store) ConsumePair(ctx context.Context, code string, userID int64) error {
	_, err := s.decidePair(ctx, code, userID, nil, true, s.clock)
	return err
}

func (s *Store) newDisplayCode(ctx context.Context) (string, error) {
	for i := 0; i < 16; i++ {
		b, err := randomBytes(8)
		if err != nil {
			return "", err
		}
		var code [8]byte
		alpha := pairAlphabet
		for j := 0; j < 8; j++ {
			code[j] = alpha[int(b[j])%len(alpha)]
		}
		cs := string(code[:])
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pairing_challenges WHERE display_code=?`, cs).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			return cs, nil
		}
	}
	return "", fmt.Errorf("display code exhausted")
}

func hmacEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := range a {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

func (s *Store) DeleteUsage(ctx context.Context, userID int64) error {
	return s.withUserTx(ctx, userID, func(tx *sql.Tx) error {
		// Keep pairings and source aliases, but prevent a background client
		// (including a legacy full uploader) from immediately undoing deletion.
		if _, err := tx.ExecContext(ctx, `UPDATE devices SET sync_paused=1 WHERE user_id=? AND revoked_at IS NULL`, userID); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM usage_daily_model WHERE user_id=?`,
			`DELETE FROM usage_reconciliations WHERE user_id=?`,
			`DELETE FROM usage_retired_keys WHERE user_id=?`,
			`DELETE FROM usage_codex_proofs WHERE user_id=?`,
			`DELETE FROM usage_history_repairs WHERE user_id=?`,
		} {
			if _, err := tx.ExecContext(ctx, q, userID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM source_states WHERE user_id=?`, userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sync_revisions WHERE user_id=?`, userID); err != nil {
			return err
		}
		if err := s.deletePublicProfile(ctx, tx, userID); err != nil {
			return err
		}
		return nil
	})
}

func (s *Store) DeleteAccount(ctx context.Context, userID int64) error {
	return s.withUserTx(ctx, userID, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM usage_daily_model WHERE user_id=?`,
			`DELETE FROM usage_reconciliations WHERE user_id=?`,
			`DELETE FROM usage_retired_keys WHERE user_id=?`,
			`DELETE FROM usage_codex_proofs WHERE user_id=?`,
			`DELETE FROM usage_history_repairs WHERE user_id=?`,
			`DELETE FROM source_states WHERE user_id=?`,
			`DELETE FROM sync_revisions WHERE user_id=?`,
			`DELETE FROM pairing_challenges WHERE user_id=?`,
			`DELETE FROM web_sessions WHERE user_id=?`,
			`DELETE FROM usage_source_devices WHERE user_id=?`,
			`DELETE FROM devices WHERE user_id=?`,
			`DELETE FROM public_projections WHERE user_id=?`,
			`DELETE FROM public_presentations WHERE user_id=?`,
			`DELETE FROM publish_jobs WHERE user_id=?`,
			`DELETE FROM profile_sessions WHERE user_id=?`,
			`DELETE FROM profile_exchange_codes WHERE user_id=?`,
			`DELETE FROM users WHERE id=?`,
		} {
			if _, err := tx.ExecContext(ctx, q, userID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("store unavailable")
	}
	return s.db.PingContext(ctx)
}
