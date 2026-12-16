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
	return l.importCursorExport(events, now, apply, false, false)
}

// BrowserOnly identifies an explicit initial import on an empty installation.
// It never invents a provider account ID or binds pre-existing usage.
func (l *Ledger) BrowserOnly() bool {
	mode, err := l.Meta("cursor_browser_initial")
	if err != nil || mode != "yes" {
		return false
	}
	subject, err := l.Meta(cursorSubjectKey)
	return err == nil && subject == ""
}
func (l *Ledger) ImportBrowserExport(events []event.UsageEvent, now time.Time, clicked bool) (ExportResult, error) {
	return l.importCursorExport(events, now, true, clicked, true)
}
func (l *Ledger) importCursorExport(events []event.UsageEvent, now time.Time, apply, clicked, fromBrowser bool) (ExportResult, error) {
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
	initial, isolated := false, false
	if !linked {
		var browser, empty bool
		if err := tx.QueryRow(`SELECT
 EXISTS(SELECT 1 FROM meta WHERE key='cursor_browser_initial' AND value='yes'),
 NOT EXISTS(SELECT 1 FROM api_observations WHERE source='cursor')`).Scan(&browser, &empty); err != nil {
			return result, err
		}
		var unbound bool
		if err := tx.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM meta WHERE key IN ('cursor_account_subject','cursor_history_decision','cursor_history_decision_subject','cursor_history_account_hint') AND value<>'')`).Scan(&unbound); err != nil {
			return result, err
		}
		initial = clicked && unbound && empty && !browser
		isolated = browser && unbound && !empty
		linked = initial || isolated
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
	if !initial && result.Matched < 3 {
		// A brand new, isolated browser ledger may contain only one or two
		// readings. Only a single snapshot reproducing *every* old reading
		// can replace that provisional view. Never splice fragmentary
		// histories, use this for manual imports, or claim an API account.
		if !fromBrowser || !isolated || result.Matched == 0 {
			return ExportResult{}, ErrExportMismatch
		}
		var recorded int
		var foreign bool
		if err := tx.QueryRow(`SELECT
            (SELECT count(DISTINCT ts) FROM api_observation_details WHERE source='cursor'),
            EXISTS(SELECT 1 FROM api_observations WHERE source='cursor' AND origin!='dashboard_csv')`).Scan(&recorded, &foreign); err != nil {
			return ExportResult{}, err
		}
		if foreign || recorded != result.Matched {
			return ExportResult{}, ErrExportMismatch
		}
	}
	result.Through = days[len(days)-1].Day
	result.Days = len(pending)
	if !apply || len(pending) == 0 {
		return result, nil
	}
	if initial {
		if err := putMetaTx(tx, "cursor_browser_initial", "yes"); err != nil {
			return ExportResult{}, err
		}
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

// BrowserOverlapDay is a fetch hint only. Multiple revisions of the same
// reading must never satisfy the three-distinct-timestamps rule.
func (l *Ledger) BrowserOverlapDay() (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var nanos sql.NullInt64
	err := l.db.QueryRow(`SELECT min(ts) FROM (
   SELECT DISTINCT ts FROM api_observation_details
   WHERE source='cursor' AND ts>0 ORDER BY ts DESC LIMIT 3
 )`).Scan(&nanos)
	if err != nil || !nanos.Valid {
		return "", err
	}
	return time.Unix(0, nanos.Int64).UTC().Format(time.DateOnly), nil
}
