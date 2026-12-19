package ledger

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

// MixedCorrection is safe to display locally without exposing the source
// session, request key, payload or database row number.
type MixedCorrection struct {
	ID            string
	At            time.Time
	Before, After int64
	Active        bool
}

// MixedCorrections lists the most recent corrections first, including those
// that have already been undone.
func (l *Ledger) MixedCorrections() ([]MixedCorrection, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	list, _, err := mixedHistory(tx, "")
	return list, err
}

// UndoMixedCorrection binds selection to a specific revision, never just a
// fact. Even a later correction followed by its own revert expires the ID.
func (l *Ledger) UndoMixedCorrection(id string) (bool, error) {
	if len(id) != sha256.Size*2 {
		return false, ErrCorrectionRejected
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	list, key, err := mixedHistory(tx, id)
	if err != nil {
		return false, err
	}
	if len(list) != 1 {
		return false, ErrCorrectionRejected
	}
	if !list[0].Active {
		return false, nil
	}
	return revertTx(tx, key, "revert:"+mixedReason)
}

// Both reads and writes verify both recorded payloads. Comparing every
// stored column also guards against data damage that left a hash unchanged.
func mixedHistory(tx *sql.Tx, selected string) ([]MixedCorrection, string, error) {
	rows, err := tx.Query(`SELECT r.id,r.fact_id,r.prev_parser_version,r.next_parser_version,r.prev_hash,r.next_hash,
		r.prev_model,r.next_model,r.prev_vendor,r.next_vendor,r.prev_ts,r.next_ts,
		r.prev_miss,r.prev_cache_read,r.prev_cache_create,r.prev_output,r.prev_reasoning,
		r.next_miss,r.next_cache_read,r.next_cache_create,r.next_output,r.next_reasoning,
		r.prev_quality,r.next_quality,r.prev_derivation,r.next_derivation,
		NOT EXISTS(SELECT 1 FROM revisions later WHERE later.fact_id=r.fact_id AND later.id>r.id)
		AND f.id='codex'||char(31)||f.session_id||char(31)||f.request_key
		AND f.parser_version=r.next_parser_version AND f.payload_hash=r.next_hash AND f.skip_request=0
		AND f.model=r.next_model AND f.vendor=r.next_vendor AND f.ts=r.next_ts
		AND f.miss=r.next_miss AND f.cache_read=r.next_cache_read AND f.cache_create=r.next_cache_create
		AND f.output=r.next_output AND f.reasoning=r.next_reasoning AND f.quality=r.next_quality AND f.derivation=r.next_derivation
		FROM revisions r JOIN facts f ON f.id=r.fact_id
		WHERE r.reason=? AND f.source='codex' ORDER BY r.id DESC`, mixedReason)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []MixedCorrection{}
	var key string
	for rows.Next() {
		var rev int64
		var factID string
		var from, to int
		var before, after fact
		var active bool
		if err := rows.Scan(&rev, &factID, &from, &to, &before.Hash, &after.Hash,
			&before.Model, &after.Model, &before.Vendor, &after.Vendor, &before.TS, &after.TS,
			&before.Miss, &before.CacheRead, &before.CacheCreate, &before.Output, &before.Reasoning,
			&after.Miss, &after.CacheRead, &after.CacheCreate, &after.Output, &after.Reasoning,
			&before.Quality, &after.Quality, &before.Derivation, &after.Derivation, &active); err != nil {
			return nil, "", err
		}
		identity := fmt.Sprintf("codex-mixed-v4\x00%d\x00%s\x00%d\x00%d\x00%s\x00%s",
			rev, factID, from, to, before.Hash, after.Hash)
		id := fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
		if selected != "" && selected != id {
			continue
		}
		if (from != 1 && from != 2) || to != event.CodexFormat || before.Hash != hashFact(before) || after.Hash != hashFact(after) ||
			before.TS != after.TS || before.Model != after.Model || before.Vendor != after.Vendor || before.Quality != after.Quality ||
			before.Derivation != event.DeriveDerived || (after.Derivation != event.DeriveDerived && after.Derivation != event.CodexReplay) || !superset(before, after) {
			return nil, "", ErrCorrectionRejected
		}
		key = factID
		out = append(out, MixedCorrection{ID: id, At: time.Unix(0, before.TS).UTC(), Before: factTokens(before), After: factTokens(after), Active: active})
	}
	return out, key, rows.Err()
}
