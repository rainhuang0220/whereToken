package ledger

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func applyMixedFixture(t *testing.T, l *Ledger, session string) []event.UsageEvent {
	t.Helper()
	rows := make([]event.UsageEvent, 3)
	for i, n := range []int64{100, 20, 20} {
		rows[i] = event.UsageEvent{Source: "codex", SessionID: session, RequestID: []string{"1", "2", "3"}[i], Miss: n, Timestamp: time.Unix(int64(100+i), 0), Quality: event.QualityAuthoritative, Derivation: event.DeriveDerived}
	}
	if err := l.CommitUsage(rows); err != nil {
		t.Fatal(err)
	}
	for i := range rows {
		rows[i].Codex = &event.CodexProof{Format: event.CodexFormat, First: i == 0, Standalone: i == 1, Total: event.CodexCounts{InputTokens: []int64{100, 0, 120}[i]}, Delta: event.CodexCounts{InputTokens: rows[i].Miss}}
	}
	rows[2].Miss = 0
	rows[2].SkipRequest = true
	rows[2].Derivation = event.CodexReplay
	rows[2].Codex.Mixed = 1
	if err := l.ReconcileCodex(rows, true); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestMixedCorrectionUndoIsScopedDurableAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.db")
	l, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	applyMixedFixture(t, l, "private-session-a")
	rows := applyMixedFixture(t, l, "private-session-b")
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	list, err := ro.MixedCorrections()
	ro.Close()
	if err != nil || len(list) != 2 || list[0].ID == list[1].ID {
		t.Fatal(list, err)
	}
	for _, r := range list {
		if !r.Active || !regexp.MustCompile("^[a-f0-9]{64}$").MatchString(r.ID) || !r.At.Equal(time.Unix(102, 0)) || r.Before != 20 || r.After != 0 {
			t.Fatal(r)
		}
	}
	id := list[0].ID
	for _, bad := range []string{"", strings.ToUpper(id), strings.Repeat("0", 64), "private-session-b"} {
		if ok, err := l.UndoMixedCorrection(bad); ok || !errors.Is(err, ErrCorrectionRejected) {
			t.Fatal(ok, err)
		}
	}
	for _, fault := range []string{"ABORT,'blocked'", "IGNORE"} {
		if _, err := l.db.Exec(`CREATE TRIGGER fail_undo BEFORE UPDATE ON facts BEGIN SELECT RAISE(` + fault + `); END`); err != nil {
			t.Fatal(err)
		}
		if ok, err := l.UndoMixedCorrection(id); ok || err == nil {
			t.Fatal(ok, err)
		}
		if _, err := l.db.Exec("DROP TRIGGER fail_undo"); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []bool{true, false} {
		if ok, err := l.UndoMixedCorrection(id); ok != want || err != nil {
			t.Fatal(ok, err)
		}
	}
	if err := l.ReconcileCodex(rows, true); err != nil || rows[2].Miss != 20 || rows[2].SkipRequest {
		t.Fatal(rows[2], err)
	}
	list, err = l.MixedCorrections()
	if err != nil || len(list) != 2 || list[0].Active || !list[1].Active || list[0].ID != id {
		t.Fatal(list, err)
	}
	if st, err := l.Status(); err != nil || st.Revisions != 3 || st.Tokens != 260 {
		t.Fatal(st, err)
	}
	if _, drop, ok, err := l.CorrectionPermit(); err != nil || !ok || drop != 20 {
		t.Fatal(drop, ok, err)
	}
}

func TestMixedCorrectionRejectsStaleOrChangedHistory(t *testing.T) {
	for _, mode := range []string{"changed previous", "changed current", "later correction and revert"} {
		t.Run(mode, func(t *testing.T) {
			l, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			rows := applyMixedFixture(t, l, "private")
			list, err := l.MixedCorrections()
			if err != nil || len(list) != 1 {
				t.Fatal(list, err)
			}
			switch mode {
			case "changed previous":
				_, err = l.db.Exec("UPDATE revisions SET prev_miss=200")
			case "changed current":
				_, err = l.db.Exec("UPDATE facts SET miss=18,parser_version=5 WHERE request_key='3'")
			default:
				e := rows[2]
				e.SkipRequest = false
				e.Derivation = event.DeriveDerived
				e.Miss = 1
				if ok, err := l.Correct(e, "other", 5); !ok || err != nil {
					t.Fatal(ok, err)
				}
				id, _ := Key(e)
				if ok, err := l.Revert(id, "other"); !ok || err != nil {
					t.Fatal(ok, err)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := l.UndoMixedCorrection(list[0].ID); ok || err != nil && !errors.Is(err, ErrCorrectionRejected) {
				t.Fatal(ok, err)
			}
			if refreshed, err := l.MixedCorrections(); err == nil && len(refreshed) > 0 && refreshed[0].Active {
				t.Fatal("stale entry still active")
			}
		})
	}
}
