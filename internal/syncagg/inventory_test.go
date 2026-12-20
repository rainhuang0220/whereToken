package syncagg

import (
	"strings"
	"testing"
)

func TestDayHashComparesSourceAndCountersOnly(t *testing.T) {
	a := DailyModel{Date: "2026-11-01", Tool: "codex", SourceScope: ScopeDeviceLocal, SourceKeyHash: strings.Repeat("b", 64), Vendor: "v", Model: "a", Miss: 5, CacheRead: 8, CacheCreate: 2, Output: 1, Requests: 1, UserTurns: 1, Revision: 7}
	b := a
	b.Model = "b"
	want := DayHash([]DailyModel{a, b})
	if !ValidReviewID(want) || !ValidReviewID(EmptyVersion) || want == EmptyVersion {
		t.Fatal("missing day or empty-source digest")
	}
	b.Revision++
	b.Derivation = "retained"
	b.Quality = "unavailable"
	input := []DailyModel{b, a, {Model: "quiet"}}
	if DayHash(input) != want || input[0] != b || input[1] != a {
		t.Fatal("order, zero placeholder or annotations affected comparison")
	}
	for i, change := range []func(*DailyModel){
		func(r *DailyModel) { r.Tool = "grok" },
		func(r *DailyModel) { r.Date = "2026-11-02" },
		func(r *DailyModel) { r.SourceKeyHash = strings.Repeat("c", 64) },
		func(r *DailyModel) { r.SourceScope = ScopeAccountGlobal },
		func(r *DailyModel) { r.Vendor = "w" },
		func(r *DailyModel) { r.Model = "c" },
		func(r *DailyModel) { r.Miss++ },
		func(r *DailyModel) { r.CacheRead++ },
		func(r *DailyModel) { r.CacheCreate++ },
		func(r *DailyModel) { r.Output++ },
		func(r *DailyModel) { r.Requests++ },
		func(r *DailyModel) { r.UserTurns++ },
		func(r *DailyModel) { r.Miss--; r.Output++ },
	} {
		next := a
		change(&next)
		if DayHash([]DailyModel{next, b}) == want {
			t.Fatalf("change %d ignored", i)
		}
	}
}

func TestBuildDoesNotReuseAnotherPairingsHash(t *testing.T) {
	in := testBuildInput(t)
	first, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	in.UserHashKey = testKey(t, 4)
	in.DeviceID = "different-device"
	in.AccountStableID["cursor"] = "different-account"
	second, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range second.DailyModelUsage {
		want, err := hashFor(in, r.Tool, r.SourceScope)
		if err != nil || r.SourceKeyHash != want || r.SourceKeyHash == first.DailyModelUsage[i].SourceKeyHash {
			t.Fatal("wrong hash after re-pairing")
		}
	}
	for _, s := range second.Sources {
		if want, err := hashFor(in, s.Tool, s.SourceScope); err != nil || s.SourceKeyHash != want {
			t.Fatal("wrong source metadata hash")
		}
	}
}
