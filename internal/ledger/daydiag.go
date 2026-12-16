package ledger

import (
	"database/sql"
	"errors"
	"sort"
	"time"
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

// DaySplit is one label on the newest Cursor payload for a day.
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
	Day     string
	Facts   []DayFacts
	APIDays []DayFacts
	Splits  []DaySplit
	Windows []DayWindow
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
		FROM facts WHERE derivation<>? AND ts >= ? AND ts < ? GROUP BY source ORDER BY source`, grokReplay, start.UTC().UnixNano(), end.UTC().UnixNano())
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
	out := DayDiagnosis{Day: day}
	start, err := time.Parse("2006-01-02", day)
	if err != nil {
		return out, err
	}
	from := start.UTC()
	to := from.AddDate(0, 0, 1)
	l.mu.Lock()
	defer l.mu.Unlock()
	rows, err := l.db.Query(`SELECT source, COUNT(*), COALESCE(SUM(miss+cache_read+cache_create+output), 0)
		FROM facts WHERE derivation<>? AND ts >= ? AND ts < ? GROUP BY source ORDER BY source`, grokReplay, from.UnixNano(), to.UnixNano())
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var f DayFacts
		if err := rows.Scan(&f.Source, &f.Events, &f.Tokens); err != nil {
			return out, err
		}
		out.Facts = append(out.Facts, f)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	api, err := l.db.Query(`SELECT d.source, COALESCE(SUM(d.miss+d.cache_read+d.cache_create+d.output), 0),
		(SELECT COUNT(*) FROM api_observation_details detail WHERE detail.source=d.source AND detail.payload_hash=d.payload_hash AND detail.day=d.day)
		FROM api_observation_days d
		JOIN api_observations o ON o.source=d.source AND o.payload_hash=d.payload_hash
		WHERE d.day=? AND o.rowid=(
			SELECT o2.rowid FROM api_observations o2
			JOIN api_observation_days d2 ON d2.source=o2.source AND d2.payload_hash=o2.payload_hash
			WHERE d2.source=d.source AND d2.day=d.day
			ORDER BY substr(o2.observed_at,1,19) DESC, substr(replace(substr(o2.observed_at,21),'Z','') || '000000000',1,9) DESC, o2.rowid DESC LIMIT 1)
		GROUP BY d.source ORDER BY d.source`, day)
	if err != nil {
		return out, err
	}
	defer api.Close()
	for api.Next() {
		var f DayFacts
		if err := api.Scan(&f.Source, &f.Tokens, &f.Events); err != nil {
			return out, err
		}
		out.APIDays = append(out.APIDays, f)
	}
	if err := api.Err(); err != nil {
		return out, err
	}
	splits, err := cursorDaySplitLocked(l, day)
	if err != nil {
		return out, err
	}
	out.Splits = splits
	if len(out.APIDays) == 1 && len(splits) > 0 {
		events := 0
		for _, split := range splits {
			if split.Kind == "model" {
				events += split.Events
			}
		}
		out.APIDays[0].Events = events
	}
	before, err := oneWindow(l, `SELECT window_from, window_to, validation, observed_at
		FROM api_window_audits WHERE source='cursor' AND window_to < ? ORDER BY window_to DESC LIMIT 1`, day)
	if err != nil {
		return out, err
	}
	if before.From != "" {
		before.Role = "previous"
		out.Windows = append(out.Windows, before)
	}
	overlap, err := l.db.Query(`SELECT window_from, window_to, validation, observed_at
		FROM api_window_audits WHERE source='cursor' AND window_from <= ? AND window_to >= ?
		ORDER BY window_from`, day, day)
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
		FROM api_window_audits WHERE source='cursor' AND window_from > ? ORDER BY window_from LIMIT 1`, day)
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
	var out CursorAuditSummary
	l.mu.Lock()
	defer l.mu.Unlock()
	err := l.db.QueryRow(`SELECT COALESCE(MIN(window_from), ''), COALESCE(MAX(window_to), ''), COUNT(*)
		FROM api_window_audits WHERE source='cursor'`).Scan(&out.From, &out.To, &out.Windows)
	if err != nil {
		return CursorAuditSummary{}, err
	}
	if out.Windows == 0 {
		return out, nil
	}
	err = l.db.QueryRow(`SELECT window_from, window_to, validation, observed_at
		FROM api_window_audits WHERE source='cursor'
		ORDER BY observed_at DESC, window_to DESC LIMIT 1`).Scan(&out.Latest.From, &out.Latest.To, &out.Latest.Validation, &out.Latest.ObservedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	return out, err
}

func cursorDaySplitLocked(l *Ledger, day string) ([]DaySplit, error) {
	var hash string
	err := l.db.QueryRow(`SELECT o.payload_hash FROM api_observations o
		JOIN api_observation_days d ON d.source=o.source AND d.payload_hash=o.payload_hash
		WHERE o.source='cursor' AND d.day=?
		ORDER BY substr(o.observed_at,1,19) DESC, substr(replace(substr(o.observed_at,21),'Z','') || '000000000',1,9) DESC, o.rowid DESC LIMIT 1`, day).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := l.db.Query(`SELECT provenance, model, COUNT(*),
		COALESCE(SUM(miss+cache_read+cache_create+output), 0)
		FROM api_observation_details
		WHERE source='cursor' AND payload_hash=? AND day=?
		GROUP BY provenance, model`, hash, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type sum struct {
		events int
		tokens int64
	}
	products := map[string]sum{}
	models := map[string]sum{}
	for rows.Next() {
		var provenance, model string
		var events int
		var tokens int64
		if err := rows.Scan(&provenance, &model, &events, &tokens); err != nil {
			return nil, err
		}
		if provenance == "" {
			provenance = "unlabeled"
		}
		if model == "" {
			model = "unlabeled"
		}
		products[provenance] = sum{products[provenance].events + events, products[provenance].tokens + tokens}
		models[model] = sum{models[model].events + events, models[model].tokens + tokens}
	}
	if err := rows.Err(); err != nil {
		return nil, err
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
	return out, nil
}

func oneWindow(l *Ledger, query, day string) (DayWindow, error) {
	var w DayWindow
	err := l.db.QueryRow(query, day).Scan(&w.From, &w.To, &w.Validation, &w.ObservedAt)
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
	err := l.db.QueryRow(`SELECT max(ts) FROM facts WHERE source='grok' AND derivation<>? AND (miss>0 OR cache_read>0 OR cache_create>0 OR output>0)`, grokReplay).Scan(&ts)
	if err != nil || !ts.Valid {
		return time.Time{}, err
	}
	return time.Unix(0, ts.Int64).UTC(), nil
}
