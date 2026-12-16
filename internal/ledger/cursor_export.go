package ledger

import (
	"database/sql"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

type ExportResult struct {
	Matched, Added, Days int
	Tokens               int64
	Through              string
}

var exportModel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:+-]{0,127}$`)

var ErrExportMismatch = errors.New("cursor export does not match linked history; include overlapping days from the same account")
var ErrExportInvalid = errors.New("cursor export has invalid or ambiguous measurements")

// ImportCursorExport only supplements a linked account. The CSV omits
// account/request IDs, so require exact prior rows down to the millisecond,
// model and each meter. Never merge two partial versions of one UTC day.
func (l *Ledger) ImportCursorExport(events []event.UsageEvent, now time.Time, apply bool) (ExportResult, error) {
	var result ExportResult
	var total int64
	timestamps := map[int64]bool{}
	for _, e := range events {
		ts := e.Timestamp.UnixNano()
		if e.Source != "cursor" || e.Derivation != event.DeriveProviderAPI || !e.SkipRequest ||
			(e.Provenance != "cursor_dashboard_csv" && e.Provenance != "cursor_dashboard_csv_grokbot") ||
			e.Timestamp.After(now) || ts <= 0 || timestamps[ts] || !exportModel.MatchString(e.Model) || strings.Contains(e.Model, "eyJ") {
			return result, ErrExportInvalid
		}
		timestamps[ts] = true
		for _, n := range []int64{e.Miss, e.CacheRead, e.CacheCreate, e.Output} {
			if n < 0 || n > math.MaxInt64-total {
				return result, ErrExportInvalid
			}
			total += n
		}
	}
	if total == 0 {
		return result, ErrExportInvalid
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var linked bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM meta s JOIN meta d ON d.value=s.value
 WHERE s.key='cursor_account_subject' AND s.value<>'' AND d.key='cursor_history_decision_subject'
 AND (SELECT value FROM meta WHERE key='cursor_history_decision')='confirmed')`).Scan(&linked); err != nil {
		return result, err
	}
	if !linked {
		return result, ErrExportMismatch
	}
	days := groupDays(events)
	var pending []dayComp
	for _, d := range days {
		// Check the newest window even if it explicitly recorded a quiet day.
		var hash, observed string
		err = tx.QueryRow(`SELECT payload_hash,observed_at FROM api_observations
    WHERE source='cursor' AND window_from<=? AND window_to>=? AND observed_at!=''
    ORDER BY substr(observed_at,1,19) DESC, substr(replace(substr(observed_at,21),'Z','') || '000000000',1,9) DESC,rowid DESC LIMIT 1`, d.Day, d.Day).Scan(&hash, &observed)
		prior := map[int64]observationDetail{}
		if err == nil {
			at, parseErr := time.Parse(time.RFC3339Nano, observed)
			if parseErr != nil || at.After(now) {
				return ExportResult{}, ErrExportInvalid
			}
			rows, err := tx.Query(`SELECT ts,model,miss,cache_read,cache_create,output FROM api_observation_details WHERE source='cursor' AND payload_hash=? AND day=?`, hash, d.Day)
			if err != nil {
				return ExportResult{}, err
			}
			for rows.Next() {
				var r observationDetail
				if err := rows.Scan(&r.TS, &r.Model, &r.Miss, &r.CacheRead, &r.CacheCreate, &r.Output); err != nil {
					rows.Close()
					return ExportResult{}, err
				}
				if _, ok := prior[r.TS]; ok {
					rows.Close()
					return ExportResult{}, ErrExportMismatch
				}
				prior[r.TS] = r
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return ExportResult{}, err
			}
			if len(prior) == 0 {
				return ExportResult{}, ErrExportMismatch
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return ExportResult{}, err
		}
		added := 0
		for _, r := range d.Details {
			if old, ok := prior[r.TS]; ok {
				if old.Model != r.Model || old.Miss != r.Miss || old.CacheRead != r.CacheRead || old.CacheCreate != r.CacheCreate || old.Output != r.Output {
					return ExportResult{}, ErrExportMismatch
				}
				delete(prior, r.TS)
				result.Matched++
				continue
			}
			added++
			result.Tokens += r.Miss + r.CacheRead + r.CacheCreate + r.Output
		}
		if len(prior) > 0 {
			return ExportResult{}, ErrExportMismatch
		}
		if added == 0 {
			continue
		}
		if err := checkWindowTotals(tx, "cursor", d.Day, d.Day, []dayComp{d}); err != nil {
			return ExportResult{}, err
		}
		pending = append(pending, d)
		result.Added += added
	}
	if result.Matched < 3 {
		return ExportResult{}, ErrExportMismatch
	}
	result.Through = days[len(days)-1].Day
	result.Days = len(pending)
	if !apply || len(pending) == 0 {
		return result, nil
	}
	for _, d := range pending {
		one := []dayComp{d}
		meta := observationMeta{Origin: "dashboard_csv", Coverage: "retained", WindowFrom: d.Day, WindowTo: d.Day, ObservedAt: now.UTC().Format(time.RFC3339Nano)}
		if err := insertObservation(tx, "cursor", observationHash("dashboard-csv-v1", one), d.Miss+d.CacheRead+d.CacheCreate+d.Output, len(d.Details), meta, one); err != nil {
			return ExportResult{}, err
		}
	}
	return result, tx.Commit()
}
