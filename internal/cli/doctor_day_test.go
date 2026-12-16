package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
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
