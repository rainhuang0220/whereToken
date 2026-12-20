package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/scan"
	"golang.org/x/term"
)

const attemptKey = "cursor_foreground_attempt_utc"

// A scheduled profile scan may have run moments ago while the account
// window is weeks old. Only the last audited current day advances this clock.
func cursorDue(lg *ledger.Ledger, now time.Time) bool {
	if last, err := lg.Meta("cursor_browser_last_sync"); err == nil {
		if t, err := time.Parse(time.RFC3339, last); err == nil && !t.After(now) && now.Sub(t) < time.Hour {
			return false
		}
	}
	if last, err := lg.Meta(attemptKey); err == nil {
		if t, err := time.Parse(time.RFC3339Nano, last); err == nil && !t.After(now) && now.Sub(t) < 15*time.Minute {
			return false
		}
	}
	windows, err := lg.AuditedWindows("cursor", now.UTC().Format("2006-01-02"))
	if err != nil {
		return false
	}
	for _, w := range windows {
		if !w.ObservedAt.After(now) && now.Sub(w.ObservedAt) < time.Hour {
			return false
		}
	}
	return true
}

func (a *App) foregroundCursorAllowed(home adapter.Home, f Flags) bool {
	if a.wantOffline(f) || f.Home != "" || a.LookupEnv("WHERETOKEN_HOME") != "" || a.LookupEnv("WHERETOKEN_NO_LEDGER") == "1" || !cursor.ConsentOn(cursor.ConsentPath(home)) {
		return false
	}
	if a.StdinInteractive != nil {
		return a.StdinInteractive()
	}
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// A child bounds both provider latency and a stuck OS authorization call.
// It inherits the foreground terminal, never the user's credentials as args.
func runCursorChild(ctx context.Context, limit time.Duration) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "cursor", "collect")
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func (a *App) recoverCachedCursor(home adapter.Home, f Flags) string {
	if !a.StdoutTTY || f.JSON || f.Quiet || f.Tool != "" && f.Tool != "cursor" || !a.foregroundCursorAllowed(home, f) {
		return ""
	}
	p, err := ledger.PathFor(home)
	if err != nil {
		return ""
	}
	lg, err := ledger.OpenReadOnly(p)
	if err != nil {
		return ""
	}
	due := cursorDue(lg, a.Now())
	lg.Close()
	if !due {
		return ""
	}
	if err := runCursorChild(context.Background(), 15*time.Second); err != nil {
		return "Cursor · 自动补采未完成，当前仅含已确认记录。可用 wheretoken cursor collect 查看原因。"
	}
	return ""
}

func (a *App) cursorCollect(home adapter.Home, f Flags) int {
	if !a.foregroundCursorAllowed(home, f) {
		fmt.Fprintln(a.Stderr, "cursor collect requires an online foreground terminal and prior cursor connect")
		return ExitFail
	}
	release, ok, err := proclock.TryLock(a.scanLockPath(home))
	if err != nil || !ok {
		fmt.Fprintln(a.Stderr, "cursor collect: scan busy")
		return ExitFail
	}
	defer release()
	p, err := ledger.PathFor(home)
	if err != nil {
		return ExitFail
	}
	lg, err := ledger.Open(p)
	if err != nil {
		return ExitFail
	}
	err = lg.SetMeta(attemptKey, a.Now().UTC().Format(time.RFC3339Nano))
	lg.Close()
	if err != nil {
		return ExitFail
	}
	var res scan.Result
	if a.Scan != nil {
		res = a.Scan(home)
	} else {
		ad := cursor.Adapter{Scheduled: true, AccountOnly: true, Now: a.Now, ConsentPath: cursor.ConsentPath(home)}
		res = scan.RunWithCollection(home, []adapter.Adapter{ad}, nil, a.Now)
	}
	checks, _ := res.Collection.At(a.Now())
	for _, c := range checks {
		if c.Source != "cursor" {
			continue
		}
		fmt.Fprintf(a.Stdout, "cursor status=%s category=%s gaps=%d\n", c.Status, c.Category, len(c.GapsUTC))
		for _, w := range res.CursorWindows {
			a.printCursorWindow(w)
		}
		if len(res.Errors) == 0 && c.Category == "" && c.LastObservationAt != nil && !c.LastObservationAt.Before(c.LastAttemptAt) {
			return ExitOK
		}
		if c.Category == "AUTH" {
			fmt.Fprintln(a.Stderr, "Cursor 授权不可用。请在前台运行 wheretoken cursor connect，或用 cursor import 导入官方 CSV。")
		}
	}
	return ExitFail
}

func (a *App) printCursorWindow(w scan.CursorWindowResult) {
	decision := "accepted"
	if w.Category != "" {
		decision = "rejected"
	}
	fmt.Fprintf(a.Stdout, "cursor window=%s utc=%s..%s", decision, w.From, w.To)
	if w.Category != "" {
		fmt.Fprintf(a.Stdout, " category=%s", w.Category)
	}
	if r := w.Regression; r != nil {
		// Empty responses and missing days have no positive usage row.
		// A missing reading cannot establish a measured zero for a day.
		total := func(n int64) string {
			if n <= 0 {
				return "unavailable"
			}
			return strconv.FormatInt(n, 10)
		}
		fmt.Fprintf(a.Stdout, " affected_days=%d first_utc=%s protected_max_tokens=%d retained_tokens=%s observed_tokens=%s",
			r.AffectedDays, r.FirstUTC.Format(time.DateOnly), r.ProtectedTokens, total(w.RetainedTokens), total(r.ObservedTokens))
	}
	fmt.Fprintln(a.Stdout)
}

// Keep network retries bounded. On disconnect, stop before another read.
func (a *App) cursorWatch(home adapter.Home, f Flags) int {
	if !a.foregroundCursorAllowed(home, f) {
		fmt.Fprintln(a.Stderr, "cursor watch requires an online foreground terminal and prior cursor connect")
		return ExitFail
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return watchCursor(ctx, func() bool { return a.foregroundCursorAllowed(home, f) }, func() error {
		err := runCursorChild(ctx, 105*time.Second)
		if ctx.Err() == nil {
			if err != nil {
				fmt.Fprintln(a.Stderr, "Cursor 补采未完成，稍后重试。运行 wheretoken cursor collect 可查看原因。")
			} else {
				fmt.Fprintln(a.Stdout, "Cursor 已完成本轮采集。")
			}
		}
		return err
	}, waitCursor)
}
func waitCursor(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func watchCursor(ctx context.Context, allowed func() bool, collect func() error, wait func(context.Context, time.Duration) error) int {
	retry := time.Minute
	for ctx.Err() == nil && allowed() {
		delay := time.Hour
		if err := collect(); err != nil {
			delay = retry
			retry = min(retry*2, 30*time.Minute)
		} else {
			retry = time.Minute
		}
		if err := wait(ctx, delay); err != nil {
			if errors.Is(err, context.Canceled) {
				return ExitOK
			}
			return ExitFail
		}
	}
	return ExitOK
}

func cursorHistoryWarning(events []event.UsageEvent, loc *time.Location) string {
	var last time.Time
	for _, e := range events {
		if e.Source == "cursor" && e.Derivation == event.DeriveRetained && e.Timestamp.After(last) {
			last = e.Timestamp
		}
	}
	if last.IsZero() {
		return ""
	}
	return "Cursor · 最近一笔保留记录 " + last.In(loc).Format("2006-01-02 15:04 MST") + "，缺失日期的用量未知。"
}
