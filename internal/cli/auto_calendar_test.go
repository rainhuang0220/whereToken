package cli

import (
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestPrivateCalendarRequiresEqualOffsetsAcrossHistory(t *testing.T) {
	load := func(name string) *time.Location {
		l, e := time.LoadLocation(name)
		if e != nil {
			t.Fatal(e)
		}
		return l
	}
	first := []syncagg.DailyModel{{Date: "2026-01-01"}, {Date: "2026-07-31"}}
	if !sameReportingCalendar(load("Asia/Shanghai"), load("Asia/Hong_Kong"), first) {
		t.Fatal("rejected equivalent days")
	}
	// Matching current offsets and the two endpoints cannot hide historical DST.
	past := []syncagg.DailyModel{{Date: "1988-01-01"}, {Date: "2026-01-01"}}
	if sameReportingCalendar(load("Asia/Shanghai"), load("Asia/Hong_Kong"), past) {
		t.Fatal("missed a historical transition")
	}
	if !sameReportingCalendar(load("US/Eastern"), load("America/New_York"), first) {
		t.Fatal("equivalent DST rules")
	}
	if sameReportingCalendar(time.UTC, time.FixedZone("other", 3600), first) {
		t.Fatal("accepted offset change")
	}
}
