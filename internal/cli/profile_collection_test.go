package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

func TestRefreshIncidentPublishesRetainedDataAsIncomplete(t *testing.T) {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	observed := time.Date(2026, 11, 9, 10, 58, 44, 0, time.UTC)
	c := event.UsageEvent{Source: "cursor", Timestamp: observed, Miss: 100_000, Quality: event.QualityAuthoritative, Derivation: event.DeriveProviderAPI}
	k := event.UsageEvent{Source: "kimi", Timestamp: time.Date(2026, 11, 13, 2, 25, 51, 0, loc), Miss: 3_282_835, Quality: event.QualityAuthoritative}
	old, err := publicprofile.Build(publicprofile.Input{
		Events: []event.UsageEvent{c}, Now: time.Date(2026, 11, 12, 10, 30, 0, 0, loc), Loc: loc,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 16, 10, 32, 0, 0, loc)
	a, out, errb := testApp([]string{"profile", "refresh", "--quiet"})
	home := testhome.New(t.TempDir())
	a.Home, a.Now, a.Loc = home, func() time.Time { return now }, loc
	a.Creds = &memCreds{m: map[string]string{credstore.KeyDeviceToken: "test-device", credstore.KeyLogin: "test-user"}}
	c.Derivation = event.DeriveRetained
	a.Scan = func(adapter.Home) scan.Result {
		return scan.Result{Events: []event.UsageEvent{c, k}, Errors: []string{"cursor: OS_PERMISSION"}}
	}
	if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), true); err != nil {
		t.Fatal(err)
	}
	var uploaded publicprofile.Snapshot
	a.HTTPDo = func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPut {
			raw, _ := io.ReadAll(req.Body)
			if err := json.Unmarshal(raw, &uploaded); err != nil {
				t.Fatal(err)
			}
			return jsonRes(200, map[string]any{"ok": true, "readme": "materialized", "snapshot_id": uploaded.SnapshotID})
		}
		if uploaded.SnapshotID != "" {
			return verifiedResponse(uploaded, now)
		}
		return jsonRes(200, map[string]any{"snapshot": old})
	}
	if code := a.Run(); code != ExitOK {
		t.Fatalf("refresh %d: %s %s", code, out, errb)
	}
	if uploaded.AsOfDate != "2026-11-16" || uploaded.DataStatus != publicprofile.StatusPartial {
		t.Fatalf("published date=%s status=%s", uploaded.AsOfDate, uploaded.DataStatus)
	}
	for i, day := range uploaded.Activity.Dates {
		if day == "2026-11-14" || day == "2026-11-15" {
			if got := uploaded.Activity.Series[0].States[i]; got != publicprofile.CellUnknown {
				t.Fatalf("%s = %s, want unknown", day, got)
			}
		}
	}
	a.Args = []string{"profile", "refresh", "status"}
	out.Reset()
	if code := a.Run(); code != ExitFail || !strings.Contains(out.String(), "collection_healthy=no") || !strings.Contains(out.String(), "publication_verified=yes") {
		t.Fatalf("status %d: %s", code, out)
	}
}

func TestAuditedWindowCannotEraseObservedDay(t *testing.T) {
	lg, err := ledger.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	at := time.Date(2026, 11, 10, 0, 20, 0, 0, time.UTC)
	first := ledger.WindowAudit{From: "2026-11-09", To: "2026-11-09", Validation: "ok", Declared: 1, RawRows: 1, Deduped: 1, Days: 1, Miss: 10}
	ev := event.UsageEvent{Source: "cursor", Timestamp: at.Add(-time.Hour), Miss: 10, Quality: event.QualityAuthoritative, Derivation: event.DeriveProviderAPI}
	if err := lg.NoteAuditedWindow("cursor", first, at, []event.UsageEvent{ev}); err != nil {
		t.Fatal(err)
	}
	zero := ledger.WindowAudit{From: first.From, To: first.To, Validation: "ok"}
	if err := lg.NoteAuditedWindow("cursor", zero, at.Add(time.Hour), nil); !errors.Is(err, ledger.ErrObservationRegression) {
		t.Fatalf("replacement returned %v", err)
	}
	windows, err := lg.AuditedWindows("cursor", first.From)
	if err != nil || len(windows) != 1 || windows[0].Zero || !windows[0].ObservedAt.Equal(at) {
		t.Fatalf("coverage %+v: %v", windows, err)
	}
	events, _, err := lg.ChainedRetainedEvents("cursor")
	if err != nil || len(events) != 1 || events[0].Miss != 10 {
		t.Fatalf("retained %+v: %v", events, err)
	}
}

func TestSignedOutScheduledRefreshStillCollects(t *testing.T) {
	t.Setenv(profileRefreshChildEnv, "1")
	a, _, errb := testApp([]string{"profile", "refresh", "--quiet"})
	a.Home = testhome.New(t.TempDir())
	a.Creds = &memCreds{m: map[string]string{}}
	now := a.Now()
	a.Scan = func(adapter.Home) scan.Result {
		return scan.Result{Collection: &publicprofile.CollectionEvidence{Sources: []publicprofile.SourceCheck{{
			SourceCoverage: publicprofile.SourceCoverage{Source: "kimi", Status: publicprofile.SourceFresh},
			LastAttemptAt:  now, LastObservationAt: &now,
		}}}}
	}
	a.HTTPDo = func(*http.Request) (*http.Response, error) {
		t.Fatal("publication attempted without credentials")
		return nil, nil
	}
	if code := a.Run(); code != ExitOK {
		t.Fatalf("refresh %d: %s", code, errb)
	}
	st, err := publicprofile.LoadRefreshState(publicprofile.RefreshStatePath(a.Home))
	_, healthy := st.Collection.At(now)
	if err != nil || !healthy || st.Publication.Category != "AUTH" {
		t.Fatalf("state %+v err=%v", st, err)
	}
}

func TestUnattendedRefreshReportsAcceptedCursorCoverage(t *testing.T) {
	home := testhome.New(t.TempDir())
	if err := cursor.WriteConsent(cursor.ConsentPath(home)); err != nil {
		t.Fatal(err)
	}
	path, err := ledger.PathFor(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	lg, err := ledger.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	observed := time.Date(2026, 12, 7, 3, 41, 58, 0, time.UTC)
	nov := event.UsageEvent{
		Source: "cursor", RequestID: "nov23", Timestamp: time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC),
		Miss: 5, Quality: event.QualityAuthoritative, Derivation: event.DeriveProviderAPI,
	}
	if err := lg.NoteAuditedWindow("cursor", ledger.WindowAudit{
		From: "2026-11-01", To: "2026-11-30", Validation: "ok",
		Declared: 1, RawRows: 1, Deduped: 1, Days: 1, Miss: 5,
	}, observed, []event.UsageEvent{nov}); err != nil {
		t.Fatal(err)
	}
	day := event.UsageEvent{
		Source: "cursor", RequestID: "dec6", Timestamp: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
		Miss: 10, Quality: event.QualityAuthoritative, Derivation: event.DeriveProviderAPI,
	}
	openWindow := ledger.WindowAudit{
		From: "2026-12-01", To: "2026-12-07", Validation: "open",
		Declared: 1, RawRows: 1, Deduped: 1, Days: 1, Miss: 10,
	}
	if err := lg.NoteAuditedWindow("cursor", openWindow, observed, []event.UsageEvent{day}); err != nil {
		t.Fatal(err)
	}
	lower := openWindow
	lower.Miss = 0
	if err := lg.NoteAuditedWindow("cursor", lower, observed.Add(time.Minute), nil); !errors.Is(err, ledger.ErrObservationRegression) {
		t.Fatalf("lower window returned %v", err)
	}
	lg.Close()

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	a, out, errb := testApp([]string{"profile", "refresh", "--quiet"})
	a.Home = home
	a.Now = func() time.Time { return now }
	a.Scan = nil
	a.Creds = &memCreds{}
	if code := a.Run(); code != ExitOK {
		t.Fatalf("refresh %d: %s %s", code, out, errb)
	}
	a.Args = []string{"profile", "refresh", "doctor"}
	out.Reset()
	if code := a.Run(); code == ExitUsage {
		t.Fatalf("doctor usage: %s", errb)
	}
	text := out.String()
	for _, want := range []string{
		"source=cursor=AUTH_REQUIRED category=AUTH",
		"last_observed=2026-12-07T03:41:58Z",
		"coverage_through_utc=2026-12-06",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("doctor missing %q\n%s", want, text)
		}
	}
	var gaps []string
	for _, field := range strings.Fields(text) {
		if value, ok := strings.CutPrefix(field, "gap_utc="); ok {
			gaps = append(gaps, value)
		}
	}
	covered := func(day string) bool {
		for _, gap := range gaps {
			from, to, ok := strings.Cut(gap, "..")
			if ok && from <= day && day <= to {
				return true
			}
		}
		return false
	}
	if !covered("2026-10-01") || !covered("2026-10-23") {
		t.Fatalf("october gap missing: %v\n%s", gaps, text)
	}
	for _, day := range []string{"2026-11-23", "2026-12-03", "2026-12-06", "2026-12-07"} {
		if covered(day) {
			t.Fatalf("%s still reported as a gap: %v\n%s", day, gaps, text)
		}
	}
}

func TestPagesDoctorChecksThePublishedPreviewsAfterManifestMatch(t *testing.T) {
	a, _, _ := testApp(nil)
	digest := "sha256:" + strings.Repeat("a", 64)
	p := publicprofile.PublicationEvidence{PagesExpected: true, VerifiedSnapshotID: digest, VerifiedAsOfDate: "2026-11-16"}
	a.HTTPDo = func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, ".json") {
			return jsonRes(http.StatusOK, map[string]string{"snapshot_id": digest, "as_of_date": p.VerifiedAsOfDate})
		}
		id := digest
		if strings.HasSuffix(req.URL.Path, "-dark.svg") {
			id = "sha256:" + strings.Repeat("b", 64)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
			`<svg><desc>Coding-agent token usage through 2026-11-16.</desc><metadata id="wheretoken-snapshot-id">` + id + `</metadata></svg>`))}, nil
	}
	got, observed, asOf := a.pagesMirrorStatus(p)
	if got != "MISMATCH" || observed != digest || asOf != "2026-11-16" {
		t.Fatalf("pages = %s observed=%s as_of=%s", got, observed, asOf)
	}
}

func verifiedResponse(snap publicprofile.Snapshot, now time.Time) (*http.Response, error) {
	return jsonRes(200, map[string]any{"snapshot": snap, "wall": map[string]any{
		"verified_snapshot_id": snap.SnapshotID, "verified_as_of_date": snap.AsOfDate,
		"verified_total": snap.Periods.All.Totals.Total.Value, "verified_at": now.UTC().Format(time.RFC3339),
	}})
}

func TestOlderHostedCollectorCanAcceptNewLocalSources(t *testing.T) {
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	c := &publicprofile.CollectionEvidence{}
	for _, id := range []string{"cursor", "qoder", "grok"} {
		c.Sources = append(c.Sources, publicprofile.SourceCheck{SourceCoverage: publicprofile.SourceCoverage{Source: id, Status: publicprofile.SourceUnknown}, LastAttemptAt: now})
	}
	exported := snapshotSources(c, now)
	if len(exported) != 2 || exported[0].Source != "cursor" || exported[1].Source != "grok" || len(c.Sources) != 3 {
		t.Fatal("source_status compatibility or local evidence lost", exported)
	}
}
