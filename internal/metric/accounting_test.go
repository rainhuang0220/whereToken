package metric_test

import (
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/community"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/profile"
	"github.com/rainhuang0220/whereToken/internal/report"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestOneRequestOneCivilDay(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, loc)
	a := event.UsageEvent{Source: "claude", RequestID: "q", Miss: 100, Output: 1, Timestamp: at.Add(-time.Minute), Quality: event.QualityAuthoritative}
	b := a
	b.Output = 10
	b.Miss = 0
	b.Timestamp = at
	for _, rows := range [][]event.UsageEvent{{a, b}, {b, a}, {a, b, b}} {
		for i, want := range []int64{0, 110} {
			now := at.AddDate(0, 0, i-1)
			win, err := metric.ParseWindow(true, "", "", "", now, loc)
			if err != nil {
				t.Fatal(err)
			}
			api := scan.ApplyWindow(scan.Result{Events: rows, ScannedAt: now}, win, loc)
			cli, err := report.Build(rows, nil, nil, report.Filter{From: win.From, To: win.To}, now, loc)
			if err != nil {
				t.Fatal(err)
			}
			communityDay := community.BuildLocalAgg(rows, now, loc)
			if api.Summary.All.Total() != want || cli.Total != want || communityDay.TodayTokens != want {
				t.Errorf("day %d API=%d CLI=%d community=%d want %d", i, api.Summary.All.Total(), cli.Total, communityDay.TodayTokens, want)
			}
		}
		batch, err := syncagg.Build(syncagg.BuildInput{DeviceID: "fixture", UserHashKey: make([]byte, 32), Revision: 1, Loc: loc, Events: rows})
		if err != nil || len(batch.DailyModelUsage) != 1 {
			t.Fatalf("batch %v %v", batch, err)
		}
		r := batch.DailyModelUsage[0]
		if r.Date != "2026-11-02" || r.Miss != 100 || r.Output != 10 || r.Requests != 1 {
			t.Errorf("sync row %+v", r)
		}
	}
}

func TestRetainedAccountScope(t *testing.T) {
	if syncagg.ScopeOf(event.UsageEvent{Source: "cursor", Derivation: event.DeriveRetained}) != syncagg.ScopeAccountGlobal {
		t.Error("retained account moved to device scope")
	}
}
func TestProjectionPortraitParity(t *testing.T) {
	now := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	ev := []event.UsageEvent{{Source: "claude", Model: "fixture", Miss: 1000000, Quality: event.QualityAuthoritative, Timestamp: now}}
	full := profile.Evaluate(metric.AggregateAt(ev, nil, now, time.UTC), "test")
	fast := profile.Evaluate(metric.AggregateProjectionAt(ev, nil, now, time.UTC), "test")
	if full.Primary != fast.Primary || full.Detail != fast.Detail {
		t.Fatalf("full=%+v projection=%+v", full, fast)
	}
}
func TestPreviousCivilDay(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []string{"2026-03-08", "2026-11-01"} {
		w, err := metric.ParseWindow(false, "", day, day, time.Time{}, loc)
		if err != nil {
			t.Fatal(err)
		}
		if got := w.Previous().From; !got.Equal(w.From.AddDate(0, 0, -1)) {
			t.Errorf("previous %s = %s", day, got)
		}
		precise, err := metric.ParseWindow(false, "", day+"T00:00", day+"T04:00", time.Time{}, loc)
		if err != nil {
			t.Fatal(err)
		}
		if precise.To.Sub(precise.From) != precise.From.Sub(precise.Previous().From) {
			t.Error("explicit duration changed")
		}
	}
}

func TestIdentityDimensions(t *testing.T) {
	loc := time.FixedZone("utc+13", 13*3600)
	now := time.Date(2026, 4, 7, 11, 30, 0, 0, time.UTC)
	ev := []event.UsageEvent{{Source: "codex", SessionID: "same", RequestID: "x", Miss: 5, Timestamp: now}, {Source: "kimi", SessionID: "same", RequestID: "x", Miss: 5, Timestamp: now}}
	turns := []event.TurnEvent{{Source: "kimi", SessionID: "same", Timestamp: now}}
	s := metric.AggregateAt(ev, turns, now, loc)
	if len(s.DrillAll.Sessions) != 2 {
		t.Fatalf("sessions merged across sources: %+v", s.DrillAll.Sessions)
	}
	for _, r := range s.DrillAll.Sessions {
		if r.LastDate != "2026-04-08" || (r.UserTurns == 1) != (r.Source == "kimi") {
			t.Errorf("wrong session %+v", r)
		}
	}
	ev[1].Source = "codex"
	ev[1].SkipRequest = true
	if r := metric.Aggregate(ev, nil); r.All.Requests != 0 {
		t.Fatal("lost skip request")
	}
}
