package ledger

import (
	"database/sql"
	"errors"
	"sort"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

// DayFacts is measured local usage inside a half-open time span.
// Tokens is the sum of input, cache, and output. Reasoning is not included.
type DayFacts struct {
	Source string
	Events int
	Tokens int64
}

// DayWindow is one stored account-API window that explains a date.
type DayWindow struct {
	From, To   string
	Validation string
	ObservedAt string
	Role       string
}

// DaySplit is one label on the effective Cursor payload for a day.
// Kind is "product" for the account API product field, or "model" for the
// request model. The two kinds describe the same meters and are not added.
type DaySplit struct {
	Kind   string
	Name   string
	Events int
	Tokens int64
}

// DayDiagnosis is the evidence for one UTC calendar day. A missing row is
// not a zero measurement.
type DayDiagnosis struct {
	Day               string
	Facts             []DayFacts
	APIDays           []DayFacts
	Splits            []DaySplit
	Windows           []DayWindow
	CursorUnavailable bool
}

// CursorAuditSummary is the stored account-API range. It does not fill a
// hole with zero.
type CursorAuditSummary struct {
	From, To string
	Windows  int
	Latest   DayWindow
}

// DiagnoseSpan reads local facts in [start, end). It does not invent a zero
// when the span has no rows.
func (l *Ledger) DiagnoseSpan(start, end time.Time) ([]DayFacts, error) {
	if !end.After(start) {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	rows, err := l.db.Query(`SELECT source, COUNT(*), COALESCE(SUM(miss+cache_read+cache_create+output), 0)
		FROM facts WHERE id NOT IN (SELECT id FROM omissions) AND derivation NOT IN (?,?) AND ts >= ? AND ts < ? GROUP BY source ORDER BY source`, grokReplay, event.CodexReplay, start.UTC().UnixNano(), end.UTC().UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DayFacts
	for rows.Next() {
		var f DayFacts
		if err := rows.Scan(&f.Source, &f.Events, &f.Tokens); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// DiagnoseDay reads facts and Cursor account windows for one UTC day.
// It does not scan providers and does not treat a hole as zero.
func (l *Ledger) DiagnoseDay(day string) (DayDiagnosis, error) {
	return l.DiagnoseDayFor(day, "cursor")
}

// DiagnoseDayFor selects one Cursor history. A blank source suppresses
// unattributed Cursor history. Private namespace keys never become labels.
func (l *Ledger) DiagnoseDayFor(day, cursorSource string) (DayDiagnosis, error) {
	out := DayDiagnosis{Day: day, CursorUnavailable: cursorSource == ""}
	start, err := time.Parse("2006-01-02", day)
	if err != nil {
		return out, err
	}
	out.Facts, err = l.DiagnoseSpan(start, start.AddDate(0, 0, 1))
	if err != nil {
		return out, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	api, err := l.db.Query(`SELECT DISTINCT source FROM api_observation_days
 WHERE day=? AND (source=? OR (source!='cursor' AND source NOT GLOB 'cursor#*')) ORDER BY source`, day, cursorSource)
	if err != nil {
		return out, err
	}
	defer api.Close()
	var sources []string
	for api.Next() {
		var source string
		if err := api.Scan(&source); err != nil {
			return out, err
		}
		sources = append(sources, source)
	}
	if err := api.Err(); err != nil {
		return out, err
	}
	for _, source := range sources {
		obs, err := l.observationsAsc(source, "")
		if err != nil {
			return out, err
		}
		d, ok := chainDayMap(obs)[day]
		if !ok {
			continue
		}
		selected := map[string]dayComp{day: d}
		if err := l.hydrateDayMap(source, selected); err != nil {
			return out, err
		}
		d = selected[day]
		if !sameComponents(d, detailTotals(d.Details)) {
			d.Details = nil
		}
		label := source
		if source == cursorSource {
			label = "cursor"
			out.Splits = cursorDaySplits(d.Details)
		}
		out.APIDays = append(out.APIDays, DayFacts{Source: label, Tokens: d.Miss + d.CacheRead + d.CacheCreate + d.Output, Events: len(d.Details)})
	}
	if cursorSource == "" {
		return out, nil
	}
	before, err := oneWindow(l, `SELECT window_from, window_to, validation, observed_at
		FROM api_window_audits WHERE source=? AND window_to < ? ORDER BY window_to DESC LIMIT 1`, cursorSource, day)
	if err != nil {
		return out, err
	}
	if before.From != "" {
		before.Role = "previous"
		out.Windows = append(out.Windows, before)
	}
	overlap, err := l.db.Query(`SELECT window_from, window_to, validation, observed_at
		FROM api_window_audits WHERE source=? AND window_from <= ? AND window_to >= ?
		ORDER BY window_from`, cursorSource, day, day)
	if err != nil {
		return out, err
	}
	defer overlap.Close()
	for overlap.Next() {
		var w DayWindow
		if err := overlap.Scan(&w.From, &w.To, &w.Validation, &w.ObservedAt); err != nil {
			return out, err
		}
		w.Role = "overlap"
		out.Windows = append(out.Windows, w)
	}
	if err := overlap.Err(); err != nil {
		return out, err
	}
	next, err := oneWindow(l, `SELECT window_from, window_to, validation, observed_at
		FROM api_window_audits WHERE source=? AND window_from > ? ORDER BY window_from LIMIT 1`, cursorSource, day)
	if err != nil {
		return out, err
	}
	if next.From != "" {
		next.Role = "next"
		out.Windows = append(out.Windows, next)
	}
	return out, nil
}

// CursorAuditSummary reads the stored cursor windows. A missing table row
// leaves the range empty.
func (l *Ledger) CursorAuditSummary() (CursorAuditSummary, error) {
	return l.CursorAuditSummaryFor("cursor")
}

// CursorAuditSummaryFor reads only the selected account's stored windows.
func (l *Ledger) CursorAuditSummaryFor(source string) (CursorAuditSummary, error) {
	var out CursorAuditSummary
	if source == "" {
		return out, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	err := l.db.QueryRow(`SELECT COALESCE(MIN(window_from), ''), COALESCE(MAX(window_to), ''), COUNT(*)
		FROM api_window_audits WHERE source=?`, source).Scan(&out.From, &out.To, &out.Windows)
	if err != nil {
		return CursorAuditSummary{}, err
	}
	if out.Windows == 0 {
		return out, nil
	}
	err = l.db.QueryRow(`SELECT window_from, window_to, validation, observed_at
		FROM api_window_audits WHERE source=?
		ORDER BY substr(observed_at,1,19) DESC, substr(replace(substr(observed_at,21),'Z','') || '000000000',1,9) DESC, window_to DESC LIMIT 1`, source).Scan(&out.Latest.From, &out.Latest.To, &out.Latest.Validation, &out.Latest.ObservedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	return out, err
}

func cursorDaySplits(details []observationDetail) []DaySplit {
	type sum struct {
		events int
		tokens int64
	}
	products := map[string]sum{}
	models := map[string]sum{}
	for _, d := range details {
		provenance, model := d.Provenance, d.Model
		tokens := d.Miss + d.CacheRead + d.CacheCreate + d.Output
		if provenance == "" {
			provenance = "unlabeled"
		}
		if model == "" {
			model = "unlabeled"
		}
		products[provenance] = sum{products[provenance].events + 1, products[provenance].tokens + tokens}
		models[model] = sum{models[model].events + 1, models[model].tokens + tokens}
	}
	names := make([]string, 0, len(products))
	for name := range products {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []DaySplit
	for _, name := range names {
		out = append(out, DaySplit{Kind: "product", Name: name, Events: products[name].events, Tokens: products[name].tokens})
	}
	names = names[:0]
	for name := range models {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out = append(out, DaySplit{Kind: "model", Name: name, Events: models[name].events, Tokens: models[name].tokens})
	}
	return out
}

func oneWindow(l *Ledger, query, source, day string) (DayWindow, error) {
	var w DayWindow
	err := l.db.QueryRow(query, source, day).Scan(&w.From, &w.To, &w.Validation, &w.ObservedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DayWindow{}, nil
	}
	return w, err
}

// LatestGrokCLI excludes resume copies corrected out of local usage.
func (l *Ledger) LatestGrokCLI() (time.Time, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var ts sql.NullInt64
	err := l.db.QueryRow(`SELECT max(ts) FROM facts WHERE source='grok' AND id NOT IN (SELECT id FROM omissions) AND derivation<>? AND (miss>0 OR cache_read>0 OR cache_create>0 OR output>0)`, grokReplay).Scan(&ts)
	if err != nil || !ts.Valid {
		return time.Time{}, err
	}
	return time.Unix(0, ts.Int64).UTC(), nil
}
