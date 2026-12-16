package cli

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/ledger"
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
