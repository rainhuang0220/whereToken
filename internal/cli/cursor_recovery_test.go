package cli

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

func TestCursorWatchRetriesWithoutLosingConsentBoundary(t *testing.T) {
	var waits []time.Duration
	attempt := 0
	code := watchCursor(context.Background(), func() bool { return attempt < 5 }, func() error {
		attempt++
		if attempt == 3 {
			return nil
		}
		return errors.New("offline")
	}, func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil })
	if code != ExitOK || !reflect.DeepEqual(waits, []time.Duration{time.Minute, 2 * time.Minute, time.Hour, time.Minute, 2 * time.Minute}) {
		t.Fatal(waits)
	}
}

func TestCursorDueSurvivesRestartAndIgnoresOldAudits(t *testing.T) {
	home := testhome.New(t.TempDir())
	path, _ := ledger.PathFor(home)
	lg, err := ledger.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	if err := lg.NoteAuditedWindow("cursor", ledger.WindowAudit{From: "2026-12-06", To: "2026-12-07", Validation: "open"}, now, nil); err != nil {
		t.Fatal(err)
	}
	if !cursorDue(lg, now) {
		t.Fatal("a fresh historical reread hid missing days")
	}
	if err := lg.SetMeta(attemptKey, now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	lg.Close()
	lg, err = ledger.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	if cursorDue(lg, now.Add(time.Minute)) || !cursorDue(lg, now.Add(20*time.Minute)) {
		t.Fatal("retry cooldown")
	}
	if err := lg.NoteAuditedWindow("cursor", ledger.WindowAudit{From: "2026-12-16", To: "2026-12-16", Validation: "open"}, now, nil); err != nil {
		t.Fatal(err)
	}
	if cursorDue(lg, now.Add(45*time.Minute)) || !cursorDue(lg, now.Add(2*time.Hour)) {
		t.Fatal("audit freshness")
	}
	a := App{LookupEnv: func(string) string { return "" }, StdinInteractive: func() bool { return true }}
	if a.foregroundCursorAllowed(home, Flags{}) {
		t.Fatal("no consent")
	}
	if err := cursor.WriteConsent(cursor.ConsentPath(home)); err != nil {
		t.Fatal(err)
	}
	if !a.foregroundCursorAllowed(home, Flags{}) || a.foregroundCursorAllowed(home, Flags{Offline: true}) {
		t.Fatal("consent/offline")
	}
	a.StdinInteractive = func() bool { return false }
	if a.foregroundCursorAllowed(home, Flags{}) {
		t.Fatal("unattended")
	}
}

func TestCursorCollectDistinguishesWindowRejectionFromFetchFailure(t *testing.T) {
	a, out, stderr := testApp([]string{"cursor", "collect"})
	a.Home = testhome.New(t.TempDir())
	a.StdinInteractive = func() bool { return true }
	if err := cursor.WriteConsent(cursor.ConsentPath(a.Home)); err != nil {
		t.Fatal(err)
	}
	now := a.Now().UTC()
	day := now.AddDate(0, 0, -2)
	a.Scan = func(adapter.Home) scan.Result {
		return scan.Result{
			Errors: []string{"private provider text"},
			Collection: &publicprofile.CollectionEvidence{Sources: []publicprofile.SourceCheck{{
				SourceCoverage: publicprofile.SourceCoverage{Source: "cursor", Status: publicprofile.SourceUnavailable},
				LastAttemptAt:  now, LastObservationAt: &now, Category: "RECONCILIATION",
			}}},
			CursorWindows: []scan.CursorWindowResult{
				{From: "2026-08-16", To: "2026-08-16"},
				{From: "2026-08-11", To: "2026-08-15", Category: "RECONCILIATION", RetainedTokens: 60, Regression: &ledger.WindowRegression{FirstUTC: day, AffectedDays: 2, ProtectedTokens: 100, ObservedTokens: 80}},
				{From: "2026-08-10", To: "2026-08-10", Category: "RECONCILIATION", Regression: &ledger.WindowRegression{FirstUTC: now.AddDate(0, 0, -6), AffectedDays: 1, ProtectedTokens: 40}},
			},
		}
	}
	if code := a.Run(); code != ExitFail || strings.Contains(out.String()+stderr.String(), "private provider text") {
		t.Fatalf("code=%d out=%s stderr=%s", code, out, stderr)
	}
	for _, want := range []string{
		"status=SOURCE_UNAVAILABLE category=RECONCILIATION",
		"window=accepted utc=2026-08-16..2026-08-16",
		"window=rejected utc=2026-08-11..2026-08-15 category=RECONCILIATION affected_days=2 first_utc=2026-08-14 protected_max_tokens=100 retained_tokens=60 observed_tokens=80",
		"retained_tokens=unavailable observed_tokens=unavailable",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, out)
		}
	}
}
