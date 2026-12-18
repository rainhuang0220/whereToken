package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

func TestProfileRefreshWatchRunsOwnedChildWithDeadline(t *testing.T) {
	home := testhome.New(t.TempDir())
	if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), true); err != nil {
		t.Fatal(err)
	}
	app, _, _ := testApp([]string{"profile", "refresh", "watch"})
	app.Home = home
	app.UserHome = func() (string, error) { return t.TempDir(), nil }
	app.Executable = func() (string, error) { return "/fixture/wheretoken", nil }
	app.Reexec = func([]string) {}
	app.Creds = &memCreds{m: map[string]string{credstore.KeyDeviceToken: "wtd_1.fixture", credstore.KeyLogin: "fixture"}}
	scans, children := 0, 0
	stop := func() {
		if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), false); err != nil {
			t.Fatal(err)
		}
	}
	app.Scan = func(adapter.Home) scan.Result { scans++; stop(); return scan.Result{} }
	app.HTTPDo = func(*http.Request) (*http.Response, error) { return jsonRes(404, nil) }
	app.RunRefreshChild = func(ctx context.Context, program string, args []string) error {
		children++
		if program != "/fixture/wheretoken" {
			t.Fatalf("program=%q", program)
		}
		if strings.Join(args, " ") != "profile refresh --quiet" {
			t.Fatalf("child must be a one-shot: %v", args)
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 5*time.Minute {
			t.Fatalf("missing five-minute total bound: %v %v", deadline, ok)
		}
		stop()
		return nil
	}
	// An immediate switch change must be observed without waiting for the next
	// calendar slot; the old in-process loop uses this interval in isolated tests.
	old := profileRefreshInterval
	profileRefreshInterval = time.Millisecond
	defer func() { profileRefreshInterval = old }()
	if code := app.Run(); code != ExitOK {
		t.Fatalf("code=%d", code)
	}
	if scans != 0 || children != 1 {
		t.Fatalf("watch scanned in-process: scans=%d children=%d", scans, children)
	}
}

func TestProfileRefreshWatchRetriesBusyHourlyWithoutScanningWhileIdle(t *testing.T) {
	old := profileRefreshInterval
	profileRefreshInterval = time.Millisecond
	defer func() { profileRefreshInterval = old }()
	home := testhome.New(t.TempDir())
	now := time.Date(2026, 11, 9, 10, 30, 0, 0, time.UTC)
	if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), true); err != nil {
		t.Fatal(err)
	}
	app, _, _ := testApp([]string{"profile", "refresh", "watch"})
	app.Home = home
	app.UserHome = func() (string, error) { return t.TempDir(), nil }
	app.Executable = func() (string, error) { return "/fixture/wheretoken", nil }
	app.Now = func() time.Time { return now }
	app.Loc = time.UTC
	app.Reexec = func([]string) {}
	attempts := 0
	var waits []time.Duration
	app.RunRefreshChild = func(context.Context, string, []string) error {
		attempts++
		if attempts > 3 {
			t.Fatal("more than three attempts in one slot")
		}
		return publicprofile.SaveRefreshState(publicprofile.RefreshStatePath(home), publicprofile.RefreshState{
			Phase: publicprofile.PhaseSkipped, Code: publicprofile.CodeBusy, CheckedAt: now,
		})
	}
	app.Sleep = func(d time.Duration) {
		waits = append(waits, d)
		if len(waits) > 130 {
			t.Fatal("retry loop did not stop")
		}
		if attempts == 3 {
			if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), false); err != nil {
				t.Fatal(err)
			}
			return
		}
		now = now.Add(d)
	}
	if code := app.Run(); code != ExitOK {
		t.Fatalf("code=%d", code)
	}
	if attempts != 3 {
		t.Fatalf("attempts=%d", attempts)
	}
	// The watch wakes briefly to check its timer but must never start another
	// costly scan before one hour has elapsed after a retriable failure.
	if len(waits) < 120 || len(waits) > 122 {
		t.Fatalf("expected two hours of idle one-minute clock checks, got %d", len(waits))
	}
	for _, d := range waits {
		if d <= 0 || d > time.Minute {
			t.Fatalf("idle wake=%s; no source scan should run between hourly retries", d)
		}
	}
}

func TestProfileRefreshHourDeadlineSurvivesWatchRestart(t *testing.T) {
	home := testhome.New(t.TempDir())
	now := time.Date(2026, 11, 9, 17, 0, 0, 0, time.UTC)
	attempts := 0
	for run := 0; run < 6; run++ {
		if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), true); err != nil {
			t.Fatal(err)
		}
		app, _, _ := testApp([]string{"profile", "refresh", "watch"})
		app.Home = home
		app.UserHome = func() (string, error) { return t.TempDir(), nil }
		app.Executable = func() (string, error) { return "/fixture/wheretoken", nil }
		app.Now = func() time.Time { return now }
		app.Loc = time.UTC
		app.Reexec = func([]string) {}
		app.RunRefreshChild = func(context.Context, string, []string) error {
			attempts++
			return publicprofile.SaveRefreshState(publicprofile.RefreshStatePath(home), publicprofile.RefreshState{
				Phase: publicprofile.PhaseFailed, Code: publicprofile.CodeWillRetry, CheckedAt: now,
			})
		}
		app.Sleep = func(d time.Duration) {
			if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), false); err != nil {
				t.Fatal(err)
			}
			if d <= 2*time.Minute {
				now = now.Add(d)
			}
		}
		if code := app.Run(); code != ExitOK {
			t.Fatalf("run=%d code=%d", run, code)
		}
	}
	if attempts != 1 {
		t.Fatalf("a restart retried before the one-hour deadline: attempts=%d", attempts)
	}
}

func TestProfileRefreshSecondWatchDoesNotSpendAttemptBudget(t *testing.T) {
	home := testhome.New(t.TempDir())
	if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), true); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(filepath.Dir(publicprofile.RefreshConfigPath(home)), "profile-refresh-watch.lock")
	release, ok, err := proclock.TryLock(lock)
	if err != nil || !ok {
		t.Fatalf("fixture lock=%v err=%v", ok, err)
	}
	defer release()
	app, _, _ := testApp([]string{"profile", "refresh", "watch"})
	app.Home = home
	app.UserHome = func() (string, error) { return t.TempDir(), nil }
	app.RunRefreshChild = func(context.Context, string, []string) error { t.Fatal("second watch started a child"); return nil }
	if code := app.Run(); code != ExitOK {
		t.Fatalf("code=%d", code)
	}
	if _, err := os.Stat(profileRefreshSchedulePath(home)); !os.IsNotExist(err) {
		t.Fatalf("second watch spent schedule budget: %v", err)
	}
}

func TestProfileRefreshIdleWatchCapsClockChecksWithoutScanning(t *testing.T) {
	for _, tc := range []struct {
		name    string
		now     time.Time
		checked time.Time
		want    time.Duration
	}{
		{"long sleep", time.Date(2026, 11, 9, 10, 31, 0, 0, time.UTC), time.Date(2026, 11, 9, 10, 30, 0, 0, time.UTC), time.Minute},
		{"near slot", time.Date(2026, 11, 9, 10, 29, 30, 0, time.UTC), time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := testhome.New(t.TempDir())
			if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), true); err != nil {
				t.Fatal(err)
			}
			if err := publicprofile.SaveRefreshState(publicprofile.RefreshStatePath(home), publicprofile.RefreshState{Phase: publicprofile.PhaseSkipped, Code: publicprofile.CodeSkippedDelta, CheckedAt: tc.checked}); err != nil {
				t.Fatal(err)
			}
			app, _, _ := testApp([]string{"profile", "refresh", "watch"})
			app.Home = home
			app.Now = func() time.Time { return tc.now }
			app.Loc = time.UTC
			app.UserHome = func() (string, error) { return t.TempDir(), nil }
			app.RunRefreshChild = func(context.Context, string, []string) error { t.Fatal("idle watch started a source scan"); return nil }
			waits := 0
			app.Sleep = func(d time.Duration) {
				waits++
				if d != tc.want {
					t.Fatalf("clock check wait=%s want=%s", d, tc.want)
				}
				if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), false); err != nil {
					t.Fatal(err)
				}
			}
			if code := app.Run(); code != ExitOK || waits != 1 {
				t.Fatalf("code=%d waits=%d", code, waits)
			}
		})
	}
}

func TestScheduledRefreshCancellationLeavesSlotRetryable(t *testing.T) {
	home := testhome.New(t.TempDir())
	now := time.Date(2026, 11, 9, 10, 30, 0, 0, time.UTC)
	app, _, _ := testApp(nil)
	app.Home = home
	app.Now = func() time.Time { return now }
	app.Loc = time.UTC
	app.Executable = func() (string, error) { return "/fixture/wheretoken", nil }
	app.RunRefreshChild = func(ctx context.Context, _ string, _ []string) error { return ctx.Err() }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	st := profileRefreshSchedule{Slot: now}
	if err := app.attemptScheduledProfileRefresh(ctx, Flags{}, home, st); err != nil {
		t.Fatal(err)
	}
	now = now.Add(34 * time.Second)
	got, next, err := app.refreshSchedule(home, now)
	if err != nil || got.Done || got.Attempts != 1 || !next.Equal(time.Date(2026, 11, 9, 11, 30, 0, 0, time.UTC)) {
		t.Fatalf("cancelled scan lost its one-hour retry deadline: state=%+v next=%s err=%v", got, next, err)
	}
}

func TestProfileRefreshExhaustedSlotProbesBeforeNextSlot(t *testing.T) {
	home := testhome.New(t.TempDir())
	now := time.Date(2026, 11, 16, 10, 30, 0, 0, time.UTC)
	app := failingScheduleApp(t, home, &now)
	for attempt := 0; attempt < 3; attempt++ {
		st, next, err := app.refreshSchedule(home, now)
		if err != nil {
			t.Fatal(err)
		}
		now = next
		if err := app.attemptScheduledProfileRefresh(context.Background(), Flags{}, home, st); err != nil {
			t.Fatal(err)
		}
	}
	// A new process starts later in the same slot, after Wi-Fi recovery.
	now = time.Date(2026, 11, 16, 13, 31, 0, 0, time.UTC)
	restarted := failingScheduleApp(t, home, &now)
	st, next, err := restarted.refreshSchedule(home, now)
	if err != nil || next.After(now) {
		t.Fatalf("outage probe delayed until the next slot: next=%s err=%v", next, err)
	}
	restarted.RunRefreshChild = func(context.Context, string, []string) error {
		return publicprofile.SaveRefreshState(publicprofile.RefreshStatePath(home), publicprofile.RefreshState{
			Phase: publicprofile.PhaseSkipped, Code: publicprofile.CodeSkippedDelta, CheckedAt: now,
		})
	}
	if err := restarted.attemptScheduledProfileRefresh(context.Background(), Flags{}, home, st); err != nil {
		t.Fatal(err)
	}
	_, next, err = restarted.refreshSchedule(home, now)
	if want := time.Date(2026, 11, 16, 17, 0, 0, 0, time.UTC); err != nil || !next.Equal(want) {
		t.Fatalf("successful retry did not return to calendar cadence: next=%s want=%s err=%v", next, want, err)
	}
}

func TestProfileRefreshCrossingSlotHonorsLastRetryDelay(t *testing.T) {
	home := testhome.New(t.TempDir())
	now := time.Date(2026, 11, 16, 10, 29, 50, 0, time.UTC)
	app := failingScheduleApp(t, home, &now)
	st, _, err := app.refreshSchedule(home, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.attemptScheduledProfileRefresh(context.Background(), Flags{}, home, st); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Second)
	restarted := failingScheduleApp(t, home, &now)
	_, next, err := restarted.refreshSchedule(home, now)
	if err != nil || next.Sub(now) != 59*time.Minute+50*time.Second {
		t.Fatalf("crossing 10:30 did not honor retry delay: next=%s now=%s err=%v", next, now, err)
	}
}

func TestProfileRefreshChildWithoutNewResultDoesNotCompleteSlot(t *testing.T) {
	home := testhome.New(t.TempDir())
	now := time.Date(2026, 11, 16, 10, 30, 0, 0, time.UTC)
	if err := publicprofile.SaveRefreshState(publicprofile.RefreshStatePath(home), publicprofile.RefreshState{
		Phase: publicprofile.PhasePublished, Code: publicprofile.CodeVerified, CheckedAt: now.Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	app := failingScheduleApp(t, home, &now)
	app.RunRefreshChild = func(context.Context, string, []string) error { return nil }
	st, _, err := app.refreshSchedule(home, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.attemptScheduledProfileRefresh(context.Background(), Flags{}, home, st); err != nil {
		t.Fatal(err)
	}
	st, next, err := app.refreshSchedule(home, now)
	if err != nil || st.Done || !next.Equal(now.Add(time.Hour)) {
		t.Fatalf("stale VERIFIED completed slot: state=%+v next=%s err=%v", st, next, err)
	}
}

func failingScheduleApp(t *testing.T, home adapter.Home, now *time.Time) *App {
	t.Helper()
	app, _, _ := testApp(nil)
	app.Home = home
	app.Now = func() time.Time { return *now }
	app.Loc = time.UTC
	app.Executable = func() (string, error) { return "/fixture/wheretoken", nil }
	app.RunRefreshChild = func(context.Context, string, []string) error {
		return publicprofile.SaveRefreshState(publicprofile.RefreshStatePath(home), publicprofile.RefreshState{
			Phase: publicprofile.PhaseFailed, Code: publicprofile.CodeWillRetry, CheckedAt: *now,
		})
	}
	return app
}

func TestProfileRefreshSleepCatchesUpOnceAndKeepsOutageBackoff(t *testing.T) {
	home := testhome.New(t.TempDir())
	now := time.Date(2026, 11, 13, 17, 0, 0, 0, time.UTC)
	app := failingScheduleApp(t, home, &now)
	for attempt := 0; attempt < 3; attempt++ {
		st, next, err := app.refreshSchedule(home, now)
		if err != nil {
			t.Fatal(err)
		}
		now = next
		if err := app.attemptScheduledProfileRefresh(context.Background(), Flags{}, home, st); err != nil {
			t.Fatal(err)
		}
	}
	now = time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	restarted := failingScheduleApp(t, home, &now)
	st, next, err := restarted.refreshSchedule(home, now)
	if err != nil || next.After(now) || st.Attempts != 0 {
		t.Fatalf("missed slots did not coalesce: next=%s state=%+v err=%v", next, st, err)
	}
	if err := restarted.attemptScheduledProfileRefresh(context.Background(), Flags{}, home, st); err != nil {
		t.Fatal(err)
	}
	now = time.Date(2026, 11, 16, 9, 30, 0, 0, time.UTC)
	_, next, err = restarted.refreshSchedule(home, now)
	if err != nil || next.Sub(now) != 30*time.Minute {
		t.Fatalf("wakeup recovery did not preserve one-hour retry: next=%s now=%s err=%v", next, now, err)
	}
	// Once the hour has elapsed, the next normal slot may run immediately.
	now = time.Date(2026, 11, 16, 10, 30, 0, 0, time.UTC)
	_, next, err = restarted.refreshSchedule(home, now)
	if err != nil || next.After(now) {
		t.Fatalf("a due calendar slot was suppressed after the hourly deadline: next=%s err=%v", next, err)
	}
}

func TestProfileRefreshScheduleLogRotatesAndUsesSafeFields(t *testing.T) {
	home := testhome.New(t.TempDir())
	now := time.Date(2026, 11, 16, 10, 30, 0, 0, time.UTC)
	log := filepath.Join(filepath.Dir(publicprofile.RefreshConfigPath(home)), "profile-refresh-schedule.log")
	if err := os.MkdirAll(filepath.Dir(log), 0o700); err != nil {
		t.Fatal(err)
	}
	const maxLogBytes = 64 << 10
	prior := strings.Repeat("x", maxLogBytes-1)
	if err := os.WriteFile(log, []byte(prior), 0o600); err != nil {
		t.Fatal(err)
	}
	app := failingScheduleApp(t, home, &now)
	app.RunRefreshChild = func(context.Context, string, []string) error {
		return errors.New("fixture response contains untrusted private data")
	}
	st, _, err := app.refreshSchedule(home, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.attemptScheduledProfileRefresh(context.Background(), Flags{}, home, st); err != nil {
		t.Fatal(err)
	}
	archive, err := os.ReadFile(log + ".1")
	if err != nil || string(archive) != prior {
		t.Fatalf("one complete archive was not preserved: bytes=%d err=%v", len(archive), err)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		At       time.Time `json:"attempted_at"`
		Duration int64     `json:"duration_ms"`
		Reason   string    `json:"retry_reason"`
		Phase    string    `json:"phase"`
		Attempts int       `json:"attempt"`
		RetryAt  time.Time `json:"retry_at"`
	}
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatalf("invalid JSONL record: %v", err)
	}
	if strings.Contains(string(raw), "untrusted private data") || !entry.At.Equal(now) || entry.Duration < 0 ||
		entry.Phase != publicprofile.PhaseFailed || entry.Reason != "PROCESS_FAILED" || entry.Attempts != 1 ||
		entry.RetryAt.Sub(now) != time.Hour {
		t.Fatalf("wrong schedule log record: %+v", entry)
	}
}

func TestProfileRefreshHealthyCadenceStaysAtThreeChecksDaily(t *testing.T) {
	home := testhome.New(t.TempDir())
	start := time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)
	now := start
	attempts := 0
	for now.Before(start.AddDate(0, 0, 3)) {
		// A newly initialized watch must observe the same durable schedule.
		app := failingScheduleApp(t, home, &now)
		app.RunRefreshChild = func(context.Context, string, []string) error {
			attempts++
			h, m, _ := now.Clock()
			if (h != 0 || m != 0) && (h != 10 || m != 30) && (h != 17 || m != 0) {
				t.Fatalf("healthy watch scanned outside schedule at %s", now)
			}
			return publicprofile.SaveRefreshState(publicprofile.RefreshStatePath(home), publicprofile.RefreshState{
				Phase: publicprofile.PhaseSkipped, Code: publicprofile.CodeSkippedDelta, CheckedAt: now,
			})
		}
		st, next, err := app.refreshSchedule(home, now)
		if err != nil {
			t.Fatal(err)
		}
		if !next.After(now) {
			if err := app.attemptScheduledProfileRefresh(context.Background(), Flags{}, home, st); err != nil {
				t.Fatal(err)
			}
		}
		now = now.Add(30 * time.Minute)
	}
	if attempts != 9 {
		t.Fatalf("healthy scans=%d; want 9 across three days", attempts)
	}
}

func TestScheduledCursorAuthReminderSurvivesSlotsAndRestart(t *testing.T) {
	home := testhome.New(t.TempDir())
	start := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)
	now := start
	observed := start.Add(-48 * time.Hour)
	notices := 0
	run := func() {
		t.Helper()
		app := failingScheduleApp(t, home, &now)
		app.GOOS = "darwin"
		app.RunRefreshChild = func(context.Context, string, []string) error {
			return publicprofile.SaveRefreshState(publicprofile.RefreshStatePath(home), publicprofile.RefreshState{
				Phase: publicprofile.PhaseFailed, Code: publicprofile.CodeWillRetry, CheckedAt: now,
				Collection: &publicprofile.CollectionEvidence{Sources: []publicprofile.SourceCheck{{
					SourceCoverage: publicprofile.SourceCoverage{Source: "cursor", Status: publicprofile.SourceAuthRequired},
					Category:       "AUTH", LastAttemptAt: now, LastObservationAt: &observed,
				}}},
			})
		}
		app.RunCmd = func(name string, args ...string) error {
			if name != "/usr/bin/osascript" || len(args) != 2 || args[0] != "-e" ||
				!strings.Contains(args[1], "wheretoken cursor connect") {
				t.Fatalf("unexpected reminder %q %v", name, args)
			}
			notices++
			return nil
		}
		st, _, err := app.refreshSchedule(home, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := app.attemptScheduledProfileRefresh(context.Background(), Flags{}, home, st); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if notices != 1 {
		t.Fatalf("first stale auth failure sent %d reminders", notices)
	}
	now = start.Add(10*time.Hour + 30*time.Minute)
	run()
	if notices != 1 {
		t.Fatal("restarting in the next slot repeated the reminder")
	}
	now = start.Add(24 * time.Hour)
	observed = now.Add(-time.Hour)
	run()
	if notices != 1 {
		t.Fatal("recent foreground observation still sent a reminder")
	}
	now = start.Add(48 * time.Hour)
	run()
	if notices != 2 {
		t.Fatal("an ongoing auth gap did not get a reminder after cooldown")
	}
}

func TestProfileRegressionRetriesAndReportsGap(t *testing.T) {
	home := testhome.New(t.TempDir())
	now := time.Date(2026, 12, 19, 3, 0, 0, 0, time.UTC)
	app := failingScheduleApp(t, home, &now)
	app.RunRefreshChild = func(context.Context, string, []string) error {
		if err := publicprofile.SaveRefreshState(publicprofile.RefreshStatePath(home), publicprofile.RefreshState{
			Phase: publicprofile.PhaseSkipped, Code: publicprofile.CodeBlockedRegression, CheckedAt: now,
		}); err != nil {
			return err
		}
		candidate, verified, accepted := int64(90), int64(100), int64(105)
		snap, remote := publicprofile.Snapshot{GeneratedAt: now.Format(time.RFC3339)}, publicprofile.Snapshot{}
		snap.Periods.All.Totals.Total.Value = &candidate
		remote.Periods.All.Totals.Total.Value = &accepted
		return app.saveRefreshCollection(home, &publicprofile.CollectionEvidence{Sources: []publicprofile.SourceCheck{{
			SourceCoverage: publicprofile.SourceCoverage{Source: "trae", Status: publicprofile.SourceUnavailable}, Category: "LOCAL_READ", LastAttemptAt: now,
		}}}, snap, publicprofile.ApplyResult{
			Decision: publicprofile.Decision{Code: publicprofile.CodeBlockedRegression}, Remote: &remote,
			VerifiedWall: publicprofile.VerifiedWall{Proven: true, PublishedAt: now, Total: &verified},
		}, true)
	}
	got := app.runProfileRefreshChild(context.Background(), Flags{}, home)
	if !got.retry || got.reason != "REGRESSION" {
		t.Fatalf("hidden regression %+v", got)
	}
	st, next, err := app.refreshSchedule(home, now)
	if err != nil || st.Done || !next.Equal(now.Add(time.Hour)) {
		t.Fatal(st, next, err)
	}
	result, err := publicprofile.LoadRefreshState(publicprofile.RefreshStatePath(home))
	if err != nil || result.Publication.Category != "REGRESSION" {
		t.Fatal(result.Publication, err)
	}
	var out strings.Builder
	app.Stdout = &out
	app.printRefreshHealth(home, refreshHealth{Last: result.Code, Publication: result.Publication}, false)
	if !strings.Contains(out.String(), "candidate_tokens=90\npublication_floor=105\nshortfall_tokens=15") {
		t.Fatal(out.String())
	}
}
