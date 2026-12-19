package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/ledger"
)

func (a *App) formatDayDiagnosis(home adapter.Home, day string) string {
	loc := a.Loc
	if loc == nil {
		loc = time.Local
	}
	local, err := time.ParseInLocation("2006-01-02", day, loc)
	if err != nil {
		return "date: invalid\n\n"
	}
	utcStart := local.UTC()
	utcEnd := local.AddDate(0, 0, 1).UTC()
	var b strings.Builder
	fmt.Fprintf(&b, "date: %s\n", day)
	fmt.Fprintf(&b, "zone: %s\n", loc.String())
	fmt.Fprintf(&b, "utc: %s .. %s\n", utcStart.Format(time.RFC3339), utcEnd.Add(-time.Second).Format(time.RFC3339))
	if browserEnabled(home) {
		code, stamp := readBrowserAttempt(home)
		fmt.Fprintf(&b, "cursor_browser_attempt: %s observed=%s\n", code, showTime(stamp))
	}
	path, err := ledger.PathFor(home)
	if err != nil {
		fmt.Fprintf(&b, "ledger: unavailable\n\n")
		return b.String()
	}
	lg, err := ledger.OpenReadOnly(path)
	if err != nil {
		fmt.Fprintf(&b, "ledger: unavailable\n\n")
		return b.String()
	}
	defer lg.Close()
	cursorSource, label := diagnosticCursorSource(lg)
	fmt.Fprintf(&b, "cursor_account: %s\n", label)
	if reason, err := lg.Meta(cursor.LastAttemptMeta); err == nil {
		switch reason {
		case "FOREGROUND_REQUIRED":
			fmt.Fprintln(&b, "cursor_last_fetch: FOREGROUND_REQUIRED (sealed session, stopped locally before network)")
		case "HTTP_AUTH_REJECTED", cursor.KindOSPermission, cursor.KindTokenRejected, cursor.KindAccountMismatch, cursor.KindUnboundHistory, "OK", "AUTH", "NETWORK", "RATE_LIMIT", "SCHEMA", "COVERAGE", "SOURCE_UNAVAILABLE":
			fmt.Fprintf(&b, "cursor_last_fetch: %s\n", reason)
		}
	}
	for _, key := range []string{cursor.PlanQuotaMeta, cursor.BotQuotaMeta} {
		value, err := lg.Meta(key)
		at, pct, ok := strings.Cut(value, " ")
		observed, errTime := time.Parse(time.RFC3339, at)
		used, errPct := strconv.ParseFloat(pct, 64)
		if cursorSource == "cursor" && err == nil && ok && errTime == nil && errPct == nil && used >= 0 && used <= 100 {
			fmt.Fprintf(&b, "latest_%s: %.2f%% observed=%s (outside daily token totals)\n", key, used, observed.Format(time.RFC3339))
		} else {
			fmt.Fprintf(&b, "latest_%s: unavailable\n", key)
		}
	}
	summary, err := lg.CursorAuditSummaryFor(cursorSource)
	if cursorSource == "" || err != nil {
		fmt.Fprintln(&b, "cursor_queried: unavailable")
	} else if summary.Windows == 0 {
		fmt.Fprintf(&b, "cursor_queried: none\n")
	} else {
		fmt.Fprintf(&b, "cursor_queried: %s..%s windows=%d\n", summary.From, summary.To, summary.Windows)
		fmt.Fprintf(&b, "cursor_latest: %s..%s validation=%s observed=%s\n", summary.Latest.From, summary.Latest.To, summary.Latest.Validation, summary.Latest.ObservedAt)
	}
	// Reconstruct the local day from timestamped details. UTC-only
	// snapshots have a synthetic noon timestamp and cannot prove a local day.
	if last, err := lg.Meta("cursor_browser_last_sync"); err == nil && cursorSource == "cursor" {
		if stamp, err := time.Parse(time.RFC3339, last); err == nil {
			fmt.Fprintf(&b, "cursor_browser_sync: %s (partial)\n", stamp.Format(time.RFC3339))
		}
	}
	if cursorSource != "" {
		if events, ok, err := lg.ChainedRetainedEvents(cursorSource); err == nil && ok {
			var n int
			var tokens, bot int64
			for _, e := range events {
				if e.Provenance != "history_unallocated" && !e.Timestamp.Before(utcStart) && e.Timestamp.Before(utcEnd) {
					n++
					total := e.Miss + e.CacheRead + e.CacheCreate + e.Output
					tokens += total
					if cursor.GrokBotModelLabel(e.Model) || strings.HasSuffix(e.Provenance, "_grokbot") {
						bot += total
					}
				}
			}
			if n > 0 {
				fmt.Fprintf(&b, "zone_account: source=cursor status=measured_details rows=%d tokens=%d\n", n, tokens)
				if bot > 0 {
					fmt.Fprintf(&b, "zone_subset: source=grok_bot tokens=%d (included in cursor)\n", bot)
				}
			}
		}
	}
	facts, err := lg.DiagnoseSpan(local, local.AddDate(0, 0, 1))
	if err != nil {
		fmt.Fprintf(&b, "local: unavailable\n")
	} else if len(facts) == 0 {
		fmt.Fprintf(&b, "local: no measured facts in this zone day tokens=unavailable\n")
	} else {
		for _, fact := range facts {
			fmt.Fprintf(&b, "local: source=%s status=measured events=%d tokens=%d\n", fact.Source, fact.Events, fact.Tokens)
		}
	}
	fmt.Fprintf(&b, "utc_note: each utc_day below is a full UTC date and can extend outside this zone day\n")
	first := utcStart.Format("2006-01-02")
	last := utcEnd.Add(-time.Second).Format("2006-01-02")
	for key := first; key <= last; {
		diag, err := lg.DiagnoseDayFor(key, cursorSource)
		if err != nil {
			fmt.Fprintf(&b, "utc_day: %s status: unavailable\n", key)
		} else {
			writeUTCDay(&b, diag)
		}
		next, err := time.Parse("2006-01-02", key)
		if err != nil {
			break
		}
		key = next.AddDate(0, 0, 1).Format("2006-01-02")
	}
	b.WriteByte('\n')
	return b.String()
}

func writeUTCDay(b *strings.Builder, diag ledger.DayDiagnosis) {
	fmt.Fprintf(b, "utc_day: %s\n", diag.Day)
	if len(diag.Facts) == 0 {
		fmt.Fprintf(b, "  local: no measured facts\n")
	}
	for _, fact := range diag.Facts {
		fmt.Fprintf(b, "  local: source=%s status=measured events=%d tokens=%d\n", fact.Source, fact.Events, fact.Tokens)
	}
	if len(diag.APIDays) == 0 {
		fmt.Fprintf(b, "  account: no measured day row\n")
	}
	for _, fact := range diag.APIDays {
		fmt.Fprintf(b, "  account: source=%s status=measured rows=%d tokens=%d\n", fact.Source, fact.Events, fact.Tokens)
	}
	for _, split := range diag.Splits {
		fmt.Fprintf(b, "  account_%s: %s events=%d tokens=%d\n", split.Kind, split.Name, split.Events, split.Tokens)
	}
	if len(diag.Splits) > 0 {
		fmt.Fprintf(b, "  account_note: product is the API product field and model is the request model. They describe the same cursor meters and are not added.\n")
	}
	for _, row := range diag.APIDays {
		if row.Source == "cursor" {
			for _, split := range diag.Splits {
				if strings.HasPrefix(split.Name, "cursor_dashboard_csv") {
					fmt.Fprintln(b, "  cursor_status: measured_partial (CSV)")
					return
				}
			}
		}
	}
	if diag.CursorUnavailable {
		fmt.Fprintln(b, "  cursor_status: unavailable")
		return
	}
	if len(diag.Windows) == 0 {
		fmt.Fprintf(b, "  cursor_window: none\n")
		fmt.Fprintf(b, "  cursor_status: not_queried\n")
		fmt.Fprintf(b, "  retry: no stored cursor window overlaps this day\n")
		return
	}
	overlap := false
	for _, w := range diag.Windows {
		fmt.Fprintf(b, "  cursor_window: role=%s %s..%s validation=%s observed=%s\n", w.Role, w.From, w.To, w.Validation, w.ObservedAt)
		if w.Role == "overlap" {
			overlap = true
		}
	}
	switch {
	case overlap && hasCursorDay(diag):
		fmt.Fprintf(b, "  cursor_status: measured\n")
	case overlap && cursorDayConfirmedZero(diag):
		fmt.Fprintf(b, "  cursor_status: confirmed_zero\n")
		fmt.Fprintf(b, "  cursor_note: stored window has no metered tokens for this day\n")
	case overlap:
		fmt.Fprintf(b, "  cursor_status: inside_window_without_day_row\n")
		fmt.Fprintf(b, "  retry: not a confirmed zero; the next authorized scan requests this day apart from any never-stored tail\n")
	default:
		fmt.Fprintf(b, "  cursor_status: gap\n")
		fmt.Fprintf(b, "  cursor_note: not a confirmed zero\n")
		fmt.Fprintf(b, "  retry: not a confirmed zero; the next authorized scan requests an uncovered tail and rotates older windows\n")
	}
}

// cursorDayConfirmedZero is a completed portion of a stored window with no
// metered day row. The last day of an open window is still partial.
func cursorDayConfirmedZero(diag ledger.DayDiagnosis) bool {
	if hasCursorDay(diag) {
		return false
	}
	saw := false
	for _, w := range diag.Windows {
		if w.Role != "overlap" {
			continue
		}
		if w.Validation != "ok" && w.Validation != "open" {
			return false
		}
		if w.Validation == "open" && diag.Day == w.To {
			return false
		}
		saw = true
	}
	return saw
}

func accountLabel(subject string) string {
	if subject == "" {
		return "unlinked"
	}
	return "linked"
}

// diagnosticCursorSource follows the same separation as collection after a
// declined link. An existing unbound chain cannot identify an account.
func diagnosticCursorSource(lg *ledger.Ledger) (string, string) {
	subject, err := lg.Meta(cursor.AccountSubjectMeta)
	if err != nil {
		return "", "unavailable"
	}
	decision, err := lg.Meta(cursor.HistoryDecisionMeta)
	if err != nil {
		return "", "unavailable"
	}
	if decision == cursor.HistoryDeclined {
		who, err := lg.Meta(cursor.HistoryDecisionSubjectMeta)
		if err != nil || who == "" || subject != "" {
			return "", "unavailable"
		}
		return cursor.AccountNamespace(who), "separate"
	}
	if confirmedCursorHistoryAccount(lg) {
		return "cursor", "linked"
	}
	if lg.BrowserOnly() {
		return "cursor", "browser_export"
	}
	if has, err := lg.HasObservation("cursor"); err != nil || has {
		return "", "unlinked"
	}
	// Historical audit-only rows can explain coverage but contain no usage.
	return "cursor", accountLabel(subject)
}

func hasCursorDay(diag ledger.DayDiagnosis) bool {
	for _, row := range diag.APIDays {
		if row.Source == "cursor" {
			return true
		}
	}
	return false
}
