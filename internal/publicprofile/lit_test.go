package publicprofile

import "testing"

func litSnap(dates ...string) Snapshot {
	states := make([]string, len(dates))
	values := make([]int64, len(dates))
	for i, date := range dates {
		if date == "" {
			states[i] = CellUnknown
			continue
		}
		states[i] = CellActive
		values[i] = 1
	}
	return Snapshot{Activity: Activity{
		Dates:  append([]string(nil), dates...),
		Series: []Series{{Dimension: "all", Metric: MetricTokens, States: states, Values: values}},
	}}
}

func TestEncodeLitDaysIgnoresUnknownAndSorts(t *testing.T) {
	s := litSnap("2026-12-02", "")
	s.Activity.Dates = []string{"2026-12-02", "2026-11-30"}
	s.Activity.Series[0].States = []string{CellActive, CellUnknown}
	s.Activity.Series[0].Values = []int64{5, 0}
	if got := EncodeLitDays(s); got != "v1:2026-12-02" {
		t.Fatalf("encoded %s", got)
	}
	again := EncodeLitDays(s)
	if again != EncodeLitDays(s) {
		t.Fatal("encoding is not stable")
	}
}

func TestNewlyLitRequiresAKnownBaseline(t *testing.T) {
	next := litSnap("2026-12-02")
	if NewlyLit("", next) {
		t.Fatal("unknown baseline lit a day")
	}
	if NewlyLit("v1:2026-12-02", next) {
		t.Fatal("already lit day published again")
	}
	if !NewlyLit("v1:2026-12-01", next) {
		t.Fatal("new day did not light")
	}
	if NewlyLit("v1:", litSnap()) == true {
		t.Fatal("empty candidate is not new activity")
	}
	dark := litSnap("2026-12-01")
	dark.Activity.Series[0].States[0] = CellUnknown
	dark.Activity.Series[0].Values[0] = 0
	if NewlyLit("v1:2026-12-01", dark) {
		t.Fatal("losing a lit day is not a publish")
	}
}

func TestLitDaysFromPreviewUsesTheVerifiedCells(t *testing.T) {
	svg := []byte(`<svg>
<rect class="day" x="1" y="1" fill="#4A84E3"/>
<rect class="day" x="1" y="2" fill="#D1D9E0"/>
<rect class="day" x="1" y="3" fill="url(#newsprint-ink-2)"/>
</svg>`)
	got, ok := LitDaysFromPreview(svg, "2026-12-02")
	if !ok || got != "v1:2026-11-30,2026-12-02" {
		t.Fatalf("preview baseline %q %v", got, ok)
	}
	if _, ok := LitDaysFromPreview(svg, "not-a-date"); ok {
		t.Fatal("bad date produced a baseline")
	}
	if _, ok := LitDaysFromPreview([]byte(`<svg></svg>`), "2026-12-02"); ok {
		t.Fatal("empty preview produced a baseline")
	}
}

func TestGitHubNoreplyUsesTheLinkedAccountOnly(t *testing.T) {
	email, ok := GitHubNoreply(195641118, "rainhuang0220")
	if !ok || email != "195641118+rainhuang0220@users.noreply.github.com" {
		t.Fatalf("noreply %q %v", email, ok)
	}
	if _, ok := GitHubNoreply(0, "rainhuang0220"); ok {
		t.Fatal("missing id produced an email")
	}
	if _, ok := GitHubNoreply(1, "not an email@host"); ok {
		t.Fatal("arbitrary address accepted")
	}
	if _, ok := GitHubNoreply(1, "wheretoken-profile[bot]"); ok {
		t.Fatal("bot login accepted as a user noreply")
	}
}
