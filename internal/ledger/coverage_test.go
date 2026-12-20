package ledger

import (
	"errors"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func TestWindowRegressionKeepsDailyMaximaAcrossLegacyRevisions(t *testing.T) {
	l := openTest(t)
	// Reproduce a pre-guard ledger where a newer overlapping observation
	// lowered day 1. Neither that revision nor a gain on day 3 permits loss.
	_, err := l.db.Exec(`INSERT INTO api_observations
		(source,payload_hash,tokens,events,parser_version,observed_at,window_from,window_to,coverage,origin)
		VALUES
		('cursor','old',100,1,1,'2026-10-02T00:00:00Z','2026-10-01','2026-10-01','retained','verified_snapshot'),
		('cursor','new',60,1,1,'2026-10-03T00:00:00Z','2026-10-01','2026-10-01','window','api'),
		('cursor','hosted',40,1,1,'2026-10-04T00:00:00Z','2026-10-02','2026-10-02','retained','dashboard_csv');
		INSERT INTO api_observation_days(source,payload_hash,day,miss,cache_read,cache_create,output)
		VALUES ('cursor','old','2026-10-01',70,15,10,5),
		       ('cursor','new','2026-10-01',60,0,0,0),
		       ('cursor','hosted','2026-10-02',40,0,0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	rows := []event.UsageEvent{{Timestamp: at(1), Miss: 80}, {Timestamp: at(3), Miss: 500}}
	err = l.NoteAuditedWindow("cursor", WindowAudit{From: "2026-10-01", To: "2026-10-03", Validation: "ok", Miss: 580}, at(5), rows)
	var conflict *WindowRegression
	if !errors.Is(err, ErrObservationRegression) || !errors.As(err, &conflict) || err.Error() != ErrObservationRegression.Error() {
		t.Fatalf("regression error not safely classified: %v", err)
	}
	if conflict.AffectedDays != 2 || conflict.FirstUTC.Format(time.DateOnly) != "2026-10-01" || conflict.ProtectedTokens != 100 || conflict.ObservedTokens != 80 {
		t.Fatalf("daily regression: %+v", *conflict)
	}
	chain, ok, err := l.ChainedRetainedEvents("cursor")
	if err != nil || !ok || tokensOf(chain) != 100 {
		t.Fatalf("rejected window changed active chain: %d %v", tokensOf(chain), err)
	}
	if audits, err := l.AuditedWindows("cursor", ""); err != nil || len(audits) != 0 {
		t.Fatalf("rejection certified new coverage: %+v %v", audits, err)
	}
}

func TestAuditedCursorSnapshotCalendarRevision(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		protect      int64
	}{
		{"confirmed", "", 60},
		{"reverted", "UPDATE cursor_snapshot_revisions SET reverted_at='later'", 100},
		{"missing replacement", "DELETE FROM api_observations WHERE origin='dashboard_csv'", 100},
		{"wrong amount", "UPDATE cursor_snapshot_revisions SET before_tokens=90", 100},
		{"wrong replacement", "UPDATE cursor_snapshot_revisions SET after_tokens=50", 100},
		{"unrelated baseline", "UPDATE cursor_snapshot_revisions SET baseline_hash='other'", 100},
		{"other API evidence", "INSERT INTO api_observations SELECT source,'api',80,1,1,observed_at,window_from,window_to,'window','api' FROM api_observations WHERE origin='dashboard_csv'; INSERT INTO api_observation_days VALUES ('cursor','api','2026-10-01',80,0,0,0)", 80},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := openTest(t)
			_, err := l.db.Exec(`INSERT INTO api_observations
				(source,payload_hash,tokens,events,parser_version,observed_at,window_from,window_to,coverage,origin)
				VALUES
				('cursor','old',100,1,1,'2026-10-02T00:00:00Z','2026-10-01','2026-10-01','retained','verified_snapshot'),
				('cursor','csv',60,1,1,'2026-10-03T00:00:00Z','2026-10-01','2026-10-01','retained','dashboard_csv');
				INSERT INTO api_observation_days VALUES ('cursor','old','2026-10-01',100,0,0,0),('cursor','csv','2026-10-01',60,0,0,0);
				INSERT INTO cursor_snapshot_revisions VALUES ('2026-10-01','old','csv',100,60,'cursor-local-snapshot-to-utc-v2','Asia/Tokyo','2026-10-03T00:00:00Z','');` + tc.change)
			if err != nil {
				t.Fatal(err)
			}
			save := func(tokens int64) error {
				return l.NoteAuditedWindow("cursor", WindowAudit{From: "2026-10-01", To: "2026-10-01", Validation: "ok", Miss: tokens}, at(4), []event.UsageEvent{{Timestamp: at(1), Miss: tokens}})
			}
			var conflict *WindowRegression
			if err := save(tc.protect - 1); !errors.As(err, &conflict) || conflict.ProtectedTokens != tc.protect {
				t.Fatalf("lost protection: %v %+v", err, conflict)
			}
			if err := save(tc.protect); err != nil {
				t.Fatal(err)
			}
		})
	}
}
