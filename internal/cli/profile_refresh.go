package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

// The macOS LaunchAgent watch is idle between three local wall-clock checks:
// 00:00, 10:30, 17:00. An explicit timer interval accelerates isolated
// watch tests; production uses the calendar and a one-minute clock check.
var profileRefreshInterval time.Duration

// profileRefreshTimeout bounds each read attempt. Uploads include GitHub verification.
var profileRefreshTimeout = 30 * time.Second

func (a *App) refreshDo(req *http.Request) (*http.Response, error) {
	if a.HTTPDo != nil {
		return a.HTTPDo(req)
	}
	if err := refuseProductionFromTest(req); err != nil {
		return nil, err
	}
	body, err := readRetryBody(req)
	if err != nil {
		return nil, err
	}
	timeout := profileRefreshTimeout
	// PUT can include a GitHub commit and verification of all three files.
	// On an ambiguous write, ApplyRefresh confirms via GET before any retry.
	if req.Method == http.MethodPut {
		timeout *= 3
	}
	client := &http.Client{Timeout: timeout, Transport: scopedProfileRefreshTransport(a.hostedBase())}
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			wait := time.Second
			if attempt == 2 {
				wait = 3 * time.Second
			}
			timer := time.NewTimer(wait)
			select {
			case <-req.Context().Done():
				timer.Stop()
				return nil, req.Context().Err()
			case <-timer.C:
			}
		}
		next := req.Clone(req.Context())
		if body != nil {
			next.Body = io.NopCloser(bytes.NewReader(body))
			next.ContentLength = int64(len(body))
		}
		resp, err := client.Do(next)
		if err == nil {
			return resp, nil
		}
		last = err
		if req.Context().Err() != nil || !retryableTransport(err) || (req.Method == http.MethodPut && !proxyDialFailed(err)) {
			return nil, err
		}
	}
	if proxyDialFailed(last) {
		direct := &http.Client{Timeout: timeout, Transport: scopedProfileRefreshTransport(a.hostedBase())}
		direct.Transport.(*http.Transport).Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
		next := req.Clone(req.Context())
		if body != nil {
			next.Body = io.NopCloser(bytes.NewReader(body))
			next.ContentLength = int64(len(body))
		}
		resp, err := direct.Do(next)
		if err == nil {
			return resp, nil
		}
		return nil, err
	}
	return nil, last
}

func proxyDialFailed(err error) bool {
	return err != nil && strings.Contains(err.Error(), "proxyconnect")
}

func retryableTransport(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return false
	}
	return !errors.Is(err, context.DeadlineExceeded)
}

func readRetryBody(req *http.Request) ([]byte, error) {
	if req == nil || req.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, 2<<20))
	req.Body.Close()
	if err != nil {
		return nil, err
	}
	return body, nil
}

func (a *App) runProfileRefreshCommand(flags Flags, home adapter.Home) int {
	switch flags.ProfileRefreshAction {
	case "status":
		return a.writeRefreshHealth(home, false, flags.JSON)
	case "on":
		return a.profileRefreshSet(home, true)
	case "off":
		return a.profileRefreshSet(home, false)
	case "watch":
		return a.profileRefreshWatch(flags, home)
	case "doctor":
		return a.writeRefreshHealth(home, true, flags.JSON)
	case "repair":
		return a.profileRefreshRepair(home)
	case "prepare-downgrade":
		return a.profileRefreshPrepareDowngrade(home)
	case "attribute-on":
		return a.setCommitAuthor(home, true)
	case "attribute-off":
		return a.setCommitAuthor(home, false)
	case "":
		if os.Getenv(profileRefreshChildEnv) == "1" {
			// A replaced or stopped watch may leave its own worker orphaned.
			// The worker enforces the same total bound independently and only
			// exits itself; its kernel-held scan lock is released on exit.
			watchdog := time.AfterFunc(profileRefreshRunTimeout, func() {
				a.noteRefresh(home, publicprofile.PhaseFailed, publicprofile.CodeWillRetry)
				os.Exit(ExitFail)
			})
			defer watchdog.Stop()
		}
		return a.executeProfileRefresh(context.Background(), flags, home, nil)
	default:
		fmt.Fprintf(a.Stderr, "unknown profile refresh action %q\ntry `wheretoken --help`\n", flags.ProfileRefreshAction)
		return ExitUsage
	}
}

func (a *App) writeRefreshHealth(home adapter.Home, doctor, machine bool) int {
	on, err := publicprofile.LoadRefreshSwitch(publicprofile.RefreshConfigPath(home))
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
		return ExitFail
	}
	st, _ := publicprofile.LoadRefreshState(publicprofile.RefreshStatePath(home))
	now := a.Now()
	enabled := err == nil && on
	scheduler := a.schedulerStatus(enabled)
	h := refreshHealth{
		Enabled: enabled, Scheduler: scheduler, SchedulerHealthy: scheduler == "running" || scheduler == "idle",
		Last: st.Code, CheckedAt: st.CheckedAt, Publication: st.Publication, PagesMirror: "UNKNOWN", Overall: "pending",
	}
	if !h.Publication.PagesExpected && h.Publication.SnapshotGeneratedAt != nil {
		h.PagesMirror = "UNCONFIGURED"
	} else if doctor && h.Publication.PagesExpected {
		h.PagesMirror, h.PagesObservedID, h.PagesObservedAsOf = a.pagesMirrorStatus(h.Publication)
		h.PagesURL = defaultPagesProfile
		h.PagesCheckedAt = now.UTC()
		if h.PagesMirror == "FRESH" || h.PagesMirror == "MISMATCH" {
			ok := h.PagesMirror == "FRESH"
			h.PagesMirrorHealthy = &ok
		}
	}
	if enabled && a.GOOS == "darwin" {
		schedule, next, err := a.refreshSchedule(home, now)
		if err != nil {
			h.SchedulerHealthy = false
		} else {
			if next.Before(now) {
				next = now
			}
			h.NextCheck = next.In(a.Loc)
			h.Attempts, h.ConsecutiveFailures = schedule.Attempts, schedule.Failures
			h.DurationMS, h.RetryCategory = schedule.LastDurationMS, schedule.LastRetryReason
			h.CursorAuthNoticeAt = schedule.CursorAuthNoticeAt
		}
	}
	h.Sources, h.CollectionHealthy = st.Collection.At(now)
	h.DataFreshness = publicprofile.SourceUnknown
	if h.CollectionHealthy {
		h.DataFreshness = publicprofile.SourceFresh
	} else if len(h.Sources) > 0 {
		h.DataFreshness = "DEGRADED"
	}
	h.PublicationVerified = h.Publication.VerifiedAt != nil &&
		h.Publication.VerifiedSnapshotID != "" && !h.Publication.VerifiedAt.After(now) &&
		now.Sub(*h.Publication.VerifiedAt) < publicprofile.CollectionMaxAge
	if doctor {
		program, _ := a.refreshProgramPath()
		h.Plist = a.refreshPlistState(enabled, program)
	}
	switch {
	case !enabled:
		h.Overall = "off"
	case refreshUnhealthy(enabled, scheduler, st.Code, h.Plist, doctor) || (!h.SchedulerHealthy && a.GOOS == "darwin"):
		h.Overall = "degraded"
	case !st.CheckedAt.IsZero() && (!h.CollectionHealthy || !h.PublicationVerified):
		h.Overall = "degraded"
	case h.PagesMirror == "MISMATCH" || h.PagesMirror == "SOURCE_UNAVAILABLE":
		h.Overall = "degraded"
	case h.CollectionHealthy && h.PublicationVerified:
		h.Overall = "healthy"
	}
	if machine {
		if err := json.NewEncoder(a.Stdout).Encode(h); err != nil {
			return ExitFail
		}
	} else {
		a.printRefreshHealth(home, h, doctor)
	}
	if h.Overall == "degraded" {
		return ExitFail
	}
	return ExitOK
}

func (a *App) printRefreshHealth(home adapter.Home, h refreshHealth, doctor bool) {
	print := func(format string, args ...any) { fmt.Fprintf(a.Stdout, format, args...) }
	if h.Enabled {
		print("phase=idle 等待下一次\n")
	} else {
		print("phase=idle 未开启\n")
	}
	print("scheduler=%s\nscheduler_healthy=%s\n", h.Scheduler, yn(h.SchedulerHealthy))
	if !h.NextCheck.IsZero() {
		print("schedule=00:00,10:30,17:00\nnext_check=%s\n", h.NextCheck.Format(time.RFC3339))
	}
	print("last=%s\ncollection_healthy=%s\ndata_freshness=%s\n", h.Last, yn(h.CollectionHealthy), h.DataFreshness)
	print("publication_verified=%s\npages_mirror=%s\n", yn(h.PublicationVerified), h.PagesMirror)
	if h.PagesMirrorHealthy != nil {
		print("pages_mirror_healthy=%s\n", yn(*h.PagesMirrorHealthy))
	}
	if doctor && h.PagesURL != "" {
		print("pages_url=%s\n", h.PagesURL)
		if !h.PagesCheckedAt.IsZero() {
			print("pages_checked_at=%s\n", h.PagesCheckedAt.UTC().Format(time.RFC3339))
		}
		if h.PagesObservedID != "" {
			print("pages_observed_snapshot=%s\npages_observed_as_of=%s\n", h.PagesObservedID, h.PagesObservedAsOf)
		}
		if h.Publication.VerifiedSnapshotID != "" {
			print("pages_verified_snapshot=%s\n", h.Publication.VerifiedSnapshotID)
		}
	}
	if h.Publication.VerifiedAt != nil {
		print("publication_verified_at=%s\npublication_date=%s\n", h.Publication.VerifiedAt.Format(time.RFC3339), h.Publication.VerifiedAsOfDate)
	}
	if doctor && !h.CursorAuthNoticeAt.IsZero() {
		print("cursor_auth_notice_at=%s\n", h.CursorAuthNoticeAt.Format(time.RFC3339))
	}
	if doctor {
		print("plist=%s\nslot_attempts=%d\nlast_duration_ms=%d\nretry_category=%s\n", h.Plist, h.Attempts, h.DurationMS, h.RetryCategory)
		facts, tokens, gaps := ledgerFigures(home)
		print("ledger_facts=%s\nledger_tokens=%s\nledger_import_gaps=%s\n", facts, tokens, gaps)
	}
	printRefreshCollection(h.Sources, doctor, print)
	print("overall_health=%s\nhealthy=%s\n", h.Overall, yn(h.Overall == "healthy"))
}

func refreshUnhealthy(enabled bool, scheduler, code, plist string, doctor bool) bool {
	if !enabled {
		return false
	}
	if scheduler == "dead" {
		return true
	}
	switch code {
	case publicprofile.CodeBlockedData, publicprofile.CodeBlockedRegression, publicprofile.CodeBlockedAuth, publicprofile.CodeNotSignedIn, publicprofile.CodeWillRetry:
		return true
	}
	if doctor && (plist == "missing" || plist == "stale") {
		return true
	}
	return false
}

func ledgerFigures(home adapter.Home) (facts, tokens, gaps string) {
	unavailable := func() (string, string, string) {
		return "unavailable", "unavailable", "unavailable"
	}
	if os.Getenv("WHERETOKEN_NO_LEDGER") == "1" {
		return unavailable()
	}
	p, err := ledger.PathFor(home)
	if err != nil {
		return unavailable()
	}
	lg, err := ledger.OpenReadOnly(p)
	if err != nil {
		return unavailable()
	}
	defer lg.Close()
	st, err := lg.Status()
	if err != nil {
		return unavailable()
	}
	return strconv.Itoa(st.Facts), strconv.FormatInt(st.Tokens, 10), strconv.Itoa(st.ImportGaps)
}

func (a *App) noteRefresh(home adapter.Home, phase, code string) {
	if a.Now == nil {
		return
	}
	path := publicprofile.RefreshStatePath(home)
	st, _ := publicprofile.LoadRefreshState(path)
	st.Phase, st.Code, st.CheckedAt = phase, code, a.Now()
	_ = publicprofile.SaveRefreshState(path, st)
}

func (a *App) profileRefreshSet(home adapter.Home, on bool) int {
	if !on {
		if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), false); err != nil {
			fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
			return ExitFail
		}
		a.stopProfileRefreshAgent()
		fmt.Fprintln(a.Stdout, "public profile refresh off (GitHub profile stays as last published)")
		if a.GOOS == "darwin" {
			fmt.Fprintln(a.Stdout, "scheduler=stopped")
		} else {
			fmt.Fprintln(a.Stdout, "scheduler=unsupported")
		}
		return ExitOK
	}
	if a.GOOS != "darwin" {
		if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), true); err != nil {
			fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
			return ExitFail
		}
		fmt.Fprintln(a.Stdout, "public profile refresh on (sanitized snapshot only — prompts and paths stay local)")
		fmt.Fprintf(a.Stdout, "scheduler=unsupported\nThis version does not install a background agent on %s. Public auto-refresh is macOS-only. Foreground loop: wheretoken profile refresh watch\n", a.GOOS)
		return ExitOK
	}
	if a.euid() == 0 {
		fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
		return ExitFail
	}
	program, err := a.refreshProgramPath()
	if err != nil || program == "" {
		fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
		return ExitFail
	}
	// watch treats a missing switch as off and exits 0. KeepAlive does not
	// restart that exit, so the file has to be durable before bootstrap.
	if err := publicprofile.SaveRefreshSwitch(publicprofile.RefreshConfigPath(home), true); err != nil {
		fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
		return ExitFail
	}
	if err := a.installProfileRefreshAgent(program); err != nil {
		fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
		return ExitFail
	}
	if err := writeProfileProxyFile(profileProxyFile(home)); err != nil {
		fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
		return ExitFail
	}
	_ = installFreshnessScripts(home)
	fmt.Fprintln(a.Stdout, "public profile refresh on (sanitized snapshot only — prompts and paths stay local)")
	return ExitOK
}

func (a *App) profileRefreshWatch(flags Flags, home adapter.Home) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var releaseWatch proclock.Unlock
	defer func() {
		if releaseWatch != nil {
			releaseWatch()
		}
	}()
	for {
		if ctx.Err() != nil {
			return ExitOK
		}
		on, err := publicprofile.LoadRefreshSwitch(publicprofile.RefreshConfigPath(home))
		if err != nil && !os.IsNotExist(err) {
			fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
			return ExitFail
		}
		if err != nil || !on {
			fmt.Fprintln(a.Stdout, "phase=idle 未开启")
			return ExitOK
		}
		if releaseWatch == nil {
			var ok bool
			releaseWatch, ok, err = proclock.TryLock(filepath.Join(filepath.Dir(publicprofile.RefreshConfigPath(home)), "profile-refresh-watch.lock"))
			if err != nil {
				return a.refreshFailed()
			}
			if !ok {
				return ExitOK
			}
		}
		a.maybeReexecProfileWatch()
		st, nextWake, err := a.refreshSchedule(home, a.Now())
		if err != nil {
			return a.refreshFailed()
		}
		if !nextWake.After(a.Now()) {
			if err := a.attemptScheduledProfileRefresh(ctx, flags, home, st); err != nil {
				return a.refreshFailed()
			}
			// Recheck the switch, calendar and durable budget after the child.
			continue
		}
		if profileRefreshInterval > 0 && a.Sleep == nil {
			nextWake = publicprofile.NextRefreshWake(a.Now(), a.Loc, profileRefreshInterval)
		}
		wait := nextWake.Sub(a.Now())
		if wait < 0 {
			wait = 0
		}
		// A monotonic timer can pause while a laptop sleeps. Recheck only
		// the switch and calendar at least once a minute so a missed slot
		// catches up after wake without any idle source scan or API call.
		if wait > time.Minute {
			wait = time.Minute
		}
		if a.Sleep != nil {
			a.Sleep(wait)
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ExitOK
		case <-timer.C:
		}
	}
}

// profileRefreshDue prevents RunAtLoad, agent repairs and a same-slot
// rebootstrap from launching another expensive scan. It uses the durable
// slot/attempt budget, with migration from the earlier check timestamp.
func (a *App) profileRefreshDue(home adapter.Home) bool {
	if profileRefreshInterval > 0 {
		return true // deterministic, fast isolated watch tests
	}
	_, next, err := a.refreshSchedule(home, a.Now())
	return err == nil && !next.After(a.Now())
}

func (a *App) executeProfileRefresh(ctx context.Context, flags Flags, home adapter.Home, rejected map[string]struct{}) int {
	if a.wantOffline(flags) {
		a.noteRefresh(home, publicprofile.PhaseSkipped, publicprofile.CodeOffline)
		fmt.Fprintln(a.Stdout, "phase=skipped 离线不覆盖已发布快照")
		return ExitOK
	}
	release, ok, lockErr := proclock.TryLock(a.scanLockPath(home))
	if lockErr != nil {
		a.noteRefresh(home, publicprofile.PhaseFailed, publicprofile.CodeWillRetry)
		return a.refreshFailed()
	}
	if !ok {
		a.noteRefresh(home, publicprofile.PhaseSkipped, publicprofile.CodeBusy)
		fmt.Fprintln(a.Stdout, "phase=skipped 已有扫描，跳过本次")
		return ExitOK
	}
	defer release()
	res := a.doScanWithKeychainPolicy(home, flags.Quiet, flags.Offline, flags.ASCII, false, true)
	events, restored := a.retainAccountObservations(home, res.Events, res.Errors, nil)
	prev, _ := publicprofile.LoadRefreshState(publicprofile.RefreshStatePath(home))
	res.Collection = mergeRefreshCollection(res, prev.Collection, a.Now())
	if err := a.saveRefreshCollection(home, res.Collection, publicprofile.Snapshot{}, publicprofile.ApplyResult{}, prev.Publication.PagesExpected); err != nil {
		a.noteRefresh(home, publicprofile.PhaseFailed, publicprofile.CodeWillRetry)
		return a.refreshFailed()
	}
	snap, err := a.refreshSnapshot(home, res, events)
	if err != nil {
		a.noteRefresh(home, publicprofile.PhaseFailed, publicprofile.CodeWillRetry)
		return a.refreshFailed()
	}
	token, login, loginErr := a.profileRefreshCreds(home)
	pagesExpected := login == "rainhuang0220" && a.hostedBase() == HostedWebURL
	if loginErr != nil {
		result := publicprofile.ApplyResult{Auth: true}
		if err := a.saveRefreshCollection(home, res.Collection, snap, result, prev.Publication.PagesExpected); err != nil {
			a.noteRefresh(home, publicprofile.PhaseFailed, publicprofile.CodeWillRetry)
			return a.refreshFailed()
		}
		a.noteRefresh(home, publicprofile.PhaseIdle, publicprofile.CodeNotSignedIn)
		fmt.Fprintln(a.Stderr, "not logged in; run wheretoken login")
		return ExitOK
	}
	if snap.SnapshotID != "" && rejected != nil {
		if _, seen := rejected[snap.SnapshotID]; seen {
			fmt.Fprintln(a.Stdout, "phase=idle 等待下一次")
			return ExitOK
		}
	}
	ctx = a.withCorrectionPermit(ctx, home)
	publisher := projectionClient{app: a, token: token, login: login}
	applied := publicprofile.ApplyRefresh(ctx, snap, a.Now(), false, publisher)
	if !restored && applied.Decision.Code == publicprofile.CodeBlockedData && applied.Remote != nil {
		seeded, ok := a.retainAccountObservations(home, res.Events, res.Errors, applied.Remote)
		if ok {
			snap, err = a.refreshSnapshot(home, res, seeded)
			if err != nil {
				a.noteRefresh(home, publicprofile.PhaseFailed, publicprofile.CodeWillRetry)
				return a.refreshFailed()
			}
			applied = publicprofile.ApplyRefresh(ctx, snap, a.Now(), false, publisher)
		}
	}
	if err := a.saveRefreshCollection(home, res.Collection, snap, applied, pagesExpected); err != nil {
		a.noteRefresh(home, publicprofile.PhaseFailed, publicprofile.CodeWillRetry)
		return a.refreshFailed()
	}
	if applied.Auth {
		a.noteRefresh(home, publicprofile.PhaseIdle, publicprofile.CodeNotSignedIn)
		fmt.Fprintln(a.Stderr, "not logged in; run wheretoken login")
		return ExitOK
	}
	if applied.Rejected && rejected != nil && snap.SnapshotID != "" {
		rejected[snap.SnapshotID] = struct{}{}
	}
	if applied.Transport || applied.Rejected {
		a.noteRefresh(home, publicprofile.PhaseFailed, publicprofile.CodeWillRetry)
		code := a.refreshFailed()
		if applied.Rejected && os.Getenv(profileRefreshChildEnv) == "1" {
			return ExitUsage
		}
		return code
	}
	a.clearPermitIfPublished(home, applied)
	a.noteRefresh(home, applied.Decision.Phase, applied.Decision.Code)
	a.writeRefresh(a.Stdout, applied.Decision, true)
	checks, _ := res.Collection.At(a.Now())
	printRefreshCollection(checks, false, func(format string, args ...any) {
		fmt.Fprintf(a.Stdout, format, args...)
	})
	return ExitOK
}

func (a *App) refreshSnapshot(home adapter.Home, res scan.Result, events []event.UsageEvent) (publicprofile.Snapshot, error) {
	return publicprofile.Build(publicprofile.Input{
		Events:       events,
		Turns:        res.Turns,
		Now:          a.Now(),
		Loc:          a.Loc,
		Version:      a.Version,
		PortraitSeed: a.PortraitSeed(home),
		Offline:      res.Offline,
		Errors:       res.Errors,
		SourceStatus: snapshotSources(res.Collection, a.Now()),
	})
}

// retainAccountObservations reuses a confirmed account-API observation when
// the fresh fetch failed. remote, when set, can seed that observation from
// the accepted public snapshot. Local token rows for that source are cleared
// so the observation is not added on top of them.
func (a *App) retainAccountObservations(home adapter.Home, events []event.UsageEvent, errs []string, remote *publicprofile.Snapshot) ([]event.UsageEvent, bool) {
	if os.Getenv("WHERETOKEN_NO_LEDGER") == "1" {
		return events, false
	}
	p, err := ledger.PathFor(home)
	if err != nil {
		return events, false
	}
	lg, err := ledger.Open(p)
	if err != nil {
		return events, false
	}
	defer lg.Close()
	changed := false
	if next, err := lg.SupplementNarrowWindow(events); err == nil && len(next) != len(events) {
		events = next
		changed = true
	}
	// The Cursor personal API can return no account measurement without an
	// adapter error. In that case the measured Cursor coverage would disappear
	// and the public wall correctly rejects the weaker projection. Restore
	// only a user-confirmed, same-account history, never an unbound or
	// declined account and never over a fresh provider-API measurement.
	retainedCursor := false
	if !hasAccountCursorEvents(events) && (confirmedCursorHistoryAccount(lg) || lg.BrowserOnly()) {
		if kept, ok, err := lg.ChainedRetainedEvents("cursor"); err == nil && ok {
			events = publicprofile.ApplyRetainedEvents(events, kept)
			changed = true
			retainedCursor = true
		}
	}
	for _, source := range failedAccountSources(errs) {
		// Error-driven fallback must respect the same explicit ownership
		// boundary as silent-failure fallback. No unknown account may inherit
		// historical Cursor usage even when a scan returns an error.
		if source == "cursor" && (retainedCursor || !confirmedCursorHistoryAccount(lg)) {
			continue
		}
		if !publicprofile.AccountFetchFailed(events, errs, source) {
			continue
		}
		got, ok, err := lg.ChainedRetainedEvents(source)
		if err == nil && ok {
			events = publicprofile.ApplyRetainedEvents(events, got)
			changed = true
			continue
		}
		if remote == nil {
			continue
		}
		days, ok := publicprofile.DaysFromSnapshot(*remote, source)
		if !ok {
			continue
		}
		observed, err := time.Parse(time.RFC3339, remote.GeneratedAt)
		if err != nil {
			continue
		}
		if err := lg.SaveObservation(source, "verified_snapshot", "retained", observed, publicprofile.EventsFromDays(source, days)); err != nil {
			continue
		}
		got, ok, err = lg.ChainedRetainedEvents(source)
		if err != nil || !ok {
			continue
		}
		events = publicprofile.ApplyRetainedEvents(events, got)
		changed = true
	}
	return events, changed
}

// withCorrectionPermit leaves the local ledger permit in the ledger.
// Attaching it would make this refresh try to publish a lower total.
// The public route does not accept that attempt.
func (a *App) withCorrectionPermit(ctx context.Context, _ adapter.Home) context.Context {
	return ctx
}

// clearPermitIfPublished does not consume the local permit. A verified
// upload, a cooldown, or a pending GitHub write is not proof that a
// correction was published, and a failed write must not burn the permit.
func (a *App) clearPermitIfPublished(_ adapter.Home, _ publicprofile.ApplyResult) {
}

func (a *App) openRefreshLedger(home adapter.Home) (*ledger.Ledger, error) {
	p, err := ledger.PathFor(home)
	if err != nil {
		return nil, err
	}
	return ledger.Open(p)
}

func hasAccountCursorEvents(events []event.UsageEvent) bool {
	for _, e := range events {
		if e.Source == "cursor" && (e.Derivation == event.DeriveProviderAPI || e.Derivation == event.DeriveRetained) {
			return true
		}
	}
	return false
}

// Never infer ownership of historical Cursor usage from a local SQLite row.
// Both the active account subject and the recorded explicit consent must
// match. Older links without a decision_subject cannot be silently adopted.
func confirmedCursorHistoryAccount(lg *ledger.Ledger) bool {
	subject, err := lg.Meta(cursor.AccountSubjectMeta)
	if err != nil || subject == "" {
		return false
	}
	decision, err := lg.Meta(cursor.HistoryDecisionMeta)
	if err != nil || decision != cursor.HistoryConfirmed {
		return false
	}
	who, err := lg.Meta(cursor.HistoryDecisionSubjectMeta)
	return err == nil && who != "" && who == subject
}

func failedAccountSources(errs []string) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, msg := range errs {
		i := strings.IndexByte(msg, ':')
		if i <= 0 {
			continue
		}
		id := msg[:i]
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (a *App) refreshFailed() int {
	fmt.Fprintln(a.Stdout, "phase=failed 更新失败，下次再试")
	fmt.Fprintln(a.Stdout, publicprofile.CodeWillRetry)
	fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
	return ExitFail
}

func (a *App) writeRefresh(w io.Writer, d publicprofile.Decision, withCode bool) {
	fmt.Fprintf(w, "phase=%s %s\n", d.Phase, d.Label)
	if withCode && d.Code != "" {
		fmt.Fprintln(w, d.Code)
	}
	if refreshDetailSafe(d.Detail) {
		fmt.Fprintf(w, "detail=%s\n", d.Detail)
	}
}

func refreshDetailSafe(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r != ',' && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func (a *App) setCommitAuthor(home adapter.Home, enabled bool) int {
	token, _, err := a.profileRefreshCreds(home)
	if err != nil {
		fmt.Fprintln(a.Stderr, "not signed in; run wheretoken login")
		return ExitFail
	}
	payload := []byte(`{"enabled":false}`)
	if enabled {
		payload = []byte(`{"enabled":true}`)
	}
	req, err := http.NewRequest(http.MethodPost, a.hostedBase()+"/api/v1/account/commit-author", bytes.NewReader(payload))
	if err != nil {
		fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
		return ExitFail
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := a.refreshDo(req)
	if err != nil {
		fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
		return ExitFail
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<14))
	if resp.StatusCode >= 300 {
		fmt.Fprintln(a.Stderr, "public profile refresh failed; will retry")
		return ExitFail
	}
	if enabled {
		fmt.Fprintln(a.Stdout, "commit_author=on")
		fmt.Fprintln(a.Stdout, "GitHub profile commits use this account's noreply address as author. The app remains the committer. This does not rewrite older commits.")
		return ExitOK
	}
	_ = body
	fmt.Fprintln(a.Stdout, "commit_author=off")
	return ExitOK
}

func (a *App) profileRefreshCreds(home adapter.Home) (token, login string, err error) {
	cs := a.credStore(home)
	token, err = cs.Get(credstore.KeyDeviceToken)
	if err != nil || token == "" {
		return "", "", fmt.Errorf("not logged in; run wheretoken login")
	}
	login, err = cs.Get(credstore.KeyLogin)
	if err != nil || !refreshLoginOK(login) {
		return "", "", fmt.Errorf("not logged in; run wheretoken login")
	}
	return token, login, nil
}

func refreshLoginOK(login string) bool {
	if login == "" || len(login) > 39 {
		return false
	}
	for i, c := range login {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-' && i > 0 && i < len(login)-1:
		default:
			return false
		}
	}
	return true
}

func (a *App) scanLockPath(home adapter.Home) string {
	return filepath.Join(filepath.Dir(publicprofile.RefreshConfigPath(home)), "scan.lock")
}

type projectionClient struct {
	app   *App
	token string
	login string
}

func (p projectionClient) Fetch(ctx context.Context) (publicprofile.RemoteView, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.app.hostedBase()+"/api/v1/public-profile/"+url.PathEscape(p.login), nil)
	if err != nil {
		return publicprofile.RemoteView{}, err
	}
	view, err := p.fetchOnce(req)
	// Retry a timed-out read or interrupted response body once. A request
	// canceled by the caller must never start another attempt.
	var netErr net.Error
	if ctx.Err() == nil && (errors.Is(err, io.ErrUnexpectedEOF) || (errors.As(err, &netErr) && netErr.Timeout())) {
		return p.fetchOnce(req.Clone(ctx))
	}
	return view, err
}

func (p projectionClient) fetchOnce(req *http.Request) (publicprofile.RemoteView, error) {
	resp, err := p.app.refreshDo(req)
	if err != nil {
		return publicprofile.RemoteView{}, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return publicprofile.RemoteView{}, nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return publicprofile.RemoteView{}, publicprofile.ErrNotSignedIn
	case resp.StatusCode >= 400:
		return publicprofile.RemoteView{}, publicprofile.RefreshHTTPStatus(resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil {
		return publicprofile.RemoteView{}, err
	}
	view, err := publicprofile.ParseLiveEnvelope(body)
	if err != nil || !view.Found || len(body) > 2<<20 {
		return publicprofile.RemoteView{}, publicprofile.ErrRefreshResponse
	}
	return view, nil
}

func (p projectionClient) Put(ctx context.Context, body []byte) (publicprofile.PutResult, error) {
	return p.app.putSanitizedProjectionDo(ctx, p.token, body, p.app.refreshDo)
}

func FormatProfileRefreshDoctor(home adapter.Home) string {
	on, err := publicprofile.LoadRefreshSwitch(publicprofile.RefreshConfigPath(home))
	if err != nil || !on {
		return "Public profile refresh\n  · Off\n"
	}
	return "Public profile refresh\n  · On · sanitized snapshot only\n"
}
