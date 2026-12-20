package ledger

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
)

func linkedCursor(t *testing.T, stamp time.Time) *Ledger {
	t.Helper()
	l := openTest(t)
	a := apiEvent(15, 40)
	a.Timestamp = stamp
	if err := l.SaveObservation("cursor", "api", "complete", at(13), []event.UsageEvent{a}); err != nil {
		t.Fatal(err)
	}
	if err := l.CommitCursorLink(CursorLink{Subject: "owner", Decision: "confirmed", At: at(14)}); err != nil {
		t.Fatal(err)
	}
	return l
}
func prefixEvent(day int, loc *time.Location) event.UsageEvent {
	return event.UsageEvent{Source: "cursor", Vendor: "example", Model: "model-a", Timestamp: time.Date(2026, 1, day, 12, 0, 0, 0, loc), Miss: 5, CacheRead: 7, CacheCreate: 11, Output: 13, SkipRequest: true, Derivation: event.DeriveRetained, Quality: event.QualityDegraded}
}

func TestCursorPrefixPreservesModelDaysWithoutRequests(t *testing.T) {
	loc := time.FixedZone("East", 8*3600)
	l := linkedCursor(t, apiEvent(15, 40).Timestamp)
	oldBase, _ := l.Meta(cursorBaselineKey)
	oldDigest, _ := l.Digest()
	a, b, c := prefixEvent(9, loc), prefixEvent(9, loc), prefixEvent(12, loc)
	b.Model = "model-b"
	b.Miss = 6
	c.Vendor, c.Model = "", ""
	rows := []event.UsageEvent{c, b, a}
	if err := l.RestoreCursorPrefix("owner", rows, at(16)); err != nil {
		t.Fatal(err)
	}
	got, ok, err := l.ChainedRetainedEvents("cursor")
	if err != nil || !ok || len(got) != 4 || tokensOf(got) != 149 || len(metric.CanonicalEvents(got)) != 4 {
		t.Fatalf("retained %v %+v", err, got)
	}
	for i, want := range []event.UsageEvent{a, b, c} {
		e := got[i]
		if e.Vendor != want.Vendor || e.Model != want.Model || !e.Timestamp.Equal(want.Timestamp) || e.Miss != want.Miss || e.CacheRead != 7 || e.CacheCreate != 11 || e.Output != 13 || e.RequestID != "" || !e.SkipRequest || e.Derivation != event.DeriveRetained || e.Quality != event.QualityDegraded || e.Provenance != "hosted_history" {
			t.Fatalf("row %d: %+v", i, e)
		}
	}
	if err := l.RestoreCursorPrefix("owner", rows, at(17)); err == nil {
		t.Fatal("accepted replay")
	}
	if base, _ := l.Meta(cursorBaselineKey); oldBase != base {
		t.Fatal("replaced account confirmation")
	}
	if digest, _ := l.Digest(); oldDigest != digest {
		t.Fatal("added local facts")
	}
	if coverage, err := l.AuditedWindows("cursor", ""); err != nil || len(coverage) != 0 {
		t.Fatal(coverage, err)
	}
	if ranges, err := l.CoveredRanges("cursor"); err != nil || len(ranges) != 0 {
		t.Fatal(ranges, err)
	}
	summary, err := l.CursorHistorySummary()
	if err != nil || summary.Tokens != 149 || summary.Days != 3 {
		t.Fatal(summary, err)
	}
	var n int
	if err := l.db.QueryRow("SELECT COUNT(*) FROM api_observation_details WHERE provenance='hosted_history' AND request_hash=''").Scan(&n); err != nil || n != 3 {
		t.Fatal(n, err)
	}
}

func TestCursorPrefixRejectsAmbiguousOrUnsafeData(t *testing.T) {
	l := linkedCursor(t, apiEvent(15, 40).Timestamp)
	a := prefixEvent(9, time.UTC)
	for i, change := range []func(*event.UsageEvent){
		func(e *event.UsageEvent) { e.Source = "other" },
		func(e *event.UsageEvent) { e.RequestID = "fake" },
		func(e *event.UsageEvent) { e.Derivation = event.DeriveProviderAPI },
		func(e *event.UsageEvent) { e.SkipRequest = false },
		func(e *event.UsageEvent) { e.SessionID = "other" },
		func(e *event.UsageEvent) { e.Reasoning = 1 },
		func(e *event.UsageEvent) { e.Model = "private/model" },
		func(e *event.UsageEvent) { e.Vendor = "v\n" },
		func(e *event.UsageEvent) { e.Timestamp = e.Timestamp.Add(time.Minute) },
		func(e *event.UsageEvent) { e.Timestamp = prefixEvent(15, time.UTC).Timestamp },
		func(e *event.UsageEvent) { e.Timestamp = prefixEvent(16, time.UTC).Timestamp },
		func(e *event.UsageEvent) { e.Timestamp = prefixEvent(10, time.FixedZone("other", 8*3600)).Timestamp },
		func(e *event.UsageEvent) { e.Miss = -1 },
		func(e *event.UsageEvent) { e.Miss = math.MaxInt64 },
		func(e *event.UsageEvent) { e.Miss = math.MaxInt64 - 60 },
		func(e *event.UsageEvent) { e.Miss = math.MaxInt64 - 100 },
		func(e *event.UsageEvent) { e.Miss, e.CacheRead, e.CacheCreate, e.Output = 0, 0, 0, 0 },
		func(e *event.UsageEvent) { e.Model = "MODEL-A"; e.Timestamp = a.Timestamp },
	} {
		b := prefixEvent(10, time.UTC)
		change(&b)
		if err := l.RestoreCursorPrefix("owner", []event.UsageEvent{a, b}, at(16)); err == nil {
			t.Fatalf("accepted invalid batch %d", i)
		}
	}
	for _, subject := range []string{"", "someone-else"} {
		if err := l.RestoreCursorPrefix(subject, []event.UsageEvent{a}, at(16)); err == nil {
			t.Fatal("wrong account")
		}
	}
	if err := l.RestoreCursorPrefix("owner", nil, at(16)); err == nil {
		t.Fatal("empty batch")
	}
	if err := l.SetMeta(cursorDecisionSubjectKey, "other"); err != nil {
		t.Fatal(err)
	}
	if err := l.RestoreCursorPrefix("owner", []event.UsageEvent{a}, at(16)); err == nil {
		t.Fatal("mixed confirmation")
	}
	if err := l.SetMeta(cursorDecisionSubjectKey, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := l.SetMeta(cursorDecisionKey, "declined"); err != nil {
		t.Fatal(err)
	}
	if err := l.RestoreCursorPrefix("owner", []event.UsageEvent{a}, at(16)); err == nil {
		t.Fatal("declined account")
	}
	if summary, err := l.CursorHistorySummary(); err != nil || summary.Tokens != 40 {
		t.Fatal(summary, err)
	}
}

func TestCursorPrefixProtectsBothCalendars(t *testing.T) {
	loc := time.FixedZone("West", -8*3600)
	local := prefixEvent(14, loc)
	first := time.Date(2026, 1, 15, 2, 0, 0, 0, time.UTC)
	l := linkedCursor(t, first)
	if err := l.RestoreCursorPrefix("owner", []event.UsageEvent{local}, at(16)); err == nil {
		t.Fatal("different UTC day, same local day")
	}
	loc = time.FixedZone("Plus14", 14*3600)
	early := prefixEvent(16, loc)
	if err := l.RestoreCursorPrefix("owner", []event.UsageEvent{early}, at(16)); err == nil {
		t.Fatal("different local day, same UTC day")
	}
	if err := l.NoteAuditedWindow("cursor", WindowAudit{From: "2026-01-11", To: "2026-01-12", Validation: "ok"}, at(15), nil); err != nil {
		t.Fatal(err)
	}
	if err := l.RestoreCursorPrefix("owner", []event.UsageEvent{prefixEvent(11, time.UTC)}, at(16)); err == nil {
		t.Fatal("overwrote audited empty day")
	}
	a := prefixEvent(9, loc)
	if err := l.RestoreCursorPrefix("owner", []event.UsageEvent{a}, at(16)); err != nil {
		t.Fatal(err)
	}
	var regression *WindowRegression
	if err := l.NoteAuditedWindow("cursor", WindowAudit{From: "2026-01-08", To: "2026-01-08", Validation: "ok"}, at(17), nil); !errors.As(err, &regression) || regression.ProtectedTokens != 36 {
		t.Fatal("lost hosted day", err)
	}
	if err := l.NoteCoveredWindow("cursor", "2026-01-08", "2026-01-08", nil); !errors.Is(err, ErrObservationRegression) {
		t.Fatal("empty unaudited window", err)
	}
	row := apiEvent(9, 50)
	if err := l.NoteAPI([]event.UsageEvent{row}); !errors.Is(err, ErrObservationRegression) {
		t.Fatal("same local day counted twice", err)
	}
	row.Timestamp = time.Date(2026, 1, 9, 10, 0, 0, 0, time.UTC)
	if err := l.NoteAPI([]event.UsageEvent{row}); err != nil {
		t.Fatal("new local day rejected", err)
	}
	if got, ok, err := l.ChainedRetainedEvents("cursor"); err != nil || !ok || tokensOf(got) != 126 {
		t.Fatal(got, err)
	}
}

func TestCursorPrefixPreflightAndAtomicity(t *testing.T) {
	l := linkedCursor(t, apiEvent(15, 40).Timestamp)
	rows := []event.UsageEvent{prefixEvent(8, time.UTC), prefixEvent(9, time.UTC)}
	ro, err := OpenReadOnly(l.path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if err := ro.ValidateCursorPrefix("owner", rows, at(16)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.db.Exec(`CREATE TRIGGER fail_second BEFORE INSERT ON api_observation_days
 WHEN NEW.day='2026-01-09' BEGIN SELECT RAISE(ABORT,'test'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := l.RestoreCursorPrefix("owner", rows, at(16)); err == nil {
		t.Fatal("expected transaction failure")
	}
	if s, err := ro.CursorHistorySummary(); err != nil || s.Days != 1 || s.Tokens != 40 {
		t.Fatal("partial prefix", s, err)
	}
	if _, err := l.db.Exec("DROP TRIGGER fail_second"); err != nil {
		t.Fatal(err)
	}
	if err := l.RestoreCursorPrefix("owner", rows, at(16)); err != nil {
		t.Fatal(err)
	}
	if err := ro.ValidateCursorPrefix("owner", rows, at(16)); err == nil {
		t.Fatal("accepted stale plan")
	}
	if got, ok, err := ro.ChainedRetainedEvents("cursor"); err != nil || !ok || tokensOf(got) != 112 {
		t.Fatal(got, err)
	}
	if _, err := l.db.Exec("UPDATE api_observation_details SET model='altered' WHERE provenance='hosted_history'"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ro.ChainedRetainedEvents("cursor"); !errors.Is(err, errCursorPrefix) {
		t.Fatal("corrupt details accepted", err)
	}
}
