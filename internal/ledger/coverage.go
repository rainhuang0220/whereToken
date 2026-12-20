package ledger

import (
	"database/sql"
	"errors"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

// AuditedWindow is a persisted, paginated observation. To may include
// the open UTC day when collected before midnight.
type AuditedWindow struct {
	DayRange
	ObservedAt time.Time
	Open       bool
	Zero       bool
}

// AuditedWindows reads window metadata only. Retained public snapshots,
// provisional results and legacy aggregate fallbacks prove no coverage.
func (l *Ledger) AuditedWindows(source, since string) ([]AuditedWindow, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rows, err := l.db.Query(`SELECT a.window_from, a.window_to, a.observed_at, a.validation, a.declared, a.raw_rows,
		       (a.miss = 0 AND a.cache_read = 0 AND a.cache_create = 0 AND a.output = 0
		         AND a.days > 0 AND a.deduped > 0 AND a.deduped <= a.raw_rows
		         AND (a.declared = a.raw_rows OR a.declared = -1))
		FROM api_window_audits a
		WHERE a.source=? AND a.window_to>=? AND a.validation IN ('ok','open')
		AND EXISTS (SELECT 1 FROM api_observations o WHERE o.source=a.source AND o.window_from=a.window_from
		  AND o.window_to=a.window_to AND o.coverage='window' AND o.origin='api')
		ORDER BY a.window_from, a.window_to`, source, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var windows []AuditedWindow
	for rows.Next() {
		var w AuditedWindow
		var observed, validation string
		var declared, raw int
		var measuredZero bool
		if err := rows.Scan(&w.From, &w.To, &observed, &validation, &declared, &raw, &measuredZero); err != nil {
			return nil, err
		}
		w.ObservedAt, err = time.Parse(time.RFC3339Nano, observed)
		if err != nil {
			return nil, err
		}
		w.Open = validation == "open"
		w.Zero = (declared == 0 && raw == 0) || measuredZero
		windows = append(windows, w)
	}
	return windows, rows.Err()
}

// ErrObservationRegression leaves the original evidence intact. API window
// reconciliation may add or reattribute usage. Reductions require a separate
// audited correction path.
var ErrObservationRegression = errors.New("account observation would reduce confirmed daily usage")

// WindowRegression reports the first affected UTC day and the number of
// reductions. The protected maximum need not be the current observation in
// a legacy ledger. Never embed day-level usage in errors or persisted health.
type WindowRegression struct {
	FirstUTC        time.Time
	AffectedDays    int
	ProtectedTokens int64
	ObservedTokens  int64
}

func (*WindowRegression) Error() string { return ErrObservationRegression.Error() }
func (*WindowRegression) Unwrap() error { return ErrObservationRegression }

// NoteAuditedWindow persists coverage and the measured response together.
func (l *Ledger) NoteAuditedWindow(source string, a WindowAudit, at time.Time, events []event.UsageEvent) error {
	if source == "" || a.From == "" || a.To == "" || a.From > a.To || at.IsZero() ||
		(a.Validation != "ok" && a.Validation != "open") {
		return errors.New("ledger observation rejected")
	}
	return l.noteAccountWindow(source, a.From, a.To, at, events, &a)
}

func checkWindowTotals(tx *sql.Tx, source, from, to string, days []dayComp) error {
	newTotal := make(map[string]int64, len(days))
	for _, d := range days {
		newTotal[d.Day] = d.Miss + d.CacheRead + d.CacheCreate + d.Output
	}
	// A local-calendar snapshot and a UTC day are different buckets. Only
	// retire a specific snapshot day if its unreverted correction and both
	// exact observations still exist. All API highs remain protected.
	rows, err := tx.Query(`SELECT d.day, MAX(d.miss+d.cache_read+d.cache_create+d.output)
		FROM api_observation_days d JOIN api_observations o ON o.source=d.source AND o.payload_hash=d.payload_hash
		WHERE d.source=? AND d.day BETWEEN ? AND ? AND o.origin IN ('api','verified_snapshot','dashboard_csv','hosted_history')
		AND NOT (d.source='cursor' AND o.origin='verified_snapshot' AND o.coverage='retained' AND EXISTS (
			SELECT 1 FROM cursor_snapshot_revisions r
			JOIN api_observations c ON c.source=d.source AND c.payload_hash=r.replacement_hash
			JOIN api_observation_days v ON v.source=c.source AND v.payload_hash=c.payload_hash AND v.day=r.day
			WHERE r.day=d.day AND r.baseline_hash=d.payload_hash
			AND r.reason='cursor-local-snapshot-to-utc-v2' AND r.reverted_at='' AND r.zone<>''
			AND r.before_tokens=d.miss+d.cache_read+d.cache_create+d.output
			AND r.after_tokens=v.miss+v.cache_read+v.cache_create+v.output AND r.after_tokens>0
			AND c.origin='dashboard_csv' AND c.coverage='retained' AND c.tokens=r.after_tokens
			AND c.window_from=r.day AND c.window_to=r.day AND c.observed_at=r.applied_at))
		GROUP BY d.day ORDER BY d.day`, source, from, to)
	if err != nil {
		return err
	}
	defer rows.Close()
	var regression WindowRegression
	for rows.Next() {
		var day string
		var total int64
		if err := rows.Scan(&day, &total); err != nil {
			return err
		}
		if newTotal[day] >= total {
			continue
		}
		regression.AffectedDays++
		if regression.AffectedDays == 1 {
			regression.FirstUTC, err = time.Parse(time.DateOnly, day)
			if err != nil {
				return ErrObservationRegression
			}
			regression.ProtectedTokens = total
			regression.ObservedTokens = newTotal[day]
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if regression.AffectedDays > 0 {
		return &regression
	}
	return nil
}
