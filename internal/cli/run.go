package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/community"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/httpapi"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/profile"
	"github.com/rainhuang0220/whereToken/internal/report"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"github.com/rainhuang0220/whereToken/internal/table"
)

// PublicSiteURL is the project site (landing + synthetic demo). --help and
// the local serve banner point here. The local ledger is never uploaded there.
const PublicSiteURL = "https://rainhuang0220.github.io/whereToken/"

// HostedWebURL is the signed-in hosted app. The human report footer points here.
const HostedWebURL = "https://wheretoken.plainlist.space"

type App struct {
	Args   []string
	Stdout io.Writer
	Stderr io.Writer
	Stdin  io.Reader
	// StdinInteractive reports whether cursor connect may read one history
	// answer. Nil means a real terminal. A piped command does not answer yes.
	StdinInteractive func() bool
	Version          string
	Now              func() time.Time
	Loc              *time.Location
	LookupEnv        func(string) string
	Scan             func(adapter.Home) scan.Result
	Home             adapter.Home
	Serve            func(addr string, home adapter.Home, offline bool) error
	Executable       func() (string, error)
	HTTPGet          func(url string) ([]byte, error)
	HTTPDo           func(req *http.Request) (*http.Response, error)
	OpenURL          func(string) error
	Sleep            func(time.Duration)
	Creds            credstore.Store
	RunCmd           func(name string, args ...string) error
	// RunRefreshChild overrides the owned, deadline-bound refresh subprocess.
	RunRefreshChild func(context.Context, string, []string) error
	// RunCmdOutput is the stdout-capable command seam. Profile refresh
	// uses it for launchctl so unit tests never spawn a real launchctl.
	// When it is nil and RunCmd is set, RunCmd runs and stdout is empty.
	RunCmdOutput func(name string, args ...string) (string, error)
	// UserHome overrides the home used for the launchd plist and logs.
	UserHome func() (string, error)
	// Euid overrides the effective uid check. Root must not bootstrap.
	Euid func() int
	// Uid overrides the gui/<uid> domain. Nil uses os.Getuid.
	Uid func() int
	// Reexec replaces the process when watch notices a new binary.
	// Tests set it so the test process is not replaced.
	Reexec func(argv []string)
	// binSeen is the size and mtime of this process's executable at the
	// previous watch wake. An in-place replace keeps the same path, so
	// SameFile alone does not notice it.
	binSeen struct {
		size  int64
		mtime int64
		ok    bool
	}
	// PortraitSeed resolves the anonymous install identity that seeds the
	// deterministic usage portrait. Defaults to profile.IdentityFor; tests
	// pin a constant so runs stay hermetic.
	PortraitSeed func(adapter.Home) string
	// Hold runs after usage is loaded and before the report is rendered.
	// Tests use it to observe the mascot. Production leaves it nil.
	Hold      func()
	GOOS      string
	GOARCH    string
	StdoutTTY bool
	StderrTTY bool
}

func (a *App) Run() int {
	if a.Stdout == nil {
		a.Stdout = os.Stdout
	}
	if a.Stderr == nil {
		a.Stderr = os.Stderr
	}
	if a.LookupEnv == nil {
		a.LookupEnv = os.Getenv
	}
	if a.Now == nil {
		a.Now = time.Now
	}
	if a.Loc == nil {
		a.Loc = time.Local
	}
	if a.GOOS == "" {
		a.GOOS = runtime.GOOS
	}
	if a.GOARCH == "" {
		a.GOARCH = runtime.GOARCH
	}
	if a.Version == "" {
		a.Version = ResolveVersion("dev")
	}
	if a.PortraitSeed == nil {
		a.PortraitSeed = profile.IdentityFor
	}

	if len(a.Args) > 0 && a.Args[0] == browserOrigin {
		return a.runNativeBrowser(a.resolveHome(""))
	}
	flags, err := Parse(a.Args)
	if err != nil {
		fmt.Fprintln(a.Stderr, err.Error())
		return ExitUsage
	}
	if flags.Help {
		fmt.Fprint(a.Stdout, HelpText())
		return ExitOK
	}
	if flags.Version {
		fmt.Fprintln(a.Stdout, "wheretoken "+a.Version)
		return ExitOK
	}

	flags.Offline = a.wantOffline(flags)
	if flags.Offline && flags.requiresNetwork() {
		fmt.Fprintln(a.Stderr, flags.Command+" requires network access (offline mode)")
		return ExitUsage
	}
	home := a.resolveHome(flags.Home)

	switch flags.Command {
	case CommandServe:
		return a.runServe(flags, home)
	case CommandCollect:
		return a.runCollect(home, flags)
	case CommandScan:
		return a.runScanJSON(home, flags)
	case CommandSources:
		return a.runSources(home, flags.Quiet, flags.Offline)
	case CommandDoctor:
		return a.runDoctor(home, flags)
	case CommandRebuild:
		return a.runRebuild(flags, home)
	case CommandUpdate:
		return a.runUpdate(flags.Quiet)
	case CommandUninstall:
		return a.runUninstall(flags.Quiet)
	case CommandCompletion:
		script, err := Completion(flags.CompletionShell)
		if err != nil {
			fmt.Fprintln(a.Stderr, err.Error())
			return ExitUsage
		}
		fmt.Fprint(a.Stdout, script)
		return ExitOK
	case CommandCommunity:
		return a.runCommunity(flags, home)
	case CommandPricing:
		return a.runPricing(flags, home)
	case CommandLogin:
		return a.runLogin(flags, home)
	case CommandLogout:
		return a.runLogout(flags, home)
	case CommandCorrections:
		return a.runCorrections(home, flags.CorrectionID)
	case CommandSync:
		return a.runSync(flags, home)
	case CommandCard:
		return a.runCard(flags, home)
	case CommandProfile:
		return a.runProfile(flags, home)
	case CommandCursor:
		return a.runCursor(flags, home)
	default:
		return a.runReport(flags, home)
	}
}

// Reject explicit network actions before opening a credential store or
// scheduling work. Local commands propagate the same effective offline flag.
func (f Flags) requiresNetwork() bool {
	switch f.Command {
	case CommandUpdate, CommandLogin, CommandLogout, CommandSync:
		return true
	case CommandProfile:
		return f.ProfileAction == "publish" || f.ProfileAction == "refresh" && (f.ProfileRefreshAction == "attribute-on" || f.ProfileRefreshAction == "attribute-off")
	case CommandCommunity:
		return f.CommunityAction == "off"
	case CommandCursor:
		return f.CursorAction == "sync" || f.CursorAction == "connect" || f.CursorAction == "backfill" || f.CursorAction == "browser" || f.CursorAction == "collect" || f.CursorAction == "watch"
	}
	return false
}

// An alternate data set can share the OS account's pairing. Decide before
// looking up credentials, even when the scan itself is allowed online.
// Explicit sync and reviewed history changes have their own authorization.
func (a *App) alternateUsage(flags Flags) bool {
	if flags.Home != "" {
		return true
	}
	// Embedded scans must not silently fall back to the machine's pairing.
	if a.Creds == nil && (a.Home != nil || a.Scan != nil) {
		return true
	}
	for _, key := range []string{"WHERETOKEN_HOME", "WHERETOKEN_LEDGER", "WHERETOKEN_INDEX", "WHERETOKEN_EXTRA_ROOTS"} {
		if a.LookupEnv(key) != "" {
			return true
		}
	}
	return a.LookupEnv("WHERETOKEN_NO_LEDGER") == "1"
}

func (a *App) resolveHome(override string) adapter.Home {
	if override != "" {
		return testhome.New(override)
	}
	if a.LookupEnv != nil {
		if v := strings.TrimSpace(a.LookupEnv("WHERETOKEN_HOME")); v != "" {
			return testhome.New(v)
		}
	}
	if a.Home != nil {
		return a.Home
	}
	return scan.RealHome()
}

func (a *App) doScan(home adapter.Home, quiet, offline, ascii bool) scan.Result {
	return a.doScanOpt(home, quiet, offline, ascii, true)
}

func (a *App) doScanOpt(home adapter.Home, quiet, offline, ascii, lock bool) scan.Result {
	return a.doScanWithKeychainPolicy(home, quiet, offline, ascii, lock, false)
}

func (a *App) doScanWithKeychainPolicy(home adapter.Home, quiet, offline, ascii, lock, noOSKeychain bool) scan.Result {
	if a.envOffline() {
		offline = true
	}
	if a.Scan != nil {
		res := a.Scan(home)
		res.Offline = offline
		return res
	}
	if lock {
		release, err := proclock.Lock(a.scanLockPath(home))
		if err != nil {
			return scan.Failed("scan lock unavailable")
		}
		defer release()
	}
	ads := scan.Adapters(offline)
	if noOSKeychain {
		ads = prohibitCursorOSKeychain(ads, a.Now)
	}
	scanSources := func(progress func(scan.Progress)) scan.Result {
		if noOSKeychain {
			return scan.RunWithCollection(home, ads, progress, a.Now)
		}
		return scan.RunWithProgress(home, ads, progress)
	}
	var res scan.Result
	if quiet || !a.StderrTTY {
		res = scanSources(nil)
	} else {
		asciiHUD := ascii || table.UseASCII(false, a.GOOS, a.LookupEnv)
		hud := scanHUD{
			w:     a.Stderr,
			ascii: asciiHUD,
			color: table.UseColor(false, a.StderrTTY, a.LookupEnv),
			now:   a.Now,
		}
		res = scanSources(func(p scan.Progress) {
			if p.Status == scan.ProgressReading {
				hud.Show(p)
				return
			}
			if p.Index >= p.Total {
				hud.Clear()
			}
		})
		hud.Clear()
	}
	res.Offline = offline
	if !quiet && a.StderrTTY {
		if msg := scan.FormatDeltas(res.Deltas); msg != "" {
			fmt.Fprint(a.Stderr, msg)
		}
	}
	return res
}

// prohibitCursorOSKeychain is used only for the unattended Profile refresh.
// Plaintext/previously unsealed API sources and every other tool still scan.
// A sealed Cursor session stays unopened and the previously verified,
// explicitly account-bound measurement is restored by Profile's ledger logic.
func prohibitCursorOSKeychain(ads []adapter.Adapter, now func() time.Time) []adapter.Adapter {
	out := append([]adapter.Adapter(nil), ads...)
	for i, item := range out {
		if c, ok := item.(cursor.Adapter); ok {
			c.NoOSKeychain = true
			c.Scheduled = true
			c.Now = now
			out[i] = c
		}
	}
	return out
}

func (a *App) runRebuild(flags Flags, home adapter.Home) int {
	release, ok, err := proclock.TryLock(a.scanLockPath(home))
	if err != nil || !ok {
		fmt.Fprintln(a.Stderr, "scan lock unavailable")
		return ExitFail
	}
	if err = scan.ResetIndex(home); err != nil {
		release()
		fmt.Fprintln(a.Stderr, "cannot safely rebuild the scan index")
		return ExitFail
	}
	// The lock spans invalidation AND a forced live rescan. Never enter the
	// cached report path or re-acquire the lock from inside the scanner.
	res := a.doScanOpt(home, flags.Quiet, flags.Offline, flags.ASCII, false)
	release()
	if res.Failure != "" {
		return a.scanFailure(res)
	}
	if !flags.Quiet {
		fmt.Fprintln(a.Stderr, "rebuilt local index")
	}
	return a.renderReport(flags, home, res, false, "")
}

func (a *App) scanFailure(res scan.Result) int { fmt.Fprintln(a.Stderr, res.Failure); return ExitFail }

// restoreBoundCursorHistoryForReport only affects this human-facing report.
// The account API can fail after an owner has explicitly confirmed their old
// verified Cursor snapshot. Never print that historical total as a new fetch,
// never silently claim unbound/declined history, and never mutate the ledger.
func restoreBoundCursorHistoryForReport(home adapter.Home, res *scan.Result) {
	if res == nil {
		return
	}
	failed := false
	for _, msg := range res.Errors {
		if strings.HasPrefix(msg, "cursor: ") {
			failed = true
			break
		}
	}

	for _, e := range res.Events {
		if e.Source == "cursor" && (e.Derivation == event.DeriveProviderAPI || e.Derivation == event.DeriveRetained) {
			return
		}
	}
	path, err := ledger.PathFor(home)
	if err != nil {
		return
	}
	lg, err := ledger.OpenReadOnly(path)
	if err != nil {
		return
	}
	defer lg.Close()
	if !lg.BrowserOnly() {
		if !failed && !res.Offline {
			return
		}
		if !confirmedCursorHistoryAccount(lg) {
			return
		}
	}
	old, ok, err := lg.ChainedRetainedEvents("cursor")
	if err != nil || !ok {
		return
	}
	// Local per-session Cursor counters can be incomplete and overlap the
	// account's verified history. Preserve model/request dimensions but
	// strip their token components before adding the retained account days.
	for i := range res.Events {
		if res.Events[i].Source != "cursor" {
			continue
		}
		res.Events[i].Miss = 0
		res.Events[i].CacheRead = 0
		res.Events[i].CacheCreate = 0
		res.Events[i].Output = 0
		res.Events[i].Reasoning = 0
	}
	res.Events = append(res.Events, old...)
	if lg.BrowserOnly() {
		res.Errors = append(res.Errors, "Cursor · 浏览器导出仅计有用量明细的记录，未覆盖的日期未知")
	} else if res.Offline {
		res.Errors = append(res.Errors, "Cursor · 当前仅展示明确关联账号的保留历史；离线未查询云端，未知日期不计入")
	} else {
		res.Errors = append(res.Errors, "Cursor · 已采用明确关联账号的保留历史；本次云端采集失败，未包含未知日期的新增量")
	}
}

func (a *App) runReport(flags Flags, home adapter.Home) int {
	stop := a.beginWait(flags, reportWaitLabel)
	res, cached := a.cachedReport(home)
	var cursorWarning string
	if cached {
		cursorWarning = a.recoverCachedCursor(home, flags)
	}
	stop()
	if !cached {
		res = a.doScan(home, flags.Quiet, flags.Offline, flags.ASCII)
	}
	if res.Failure != "" {
		return a.scanFailure(res)
	}
	return a.renderReport(flags, home, res, cached, cursorWarning)
}

func (a *App) renderReport(flags Flags, home adapter.Home, res scan.Result, cached bool, cursorWarning string) int {
	stop := a.beginWait(flags, reportWaitLabel)
	defer stop()
	// A test-provided or embedded scan is self-contained. Never read the
	// surrounding machine's real ledger to supplement a mock result.
	if a.Scan == nil {
		restoreBoundCursorHistoryForReport(home, &res)
	}
	now := a.Now()
	win, err := metric.ParseWindow(flags.Today, flags.Since, flags.From, flags.To, now, a.Loc)
	if err != nil {
		fmt.Fprintln(a.Stderr, err.Error())
		return ExitUsage
	}
	fil := report.Filter{
		Explain:    flags.Explain,
		Today:      flags.Today,
		Days:       win.Days,
		From:       win.From,
		To:         win.To,
		Period:     win.Label,
		Tool:       flags.Tool,
		Vendor:     flags.Vendor,
		Model:      flags.Model,
		Discovered: res.Summary.BySource,
		Seed:       a.PortraitSeed(home),
	}
	if a.Hold != nil {
		a.Hold()
	}
	snap, err := report.Build(res.Events, res.Turns, res.Errors, fil, now, a.Loc)
	if err != nil {
		fmt.Fprintln(a.Stderr, err.Error())
		if report.IsUsage(err) {
			return ExitUsage
		}
		return ExitFail
	}
	if (flags.Tool == "" || flags.Tool == "cursor") && flags.Vendor == "" && flags.Model == "" {
		if note := cursorHistoryWarning(res.Events, a.Loc); note != "" {
			snap.Notes = append(snap.Notes, note)
			if snap.Total == 0 {
				snap.TokensKnown = false
				snap.Explanation = nil
				snap.Coverage = "unavailable"
				snap.TotalM = "不可用"
				snap.Notes = slices.DeleteFunc(snap.Notes, func(s string) bool { return strings.Contains(s, "还没有用量") })
			} else {
				snap.Coverage = "partial"
			}
		}
		if cursorWarning != "" {
			snap.Notes = append(snap.Notes, cursorWarning)
		}
	}
	snap.Notes = append(snap.Notes, collectionWarnings(home, a.Now(), flags.Tool == "" || flags.Tool == "cursor")...)
	if cached {
		const msg = cachedReportNotice
		if !slices.Contains(snap.Notes, msg) {
			snap.Notes = append([]string{msg}, snap.Notes...)
		}
	}
	if a.wantOffline(flags) {
		const msg = "offline · 只用本机账本，没有请求 Cursor/Trae 云端"
		if !slices.Contains(snap.Notes, msg) {
			snap.Notes = append([]string{msg}, snap.Notes...)
		}
	}
	if res.PublicationBlocked() {
		snap.Community = community.EmptyView(community.StatusUnavailable, community.DisclaimerEN)
	} else {
		a.attachCommunity(&snap, flags, home, res.Events)
	}
	stop()
	if flags.JSON {
		if err := report.WriteJSON(a.Stdout, snap); err != nil {
			fmt.Fprintln(a.Stderr, err.Error())
			return ExitFail
		}
		return ExitOK
	}
	ascii := table.UseASCII(flags.ASCII, a.GOOS, a.LookupEnv)
	color := table.UseColor(flags.NoColor, a.StdoutTTY, a.LookupEnv)
	out := report.Render(snap, report.Options{ASCII: ascii, Color: color, Width: resolveWidth(flags.Width, a.LookupEnv, a.termWidth)})
	fmt.Fprint(a.Stdout, out)
	fmt.Fprintf(a.Stdout, "\nWeb: %s\n", HostedWebURL)
	return ExitOK
}

func (a *App) runScanJSON(home adapter.Home, flags Flags) int {
	var pair credstore.Pairing
	if !a.wantOffline(flags) && !a.alternateUsage(flags) {
		if candidate, err := a.pairings(home).TrySnapshot(); err == nil {
			pair, _ = a.validateSyncPairing(candidate)
		}
	}
	res := a.doScan(home, flags.Quiet, flags.Offline, false)
	if res.Failure != "" {
		return a.scanFailure(res)
	}
	if err := scan.EncodeSummary(a.Stdout, res); err != nil {
		fmt.Fprintln(a.Stderr, err.Error())
		return ExitFail
	}
	if pair.Token != "" && !res.Offline {
		if _, _, err := a.syncResult(flags, home, res, pair); err != nil {
			fmt.Fprintf(a.Stderr, "hosted sync skipped: %s\n", err)
		}
	}
	return ExitOK
}

func (a *App) runSources(home adapter.Home, quiet, offline bool) int {
	res := a.doScan(home, quiet, offline, false)
	if res.Failure != "" {
		return a.scanFailure(res)
	}
	if len(res.Roots) == 0 {
		fmt.Fprintln(a.Stderr, "没有找到本机账本")
		return ExitOK
	}
	fmt.Fprintf(a.Stdout, "agent\tdetected\tusage\tquality\tpath\n")
	for _, st := range scan.Diagnose(res) {
		if !st.Detected {
			continue
		}
		fmt.Fprintf(a.Stdout, "%s\tyes\t%s\t%s\t%s\n",
			st.ID, yn(st.Usage), string(st.Quality), st.Path)
	}
	return ExitOK
}

func (a *App) runDoctor(home adapter.Home, flags Flags) int {
	if flags.Date != "" {
		fmt.Fprint(a.Stdout, a.formatDayDiagnosis(home, flags.Date))
		return ExitOK
	}
	offline := flags.Offline || flags.NoCommunity
	res := a.doScanWithKeychainPolicy(home, flags.Quiet, offline, false, true, false)
	if res.Failure != "" {
		return a.scanFailure(res)
	}
	fmt.Fprint(a.Stdout, FormatDoctor(scan.Diagnose(res)))
	fmt.Fprint(a.Stdout, FormatCommunityDoctor(home, a.LookupEnv, offline))
	fmt.Fprint(a.Stdout, FormatProfileRefreshDoctor(home))
	return ExitOK
}

func yn(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func FormatDoctor(rows []scan.AgentStatus) string {
	var b strings.Builder
	for _, st := range rows {
		fmt.Fprintf(&b, "%s\n", st.Label)
		if st.Detected {
			fmt.Fprintf(&b, "  ✓ Source detected\n")
			if st.Path != "" {
				fmt.Fprintf(&b, "    %s\n", st.Path)
			}
		} else {
			fmt.Fprintf(&b, "  · Source not found on this machine\n")
		}
		if st.Usage {
			fmt.Fprintf(&b, "  ✓ Usage data available\n")
		} else if st.Detected {
			fmt.Fprintf(&b, "  ⚠ Usage data unavailable\n")
		}
		if st.Quality != "" {
			fmt.Fprintf(&b, "  · Quality: %s\n", st.Quality)
		}
		if st.Error != "" {
			fmt.Fprintf(&b, "    %s\n", st.Error)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (a *App) runServe(flags Flags, home adapter.Home) int {
	start, end := flags.Port, flags.Port
	if flags.Port == 8787 {
		end = 8797
	}
	var lastErr error
	offline := a.wantOffline(flags)
	if a.alternateUsage(flags) {
		flags.NoCommunity = true
	} else if !offline {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go a.hostedRefreshLoop(ctx, home)
	}
	for p := start; p <= end; p++ {
		addr := fmt.Sprintf("127.0.0.1:%d", p)
		if a.Serve != nil {
			fmt.Fprint(a.Stderr, ServeStartedMessage(addr))
			if err := a.Serve(addr, home, offline); err != nil {
				fmt.Fprintln(a.Stderr, err.Error())
				return ExitFail
			}
			return ExitOK
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			lastErr = err
			continue
		}
		fmt.Fprint(a.Stderr, ServeStartedMessage(addr))
		srv := httpapi.NewHTTPServerFull(addr, home, offline, flags.NoCommunity || community.EnvDisabled(a.LookupEnv), a.Version)
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintln(a.Stderr, err.Error())
			return ExitFail
		}
		return ExitOK
	}
	fmt.Fprintln(a.Stderr, lastErr.Error())
	return ExitFail
}

func ServeStartedMessage(addr string) string {
	return fmt.Sprintf("http://%s\n页内「刷新」重新扫描本机；浏览器重载只会显示上次结果。\nPublic: %s\n公网仅展示公开/演示数据，本地账本不会因此上传。\n", addr, PublicSiteURL)
}

func resolveWidth(flag int, getenv func(string) string, size func() int) int {
	if flag > 0 {
		return flag
	}
	if getenv != nil {
		c := strings.TrimSpace(getenv("COLUMNS"))
		if c != "" {
			n, err := strconv.Atoi(c)
			if err == nil && n > 0 {
				return n
			}
		}
	}
	if size != nil {
		if n := size(); n > 0 {
			return n
		}
	}
	return 0
}

func (a *App) termWidth() int {
	if !a.StdoutTTY {
		return 0
	}
	w, _, err := terminalSize(int(os.Stdout.Fd()))
	if err != nil || w <= 0 {
		return 0
	}
	return w
}

func (a *App) wantOffline(flags Flags) bool {
	return flags.Offline || a.envOffline()
}

func (a *App) envOffline() bool {
	if a.LookupEnv == nil {
		return false
	}
	v := a.LookupEnv("WHERETOKEN_OFFLINE")
	return v == "1" || v == "true"
}
