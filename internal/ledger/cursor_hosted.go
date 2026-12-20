package ledger

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

const cursorHostedOrigin = "hosted_history"
const cursorSpanKey = "cursor_hosted_span:"

var errCursorPrefix = errors.New("cursor history requires an unambiguous prefix of the linked account")

// ValidateCursorPrefix preflights a plan before its Hosted portion is
// approved. It also works on a read-only ledger.
func (l *Ledger) ValidateCursorPrefix(subject string, events []event.UsageEvent, now time.Time) error {
	return l.restoreCursorPrefix(subject, events, now, false)
}

// RestoreCursorPrefix accepts reviewed, account-matched Hosted aggregates.
// Local noon is a day label, never a request timestamp. Keep each measured
// date separate so that a gap cannot imply coverage or erase another day.
func (l *Ledger) RestoreCursorPrefix(subject string, events []event.UsageEvent, now time.Time) error {
	return l.restoreCursorPrefix(subject, events, now, true)
}

func (l *Ledger) restoreCursorPrefix(subject string, events []event.UsageEvent, now time.Time, apply bool) error {
	if subject == "" || len(subject) > 200 || strings.TrimSpace(subject) != subject || metaSecret(subject) || len(events) == 0 || now.IsZero() {
		return errCursorPrefix
	}
	loc := events[0].Timestamp.Location()
	var additional int64
	seen := map[[3]string]bool{}
	for _, e := range events {
		ts := e.Timestamp
		if !validHostedCursorRow(e, loc, now) {
			return errCursorPrefix
		}
		key := [3]string{ts.Format(time.DateOnly), strings.ToLower(e.Vendor), strings.ToLower(e.Model)}
		if seen[key] {
			return errCursorPrefix
		}
		seen[key] = true
		before := additional
		for _, n := range []int64{e.Miss, e.CacheRead, e.CacheCreate, e.Output} {
			if n < 0 || n > math.MaxInt64-additional {
				return errCursorPrefix
			}
			additional += n
		}
		if before == additional {
			return errCursorPrefix
		}
	}
	days := groupDays(events)
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var linked bool
	if err := tx.QueryRow(`SELECT
	 (SELECT value FROM meta WHERE key='cursor_account_subject') IS ?
	 AND (SELECT value FROM meta WHERE key='cursor_history_decision_subject') IS ?
	 AND (SELECT value FROM meta WHERE key='cursor_history_decision') IS 'confirmed'
	 AND NOT EXISTS(SELECT 1 FROM meta WHERE key='cursor_history_account_hint' AND value NOT IN ('',?))`,
		subject, subject, subject).Scan(&linked); err != nil {
		return err
	}
	if !linked {
		return ErrCursorAccountMismatch
	}

	// Compare against both calendars. An older UTC row can still be the
	// same local date as a newer request near midnight. Include measured
	// quiet windows and overlay timestamps, even if since superseded.
	var first string
	var earliest sql.NullInt64
	var existing int64
	err = tx.QueryRow(`SELECT
	COALESCE((SELECT MIN(day) FROM (
	  SELECT day FROM api_observation_days WHERE source='cursor'
	  UNION ALL SELECT window_from FROM api_observations WHERE source='cursor' AND window_from!=''
	  UNION ALL SELECT window_from FROM api_window_audits WHERE source='cursor')), ''),
	(SELECT MIN(ts) FROM (
	  SELECT MIN(ts) AS ts FROM api_observation_details WHERE source='cursor'
	  UNION ALL SELECT MIN(ts) FROM api_attribution_details WHERE source='cursor')),
	COALESCE((SELECT SUM(ceiling) FROM (
	  SELECT MAX(miss+cache_read+cache_create+output) AS ceiling FROM api_observation_days
	  WHERE source='cursor' GROUP BY day)),0)`).Scan(&first, &earliest, &existing)
	if err != nil {
		return err
	}
	if first == "" || existing <= 0 || existing > math.MaxInt64-additional || days[len(days)-1].Day >= first {
		return errCursorPrefix
	}
	for _, d := range days {
		noon := time.Unix(0, d.Details[0].TS).In(loc)
		start := time.Date(noon.Year(), noon.Month(), noon.Day(), 0, 0, 0, 0, loc)
		end := start.AddDate(0, 0, 1)
		if end.After(now) || earliest.Valid && end.UnixNano() > earliest.Int64 {
			return errCursorPrefix
		}
		for i, r := range d.Details {
			if r.TS != noon.UnixNano() {
				return errCursorPrefix
			}
			d.Details[i].Provenance = cursorHostedOrigin
		}
		// Save the actual local-day bounds. They may be 23 or 25 hours
		// apart and must stay stable after a change of machine timezone.
		span := fmt.Sprintf("%d %d", start.UnixNano(), end.UnixNano())
		one := []dayComp{d}
		hash := observationHash("cursor-hosted-v1|"+span, one)
		meta := observationMeta{ObservedAt: now.UTC().Format(time.RFC3339Nano), Origin: cursorHostedOrigin, Coverage: "retained", WindowFrom: d.Day, WindowTo: d.Day}
		if !apply {
			if err := guardCursorPrefix(tx, meta, one); err != nil {
				return err
			}
			continue
		}
		if err := insertObservation(tx, "cursor", hash, d.Miss+d.CacheRead+d.CacheCreate+d.Output, len(d.Details), meta, one); err != nil {
			return err
		}
		if err := putMetaTx(tx, cursorSpanKey+hash, span); err != nil {
			return err
		}
	}
	if !apply {
		return nil
	}
	return tx.Commit()
}

func validHostedCursorRow(e event.UsageEvent, loc *time.Location, now time.Time) bool {
	ts := e.Timestamp
	if ts.Location() != loc || !ts.Before(now) || ts.UnixNano() <= 0 || !ts.Equal(time.Unix(0, ts.UnixNano())) ||
		!ts.Equal(time.Date(ts.Year(), ts.Month(), ts.Day(), 12, 0, 0, 0, loc)) {
		return false
	}
	// Only the daily model, four counters, and retained classification
	// may cross this boundary. Never accept endpoint or request metadata.
	return e.Source == "cursor" && e.Derivation == event.DeriveRetained && e.SkipRequest &&
		(e.Quality == "" || e.Quality == event.QualityDegraded) && (e.Provenance == "" || e.Provenance == cursorHostedOrigin) &&
		e.RequestID == "" && e.SessionID == "" && e.Workspace == "" && e.Provider == "" && e.SourceRoot == "" &&
		e.Reasoning == 0 && e.GrokCalls == 0 && e.QoderCredits == nil && e.Codex == nil &&
		len(e.Vendor) <= 32 && cursorHostedLabel(e.Vendor) && cursorHostedLabel(e.Model)
}

func cursorHostedLabel(v string) bool { return v == "" || exportModel.MatchString(v) && !metaSecret(v) }

// An API window cannot safely replace a local-day aggregate with just one
// of its UTC halves. Keep the aggregate until a reviewed reconciliation.
// Also reject requests in the other UTC half of that local day.
func guardCursorPrefix(tx *sql.Tx, meta observationMeta, days []dayComp) error {
	rows, err := tx.Query(`SELECT o.window_from,m.value FROM api_observations o
	 LEFT JOIN meta m ON m.key=?||o.payload_hash
	 WHERE o.source='cursor' AND o.origin='hosted_history'
	   AND o.window_from BETWEEN date(?,'-1 day') AND date(?,'+1 day')`, cursorSpanKey, meta.WindowFrom, meta.WindowTo)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var day, span string
		if err := rows.Scan(&day, &span); err != nil {
			return err
		}
		if day >= meta.WindowFrom && day <= meta.WindowTo {
			return ErrObservationRegression
		}
		var start, end int64
		if _, err := fmt.Sscan(span, &start, &end); err != nil || start >= end {
			return errCursorPrefix
		}
		for _, d := range days {
			for _, r := range d.Details {
				if r.TS >= start && r.TS < end {
					return ErrObservationRegression
				}
			}
		}
	}
	return rows.Err()
}

// A local date is part of the evidence, in addition to the four counters.
// Never turn a missing or altered Hosted detail into a fabricated UTC-noon
// observation. That fallback is only safe for older UTC-native providers.
func (l *Ledger) verifyCursorPrefix(days map[string]dayComp) error {
	rows, err := l.db.Query(`SELECT o.window_from,o.payload_hash,m.value FROM api_observations o
	 LEFT JOIN meta m ON m.key=?||o.payload_hash
	 WHERE o.source='cursor' AND o.origin='hosted_history'`, cursorSpanKey)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var day, hash, span string
		if err := rows.Scan(&day, &hash, &span); err != nil {
			return err
		}
		if d, ok := days[day]; ok && d.Hash == hash && observationHash("cursor-hosted-v1|"+span, []dayComp{d}) != hash {
			return errCursorPrefix
		}
	}
	return rows.Err()
}
