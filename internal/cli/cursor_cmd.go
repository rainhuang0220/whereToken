package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"golang.org/x/term"
)

func (a *App) runCursor(flags Flags, home adapter.Home) int {
	switch flags.CursorAction {
	case "sync":
		if err := a.cursorSync(home, flags); err != nil {
			fmt.Fprintln(a.Stderr, err)
			return ExitFail
		}
		return ExitOK
	case "browser":
		return a.cursorBrowser(home, flags)
	case "connect":
		if a.wantOffline(flags) {
			fmt.Fprintln(a.Stderr, "cursor connect requires network access")
			return ExitUsage
		}
		return a.cursorConnect(home)
	case "collect":
		return a.cursorCollect(home, flags)
	case "watch":
		return a.cursorWatch(home, flags)
	case "import", "check":
		return a.cursorExport(home, flags.CursorAction == "import")
	case "backfill":
		return a.cursorBackfill(flags, home)
	case "disconnect":
		return a.cursorDisconnect(home)
	case "", "status":
		return a.cursorStatus(home)
	default:
		fmt.Fprintf(a.Stderr, "unknown cursor action %q\ntry `wheretoken --help`\n", flags.CursorAction)
		return ExitUsage
	}
}

func (a *App) cursorStatus(home adapter.Home) int {
	path := cursor.ConsentPath(home)
	on := "off"
	if cursor.ConsentOn(path) {
		on = "on"
	}
	fmt.Fprintf(a.Stdout, "cursor connect: %s\n", on)
	if browserEnabled(home) {
		fmt.Fprintln(a.Stdout, "browser: enabled (click the extension to start)")
		if path, err := ledger.PathFor(home); err == nil {
			if lg, err := ledger.OpenReadOnly(path); err == nil {
				defer lg.Close()
				last, _ := lg.Meta("cursor_browser_last_sync")
				if stamp, err := time.Parse(time.RFC3339, last); err == nil {
					fmt.Fprintf(a.Stdout, "browser last sync: %s (partial)\n", stamp.Format(time.RFC3339))
				} else {
					fmt.Fprintln(a.Stdout, "browser last sync: unavailable")
				}
			}
		}
		if on == "off" {
			return ExitOK
		}
	}
	fmt.Fprintf(a.Stdout, "session: %s\n", cursor.StoredSessionKind(home))
	if on == "off" && cursor.StoredSessionKind(home) == "sealed" {
		fmt.Fprintln(a.Stdout, "账号用量不可用：Cursor 把会话封存在系统密钥中，本程序不读取该密钥")
	}
	return ExitOK
}

func (a *App) cursorDisconnect(home adapter.Home) int {
	if err := os.Remove(filepath.Join(browserDir(home), "enabled")); err != nil && !os.IsNotExist(err) {
		fmt.Fprintln(a.Stderr, "cursor browser: disconnect failed")
		return ExitFail
	}
	if err := cursor.RemoveConsent(cursor.ConsentPath(home)); err != nil {
		fmt.Fprintln(a.Stderr, err.Error())
		return ExitFail
	}
	fmt.Fprintln(a.Stdout, "cursor connect: off")
	fmt.Fprintln(a.Stdout, "后续扫描不再读取 Cursor 会话。")
	fmt.Fprintln(a.Stdout, "本程序的同意记录已删除。系统里已经记住的允许还在。要去掉那项允许，在钥匙串访问中移除本程序后再运行 wheretoken cursor connect。")
	return ExitOK
}

func (a *App) cursorConnect(home adapter.Home) int {
	path := cursor.ConsentPath(home)
	fmt.Fprintln(a.Stderr, "这一步会申请系统授权，读取操作系统保护的 Cursor 会话以采集账号用量。首次连接将把新采集的用量关联到当前账号。密封会话仅在前台采集，交互式报告可能自动补采。系统可能在重启或升级后再次询问。")
	if runtime.GOOS == "linux" {
		fmt.Fprintln(a.Stderr, "Linux 上的密封会话无法读取。明文 JWT 仍可统计。连接不会把密封会话变成可用账本。")
	}
	if runtime.GOOS == "windows" {
		fmt.Fprintln(a.Stderr, "Windows 上的密封会话解封仍是实验性的，尚未在真实 DPAPI 登录上验收，不能当作已经全面支持。")
	}
	if err := cursor.WriteConsent(path); err != nil {
		fmt.Fprintln(a.Stderr, err.Error())
		return ExitFail
	}
	ad := cursor.Adapter{
		ConsentPath: path,
		AllowPrompt: true,
		Scheduled:   true,
		AccountOnly: true,
		Now:         a.Now,
	}
	roots := ad.Discover(home)
	if len(roots) == 0 {
		fmt.Fprintln(a.Stdout, "cursor connect: on")
		fmt.Fprintln(a.Stdout, "session: missing")
		return ExitOK
	}
	sub := ad.Subject(home)
	lp, err := ledger.PathFor(home)
	if err != nil {
		fmt.Fprintln(a.Stderr, "账号用量不可用：UNBOUND_HISTORY")
		return ExitFail
	}
	lg, err := ledger.Open(lp)
	if err != nil {
		fmt.Fprintln(a.Stderr, "这次没有读取账号用量。")
		return ExitFail
	}
	code, stop := a.confirmCursorHistory(lg, sub)
	_ = lg.Close()
	if stop {
		return code
	}
	return a.finishCursorConnect(home, ad, sub)
}

func (a *App) confirmCursorHistory(lg *ledger.Ledger, sub string) (int, bool) {
	has, err := lg.HasObservation("cursor")
	if err != nil {
		fmt.Fprintln(a.Stderr, "这次没有读取账号用量。")
		return ExitFail, true
	}
	if !has {
		return 0, false
	}
	if sub == "" {
		fmt.Fprintln(a.Stderr, "当前账号没有可读的身份标识。这次没有关联历史。")
		return ExitFail, true
	}
	prev, err := lg.Meta(cursor.AccountSubjectMeta)
	if err != nil {
		fmt.Fprintln(a.Stderr, "账号用量不可用：UNBOUND_HISTORY")
		return ExitFail, true
	}
	if prev != "" && prev != sub {
		fmt.Fprintln(a.Stderr, cursor.AccountMismatchError().Error())
		return ExitFail, true
	}
	decision, err := lg.Meta(cursor.HistoryDecisionMeta)
	if err != nil {
		fmt.Fprintln(a.Stderr, "账号用量不可用：UNBOUND_HISTORY")
		return ExitFail, true
	}
	who, err := lg.Meta(cursor.HistoryDecisionSubjectMeta)
	if err != nil {
		fmt.Fprintln(a.Stderr, "账号用量不可用：UNBOUND_HISTORY")
		return ExitFail, true
	}
	if decision == cursor.HistoryConfirmed && who == sub && prev == sub {
		return 0, false
	}
	if decision == cursor.HistoryDeclined && who == sub {
		return 0, false
	}
	if who != "" && who != sub {
		fmt.Fprintln(a.Stderr, "当前账号和已经记下的选择不是同一个。旧历史保持独立，这次没有写入。")
		fmt.Fprintln(a.Stderr, cursor.HistoryHeldError().Error())
		return ExitFail, true
	}
	prompt, err := scan.DescribeCursorHistory(lg, sub)
	if err != nil {
		fmt.Fprintln(a.Stderr, "账号用量不可用：UNBOUND_HISTORY")
		return ExitFail, true
	}
	fmt.Fprint(a.Stderr, prompt)
	line, ok := a.readHistoryAnswer()
	if !ok {
		fmt.Fprintln(a.Stderr, "请在终端里输入 yes 或 no。这次没有自动关联。")
		return ExitFail, true
	}
	if err := scan.ApplyCursorHistory(lg, sub, line, a.Now()); err != nil {
		fmt.Fprintln(a.Stderr, err.Error())
		return ExitFail, true
	}
	return 0, false
}

func (a *App) readHistoryAnswer() (string, bool) {
	interactive := false
	switch {
	case a.StdinInteractive != nil:
		interactive = a.StdinInteractive()
	case a.Stdin != nil:
		interactive = true
	default:
		interactive = term.IsTerminal(int(os.Stdin.Fd()))
	}
	if !interactive {
		return "", false
	}
	var r io.Reader = os.Stdin
	if a.Stdin != nil {
		r = a.Stdin
	}
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		return "", false
	}
	return line, true
}

func (a *App) finishCursorConnect(home adapter.Home, ad cursor.Adapter, subject string) int {
	release, ok, err := proclock.TryLock(a.scanLockPath(home))
	if err != nil || !ok {
		fmt.Fprintln(a.Stderr, "已有扫描或扫描锁不可用，请稍后重试。")
		return ExitFail
	}
	defer release()
	// Only the first explicit connect on an empty ledger can associate
	// its own newly measured history. A regular scan never makes this choice.
	var fresh *ledger.Ledger
	if subject != "" {
		if path, err := ledger.PathFor(home); err == nil {
			if lg, err := ledger.Open(path); err == nil {
				defer lg.Close()
				has, err := lg.HasObservation("cursor")
				decision, readErr := lg.Meta(cursor.HistoryDecisionMeta)
				if err == nil && !has && readErr == nil && decision == "" {
					fresh = lg
				}
			}
		}
	}
	// Subject already offered system authorization outside the scan lock.
	// The scan can reuse that exact in-memory session. Another sealed row
	// must wait for explicit foreground authorization.
	ad.NoOSKeychain = true
	var res scan.Result
	if a.Scan != nil {
		res = a.Scan(home)
	} else {
		res = scan.RunWithCollection(home, []adapter.Adapter{ad}, nil, a.Now)
	}
	var api []event.UsageEvent
	var from, to string
	for _, e := range res.Events {
		if e.Source != "cursor" || e.Derivation != event.DeriveProviderAPI {
			continue
		}
		api = append(api, e)
		if e.Timestamp.IsZero() || e.RequestID == "cursor-api:measured-zero" {
			continue
		}
		day := e.Timestamp.UTC().Format("2006-01-02")
		if from == "" || day < from {
			from = day
		}
		if to == "" || day > to {
			to = day
		}
	}
	fmt.Fprintln(a.Stdout, "cursor connect: on")
	fmt.Fprintf(a.Stdout, "session: %s\n", cursor.StoredSessionKind(home))
	checks, _ := res.Collection.At(a.Now())
	confirmedZero := false
	for _, check := range checks {
		if check.Source == "cursor" {
			confirmedZero = check.Status == publicprofile.SourceConfirmedZero
			fmt.Fprintf(a.Stdout, "collection: %s\n", check.Status)
			if check.Category != "" {
				fmt.Fprintf(a.Stdout, "category: %s\n", check.Category)
			}
		}
	}
	for _, e := range api {
		confirmedZero = confirmedZero || e.RequestID == "cursor-api:measured-zero"
	}
	sum := metric.Aggregate(api, nil)
	if sum.All.Total() == 0 && !confirmedZero {
		if len(checks) == 0 {
			fmt.Fprintf(a.Stdout, "collection: %s\n", publicprofile.SourceUnknown)
		}
		fmt.Fprintln(a.Stdout, "total: unavailable")
		return ExitFail
	}
	if fresh != nil && from != "" && sum.All.Total() > 0 {
		if current, err := fresh.Meta(cursor.AccountSubjectMeta); err == nil && current == subject {
			if err := fresh.CommitCursorLink(ledger.CursorLink{Subject: subject, Decision: cursor.HistoryConfirmed, At: a.Now(), Initial: true}); err != nil {
				fmt.Fprintln(a.Stderr, "已保留用量，但账号关联未完成。请在前台重新连接。")
				return ExitFail
			}
		}
	}
	if from != "" {
		fmt.Fprintf(a.Stdout, "window: %s..%s\n", from, to)
	}
	fmt.Fprintf(a.Stdout, "events: %d\n", len(api))
	fmt.Fprintf(a.Stdout, "input: %d\n", sum.All.Miss)
	fmt.Fprintf(a.Stdout, "cache_read: %d\n", sum.All.CacheRead)
	fmt.Fprintf(a.Stdout, "cache_write: %d\n", sum.All.CacheCreate)
	fmt.Fprintf(a.Stdout, "output: %d\n", sum.All.Output)
	fmt.Fprintf(a.Stdout, "total: %d\n", sum.All.Total())
	if len(res.Errors) != 0 {
		return ExitFail
	}
	return ExitOK
}

// Consume stdin only. No recursive Downloads scan, provider calls or login.
func (a *App) cursorExport(home adapter.Home, apply bool) int {
	var r io.Reader = os.Stdin
	if a.Stdin != nil {
		r = a.Stdin
	}
	now := a.Now()
	events, raw, err := cursor.ReadExport(r, now)
	if err != nil {
		fmt.Fprintln(a.Stderr, "cursor export: invalid CSV or token columns")
		return ExitFail
	}
	path, err := ledger.PathFor(home)
	if err != nil {
		return ExitFail
	}
	release, ok, err := proclock.TryLock(a.scanLockPath(home))
	if err != nil || !ok {
		fmt.Fprintln(a.Stderr, "cursor export: scan busy, retry later")
		return ExitFail
	}
	defer release()
	open := ledger.OpenReadOnly
	if apply {
		open = ledger.Open
	}
	lg, err := open(path)
	if err != nil {
		fmt.Fprintln(a.Stderr, "cursor export: ledger unavailable")
		return ExitFail
	}
	defer lg.Close()
	result, err := lg.ImportCursorExport(events, now, apply)
	if err != nil {
		switch {
		case errors.Is(err, ledger.ErrObservationRegression):
			fmt.Fprintln(a.Stderr, ledger.ErrObservationRegression)
		case err == ledger.ErrExportMismatch || err == ledger.ErrExportInvalid:
			fmt.Fprintln(a.Stderr, err)
		default:
			fmt.Fprintln(a.Stderr, "cursor export: ledger transaction failed")
		}
		return ExitFail
	}
	fmt.Fprintf(a.Stdout, "cursor export applied=%t rows=%d unmetered=%d matched=%d added=%d days=%d added_tokens=%d through_utc=%s coverage=partial\n", apply, raw, raw-len(events), result.Matched, result.Added, result.Days, result.Tokens, result.Through)
	return ExitOK
}
