package ledger

import (
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func TestDiagnoseDayDoesNotTreatAHoleAsZero(t *testing.T) {
	lg := openTest(t)
	ev := event.UsageEvent{
		Source: "grok", SessionID: "s", RequestID: "turn-utc-nov30",
		Model: "grok-4.7", Timestamp: time.Date(2026, 11, 30, 21, 47, 6, 0, time.UTC),
		Miss: 100, CacheRead: 50, Output: 7, Reasoning: 9,
		Quality: event.QualityAuthoritative, Derivation: event.DeriveRaw,
	}
	if err := lg.CommitUsage([]event.UsageEvent{ev}); err != nil {
		t.Fatal(err)
	}
	if err := lg.NoteWindowAudit("cursor", WindowAudit{
		From: "2026-11-01", To: "2026-11-23", Validation: "open",
		Declared: 1, RawRows: 1, Deduped: 1, Days: 23, Miss: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := lg.NoteWindowAudit("cursor", WindowAudit{
		From: "2026-12-01", To: "2026-12-02", Validation: "open",
		Declared: 1, RawRows: 1, Deduped: 1, Days: 2, Miss: 1,
	}); err != nil {
		t.Fatal(err)
	}
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	local := time.Date(2026, 11, 30, 0, 0, 0, 0, loc)
	facts, err := lg.DiagnoseSpan(local, local.AddDate(0, 0, 1))
	if err != nil || len(facts) != 0 {
		t.Fatalf("Beijing Nov 30 invented facts: %+v %v", facts, err)
	}
	day, err := lg.DiagnoseDay("2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	if len(day.Facts) != 1 || day.Facts[0].Tokens != 157 || day.Facts[0].Events != 1 {
		t.Fatalf("UTC day facts %+v", day.Facts)
	}
	if len(day.APIDays) != 0 {
		t.Fatalf("hole had an account row %+v", day.APIDays)
	}
	var roles []string
	for _, w := range day.Windows {
		roles = append(roles, w.Role+":"+w.From+".."+w.To)
	}
	if len(roles) != 2 || roles[0] != "previous:2026-11-01..2026-11-23" || roles[1] != "next:2026-12-01..2026-12-02" {
		t.Fatalf("windows %v", roles)
	}
	inside, err := lg.DiagnoseDay("2026-11-23")
	if err != nil || len(inside.Windows) == 0 || inside.Windows[0].Role != "overlap" || len(inside.APIDays) != 0 {
		t.Fatalf("open boundary %+v %v", inside, err)
	}
	summary, err := lg.CursorAuditSummary()
	if err != nil || summary.Windows != 2 || summary.From != "2026-11-01" || summary.To != "2026-12-02" || summary.Latest.From != "2026-12-01" {
		t.Fatalf("summary %+v %v", summary, err)
	}
	at := time.Date(2026, 12, 3, 8, 53, 59, 0, time.UTC)
	dayStart := time.Date(2026, 11, 30, 0, 10, 20, 0, time.UTC)
	events := []event.UsageEvent{
		{Source: "cursor", RequestID: "bot-a", Model: "grok-bot-automation", Timestamp: dayStart,
			Miss: 10, Quality: event.QualityAuthoritative, Derivation: event.DeriveProviderAPI,
			Provenance: "cursor_filtered_usage"},
		{Source: "cursor", RequestID: "ide-a", Model: "grok-4", Timestamp: dayStart.Add(time.Second),
			Miss: 4, Quality: event.QualityAuthoritative, Derivation: event.DeriveProviderAPI,
			Provenance: "cursor_filtered_usage_grokbot"},
	}
	if err := lg.NoteAuditedWindow("cursor", WindowAudit{
		From: "2026-11-30", To: "2026-11-30", Validation: "ok",
		Declared: 2, RawRows: 2, Deduped: 2, Days: 1, Miss: 14,
	}, at, events); err != nil {
		t.Fatal(err)
	}
	// An older payload with the same day must not be added again.
	if err := lg.NoteAuditedWindow("cursor", WindowAudit{
		From: "2026-11-30", To: "2026-11-30", Validation: "ok",
		Declared: 2, RawRows: 2, Deduped: 2, Days: 1, Miss: 14,
	}, at.Add(-time.Hour), events); err != nil {
		t.Fatal(err)
	}
	labeled, err := lg.DiagnoseDay("2026-11-30")
	if err != nil || len(labeled.APIDays) != 1 || labeled.APIDays[0].Tokens != 14 || labeled.APIDays[0].Events != 2 {
		t.Fatalf("chained day %+v %v", labeled.APIDays, err)
	}
	got := map[string]int64{}
	for _, split := range labeled.Splits {
		got[split.Kind+":"+split.Name] = split.Tokens
	}
	if got["product:cursor_filtered_usage"] != 10 || got["product:cursor_filtered_usage_grokbot"] != 4 ||
		got["model:grok-bot-automation"] != 10 || got["model:grok-4"] != 4 {
		t.Fatalf("labels %v", got)
	}
}

func TestDiagnoseDayUsesEffectiveChainAndAttribution(t *testing.T) {
	lg := openTest(t)
	at := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	if err := lg.SaveObservation("cursor", "api", "window", at, []event.UsageEvent{apiEvent(2, 20)}); err != nil {
		t.Fatal(err)
	}
	first := apiEvent(1, 10)
	first.Model = ""
	if err := lg.SaveObservation("cursor", "verified_snapshot", "retained", at.Add(time.Minute), []event.UsageEvent{first, apiEvent(3, 10)}); err != nil {
		t.Fatal(err)
	}
	absent, err := lg.DiagnoseDay("2026-01-02")
	if err != nil || len(absent.APIDays) != 0 || len(absent.Splits) != 0 {
		t.Errorf("superseded day still visible: %+v err=%v", absent, err)
	}
	detail := apiEvent(1, 7)
	detail.Model = "measured"
	detail.Provenance = "cursor_filtered_usage_grokbot"
	if _, err := lg.BackfillAttribution("cursor", []event.UsageEvent{detail}); err != nil {
		t.Fatal(err)
	}
	diag, err := lg.DiagnoseDay("2026-01-01")
	if err != nil || len(diag.APIDays) != 1 || diag.APIDays[0].Tokens != 10 {
		t.Fatalf("%+v %v", diag, err)
	}
	got := map[string]int64{}
	for _, split := range diag.Splits {
		got[split.Name] = split.Tokens
	}
	if got["measured"] != 7 || got["cursor_filtered_usage_grokbot"] != 7 || got["history_unallocated"] != 3 {
		t.Errorf("overlay lost: %v", got)
	}
}

func TestDiagnosisExcludesOmittedFacts(t *testing.T) {
	lg := openTest(t)
	a := event.UsageEvent{Source: "grok", SessionID: "s", RequestID: "a", Miss: 5, Timestamp: time.Date(2026, 1, 2, 1, 0, 0, 0, time.UTC)}
	b := a
	b.RequestID = "b"
	b.Timestamp = b.Timestamp.Add(time.Hour)
	if err := lg.CommitUsage([]event.UsageEvent{a, b}); err != nil {
		t.Fatal(err)
	}
	if err := lg.NoteComplete([]event.UsageEvent{a}); err != nil {
		t.Fatal(err)
	}
	diag, err := lg.DiagnoseDay("2026-01-02")
	if err != nil || len(diag.Facts) != 1 || diag.Facts[0].Tokens != 5 {
		t.Errorf("day=%+v err=%v", diag, err)
	}
	facts, err := lg.DiagnoseSpan(a.Timestamp, b.Timestamp.Add(time.Second))
	if err != nil || len(facts) != 1 || facts[0].Tokens != 5 {
		t.Errorf("span=%+v err=%v", facts, err)
	}
	if latest, err := lg.LatestGrokCLI(); err != nil || !latest.Equal(a.Timestamp) {
		t.Errorf("latest=%v err=%v", latest, err)
	}
}
