package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

func TestDoctorDateExplainsAHoleWithoutAZero(t *testing.T) {
	dir := t.TempDir()
	lg := openCLILedger(t, dir)
	ev := event.UsageEvent{
		Source: "grok", SessionID: "s", RequestID: "turn-utc-nov30",
		Model: "grok-4.7", Timestamp: time.Date(2026, 11, 30, 21, 47, 6, 0, time.UTC),
		Miss: 100, CacheRead: 50, Output: 7, Reasoning: 9,
		Quality: event.QualityAuthoritative, Derivation: event.DeriveRaw,
	}
	if err := lg.CommitUsage([]event.UsageEvent{ev}); err != nil {
		t.Fatal(err)
	}
	if err := lg.NoteWindowAudit("cursor", ledger.WindowAudit{
		From: "2026-11-01", To: "2026-11-23", Validation: "open",
		Declared: 1, RawRows: 1, Deduped: 1, Days: 23, Miss: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := lg.NoteWindowAudit("cursor", ledger.WindowAudit{
		From: "2026-12-01", To: "2026-12-02", Validation: "open",
		Declared: 1, RawRows: 1, Deduped: 1, Days: 2, Miss: 1,
	}); err != nil {
		t.Fatal(err)
	}
	lg.Close()

	app, out, errb := testApp([]string{"--home", dir, "doctor", "--date", "2026-11-30"})
	app.Loc = time.FixedZone("Asia/Shanghai", 8*3600)
	app.Scan = func(adapter.Home) scan.Result { return scan.Result{} }
	if code := app.Run(); code != ExitOK {
		t.Fatalf("code=%d %s", code, errb.String())
	}
	s := out.String()
	for _, want := range []string{
		"date: 2026-11-30",
		"zone: Asia/Shanghai",
		"utc: 2026-11-29T16:00:00Z .. 2026-11-30T15:59:59Z",
		"cursor_account: unlinked",
		"local: no measured facts in this zone day",
		"utc_day: 2026-11-29",
		"utc_day: 2026-11-30",
		"source=grok status=measured events=1 tokens=157",
		"cursor_status: gap",
		"not a confirmed zero",
		"cursor_window: role=previous 2026-11-01..2026-11-23",
		"cursor_window: role=next 2026-12-01..2026-12-02",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q\n%s", want, s)
		}
	}
	if strings.Contains(s, "tokens=0") || strings.Contains(s, "0.00 M") || strings.Contains(s, "confirmed_zero") {
		t.Fatalf("hole printed as zero:\n%s", s)
	}
}

func TestDoctorDateNamesAConfirmedZeroAndKeepsAnOpenEndPartial(t *testing.T) {
	dir := t.TempDir()
	lg := openCLILedger(t, dir)
	if err := lg.NoteWindowAudit("cursor", ledger.WindowAudit{
		From: "2026-10-01", To: "2026-10-31", Validation: "ok",
		Declared: 1, RawRows: 1, Deduped: 1, Days: 1, Miss: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := lg.NoteWindowAudit("cursor", ledger.WindowAudit{
		From: "2026-11-01", To: "2026-11-23", Validation: "open",
		Declared: 1, RawRows: 1, Deduped: 1, Days: 1, Miss: 1,
	}); err != nil {
		t.Fatal(err)
	}
	lg.Close()
	app, out, errb := testApp([]string{"--home", dir, "doctor", "--date", "2026-10-15"})
	app.Loc = time.UTC
	app.Scan = func(adapter.Home) scan.Result { return scan.Result{} }
	if code := app.Run(); code != ExitOK {
		t.Fatalf("code=%d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "cursor_status: confirmed_zero") || strings.Contains(out.String(), "tokens=0") {
		t.Fatalf("closed empty day:\n%s", out.String())
	}
	app, out, errb = testApp([]string{"--home", dir, "doctor", "--date", "2026-11-23"})
	app.Loc = time.UTC
	app.Scan = func(adapter.Home) scan.Result { return scan.Result{} }
	if code := app.Run(); code != ExitOK {
		t.Fatalf("code=%d %s", code, errb.String())
	}
	s := out.String()
	if strings.Contains(s, "confirmed_zero") || !strings.Contains(s, "inside_window_without_day_row") {
		t.Fatalf("open end:\n%s", s)
	}
	app, out, errb = testApp([]string{"--home", dir, "doctor", "--date", "2026-11-22"})
	app.Loc = time.UTC
	app.Scan = func(adapter.Home) scan.Result { return scan.Result{} }
	if code := app.Run(); code != ExitOK {
		t.Fatalf("code=%d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "cursor_status: confirmed_zero") {
		t.Fatalf("closed portion of an open window:\n%s", out.String())
	}
}

func TestParseDoctorDate(t *testing.T) {
	f, err := Parse([]string{"doctor", "--date", "2026-11-30"})
	if err != nil || f.Command != CommandDoctor || f.Date != "2026-11-30" || f.From != "2026-11-30" || f.To != "2026-11-30" {
		t.Fatalf("%+v %v", f, err)
	}
	if _, err := Parse([]string{"doctor", "--date", "2026-11-31"}); err == nil {
		t.Fatal("invalid date accepted")
	}
	if _, err := Parse([]string{"doctor", "--date", "2026-11-30", "--from", "2026-11-01"}); err == nil {
		t.Fatal("date combined with from")
	}
	if _, err := Parse([]string{"2026-11-30", "--date", "2026-12-01"}); err == nil {
		t.Fatal("positional date combined with --date")
	}
}

func TestDoctorDateScopesDeclinedCursorHistory(t *testing.T) {
	dir := t.TempDir()
	lg := openCLILedger(t, dir)
	subject := "test-subject"
	stamp := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	for src, n := range map[string]int64{"cursor": 100, cursor.AccountNamespace(subject): 7, cursor.AccountNamespace("other"): 200} {
		e := event.UsageEvent{Source: "cursor", Timestamp: stamp, Miss: n, Model: "model", Provenance: "cursor_filtered_usage_grokbot", Derivation: event.DeriveProviderAPI}
		a := ledger.WindowAudit{From: "2026-01-02", To: "2026-01-02", Validation: "ok", Miss: n, Days: 1, RawRows: 1, Declared: 1, Deduped: 1}
		if err := lg.NoteAuditedWindow(src, a, stamp.Add(time.Hour), []event.UsageEvent{e}); err != nil {
			t.Fatal(err)
		}
	}
	if err := lg.CommitCursorLink(ledger.CursorLink{Subject: subject, Decision: cursor.HistoryDeclined, At: stamp.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	lg.Close()
	app, _, _ := testApp(nil)
	app.Loc = time.UTC
	got := app.formatDayDiagnosis(testhome.New(dir), "2026-01-02")
	for _, want := range []string{"zone_account: source=cursor status=measured_details rows=1 tokens=7", "account: source=cursor status=measured rows=1 tokens=7", "cursor_status: measured", "zone_subset: source=grok_bot tokens=7"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	for _, bad := range []string{"cursor#", subject, "tokens=100", "tokens=200"} {
		if strings.Contains(got, bad) {
			t.Errorf("unrelated account data: %s", got)
		}
	}
}

func TestDoctorDateOtherAccountCannotProveCursorUsage(t *testing.T) {
	var b strings.Builder
	writeUTCDay(&b, ledger.DayDiagnosis{Day: "2026-01-02", APIDays: []ledger.DayFacts{{Source: "trae", Events: 2, Tokens: 12}}, Windows: []ledger.DayWindow{{Role: "overlap", Validation: "open", To: "2026-01-02"}}})
	if strings.Contains(b.String(), "cursor_status: measured") || !strings.Contains(b.String(), "inside_window_without_day_row") {
		t.Fatal(b.String())
	}
}

func TestDoctorDateHeldCursorHistoryIsUnavailable(t *testing.T) {
	dir := t.TempDir()
	lg := openCLILedger(t, dir)
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	e := event.UsageEvent{Source: "cursor", Timestamp: at, Miss: 99, Model: "private", Derivation: event.DeriveProviderAPI}
	if err := lg.SaveObservation("cursor", "verified_snapshot", "retained", at, []event.UsageEvent{e}); err != nil {
		t.Fatal(err)
	}
	lg.Close()
	app, _, _ := testApp(nil)
	app.Loc = time.UTC
	got := app.formatDayDiagnosis(testhome.New(dir), "2026-01-02")
	if !strings.Contains(got, "cursor_status: unavailable") || strings.Contains(got, "tokens=99") || strings.Contains(got, "private") || strings.Contains(got, "not_queried") {
		t.Fatal(got)
	}
}
