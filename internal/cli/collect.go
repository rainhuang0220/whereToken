package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

func collectPath(h adapter.Home, name string) string {
	return filepath.Join(h.XDGConfig("wheretoken"), "collector", name)
}

type localScanState struct {
	Attempt string            `json:"attempt,omitempty"`
	Success string            `json:"last_success,omitempty"`
	Tick    string            `json:"last_tick,omitempty"`
	Result  string            `json:"result"`
	Sources map[string]string `json:"sources,omitempty"`
}
type collectionHealth struct {
	Heartbeat      string         `json:"scheduler_heartbeat"`
	BrowserAttempt string         `json:"cursor_browser_attempt,omitempty"`
	Scheduler      string         `json:"scheduler"`
	Local          localScanState `json:"local_scan"`
	Browser        string         `json:"cursor_browser"`
	LastSync       string         `json:"cursor_browser_last_sync,omitempty"`
	BrowserStale   bool           `json:"cursor_browser_stale"`
	Cursor         string         `json:"cursor_account"`
	Latest         string         `json:"cursor_latest,omitempty"`
	Bot            string         `json:"grok_bot_latest,omitempty"`
	Grok           string         `json:"grok_cli_latest,omitempty"`
	Complete       []string       `json:"audited_utc"`
	Partial        []string       `json:"partial_utc"`
	Unknown        []string       `json:"unknown_utc"`
}

func readLocalState(h adapter.Home) localScanState {
	var s localScanState
	data, err := os.ReadFile(collectPath(h, "last.json"))
	if err != nil || json.Unmarshal(data, &s) != nil {
		return localScanState{Result: "unavailable"}
	}
	return s
}

func (a *App) runCollect(h adapter.Home, f Flags) int {
	switch f.CollectAction {
	case "on", "off":
		if a.LookupEnv("WHERETOKEN_HOME") != "" || a.LookupEnv("WHERETOKEN_LEDGER") != "" || a.LookupEnv("WHERETOKEN_NO_LEDGER") == "1" {
			fmt.Fprintln(a.Stderr, "collect: scheduling requires the default home and ledger")
			return ExitFail
		}
		if err := a.scheduleCollector(h, f.CollectAction == "on"); err != nil {
			fmt.Fprintln(a.Stderr, "collect: scheduler registration failed. Check the user scheduler or run wheretoken collect once")
			return ExitFail
		}
		fmt.Fprintln(a.Stdout, "collect: "+f.CollectAction+" (local logs only, no uploads)")
		return ExitOK
	case "tick":
		if !collectorEnabled(h) {
			return ExitOK
		}
		return a.collectOnce(h, true)
	}
	code := ExitOK
	if f.CollectAction == "once" {
		code = a.collectOnce(h, false)
	}
	d := collectHealth(h, a.Now().UTC())
	if f.JSON {
		if json.NewEncoder(a.Stdout).Encode(d) != nil {
			return ExitFail
		}
	} else {
		fmt.Fprint(a.Stdout, d.String())
	}
	return code
}

func (a *App) collectOnce(h adapter.Home, tick bool) int {
	// Serialize state writers independently of scans by other commands.
	unlock, ok, err := proclock.TryLock(collectPath(h, "run.lock"))
	if err != nil || !ok {
		return ExitFail
	}
	defer unlock()
	if tick && !collectorEnabled(h) {
		return ExitOK
	}
	s := readLocalState(h)
	s.Attempt = a.Now().UTC().Format(time.RFC3339)
	if tick {
		s.Tick = s.Attempt
	}
	save := func(code string) error {
		s.Result = code
		data, err := json.Marshal(s)
		if err != nil {
			return err
		}
		return writePrivateFile(collectPath(h, "last.json"), data)
	}
	release, ok, err := proclock.TryLock(a.scanLockPath(h))
	if err != nil || !ok {
		if err != nil {
			_ = save("lock_error")
		} else {
			_ = save("busy")
		}
		return ExitFail
	}
	defer release()
	if save("started") != nil {
		return ExitFail
	}
	res := scan.CollectLocal(h, a.Now)
	if s.Sources == nil {
		s.Sources = map[string]string{}
	}
	for id := range s.Sources {
		s.Sources[id] = "missing"
	}
	if res.Collection != nil {
		for _, check := range res.Collection.Sources {
			state := check.Category
			if state == "" {
				state = "read"
			}
			if check.Source == "qoder" && state == "NO_EVENTS" {
				for _, e := range res.Events {
					if e.Source == "qoder" && e.QoderCredits != nil {
						state = "credits_only"
						break
					}
				}
			}
			s.Sources[check.Source] = state
		}
	}
	if len(res.Errors) > 0 {
		_ = save("incomplete")
		return ExitFail
	}
	s.Success = a.Now().UTC().Format(time.RFC3339)
	if save("ok") != nil {
		return ExitFail
	}
	return ExitOK
}

func readCollectionState(h adapter.Home, now time.Time) collectionHealth {
	d := collectionHealth{Scheduler: "off", Heartbeat: "off", Local: readLocalState(h), Browser: "off", Cursor: "unavailable",
		Complete: []string{}, Partial: []string{}, Unknown: []string{}}
	if collectorEnabled(h) {
		d.Scheduler = "enabled"
		d.Heartbeat = "waiting"
		if tick, err := time.Parse(time.RFC3339, d.Local.Tick); err == nil {
			d.Heartbeat = "recent"
			if tick.After(now) || now.Sub(tick) > 2*time.Hour {
				d.Heartbeat = "stale"
			}
		} else if st, err := os.Stat(collectPath(h, "enabled")); err == nil && now.Sub(st.ModTime()) > 2*time.Hour {
			d.Heartbeat = "stale"
		}
	}
	if browserEnabled(h) {
		d.Browser, d.BrowserAttempt = readBrowserAttempt(h)
		d.BrowserStale = true
	}
	return d
}

// Keep normal reports cheap: inspect the local status files only.
func collectionWarnings(h adapter.Home, now time.Time, includeCursor bool) []string {
	d := readCollectionState(h, now)
	var warnings []string
	if d.Scheduler == "enabled" {
		if d.Heartbeat == "stale" {
			warnings = append(warnings, "本地采集定时任务已超过两小时未运行 · wheretoken collect status")
		} else if d.Local.Result == "incomplete" || d.Local.Result == "lock_error" {
			warnings = append(warnings, "本地采集未完成 · wheretoken collect status")
		}
	}
	if includeCursor && d.Browser != "off" {
		reason := map[string]string{"unavailable": "等待扩展首次同步", "forbidden": "访问被拒绝 (403)，请核对账号权限", "unauthorized": "当前浏览器未通过验证 (401)", "redirect": "请求被重定向", "rate_limited": "接口限流，将自动重试", "invalid": "导出格式或大小异常", "mismatch": "历史重叠不足或账号不一致，原账本已保留", "storage": "本地存储不可用", "busy": "账本正在使用，等待重试", "network": "连接失败，等待重试", "empty": "此次导出没有可计量的记录"}[d.Browser]
		// The browser is an independent import channel. A failed import
		// says nothing about the latest account API observation or Hosted.
		if t, err := time.Parse(time.RFC3339, d.BrowserAttempt); err == nil {
			if d.Browser == "ok" && now.Sub(t) > 2*time.Hour {
				reason = "上次导入已超过两小时"
			}
			if reason != "" {
				reason = t.UTC().Format("2006-01-02 15:04 UTC") + " · " + reason
			}
		}
		if reason != "" {
			warnings = append(warnings, "Cursor 浏览器导入 · "+reason+" · wheretoken collect status")
		}
	}
	return warnings
}

func collectHealth(h adapter.Home, now time.Time) collectionHealth {
	d := readCollectionState(h, now)
	path, err := ledger.PathFor(h)
	if err != nil {
		return d
	}
	lg, err := ledger.OpenReadOnly(path)
	if err != nil {
		return d
	}
	defer lg.Close()
	if last, err := lg.Meta("cursor_browser_last_sync"); err == nil {
		if t, err := time.Parse(time.RFC3339, last); err == nil {
			d.LastSync = last
			d.BrowserStale = browserEnabled(h) && (t.After(now) || now.Sub(t) > 2*time.Hour)
		}
	}
	if latest, err := lg.LatestGrokCLI(); err == nil && !latest.IsZero() {
		d.Grok = latest.Format(time.RFC3339)
	}
	d.Cursor = "unlinked"
	if lg.BrowserOnly() {
		d.Cursor = "browser_export"
	} else if confirmedCursorHistoryAccount(lg) {
		d.Cursor = "linked"
	} else {
		return d
	}
	start := now.Truncate(24*time.Hour).AddDate(0, 0, -30)
	windows, err := lg.AuditedWindows("cursor", start.Format(time.DateOnly))
	if err != nil {
		d.Cursor = "unavailable"
		return d
	}
	events, ok, err := lg.ChainedRetainedEvents("cursor")
	if err != nil {
		d.Cursor = "unavailable"
		return d
	}
	measured := map[string]bool{}
	if ok {
		var latest, bot time.Time
		for _, e := range events {
			if e.Provenance == "history_unallocated" || e.Timestamp.After(now) {
				continue
			}
			measured[e.Timestamp.UTC().Format(time.DateOnly)] = true
			if e.Timestamp.After(latest) {
				latest = e.Timestamp
			}
			if (cursor.GrokBotModelLabel(e.Model) || strings.HasSuffix(e.Provenance, "_grokbot")) && e.Timestamp.After(bot) {
				bot = e.Timestamp
			}
		}
		if !latest.IsZero() {
			d.Latest = latest.UTC().Format(time.RFC3339)
		}
		if !bot.IsZero() {
			d.Bot = bot.UTC().Format(time.RFC3339)
		}
	}
	for day := start; !day.After(now); day = day.AddDate(0, 0, 1) {
		key := day.Format(time.DateOnly)
		verified := false
		for _, w := range windows {
			if !w.ObservedAt.After(now) && key >= w.From && key <= w.To && (!w.Open || key != w.To) && !day.AddDate(0, 0, 1).After(w.ObservedAt) {
				verified = true
				break
			}
		}
		switch {
		case verified:
			d.Complete = append(d.Complete, key)
		case measured[key]:
			d.Partial = append(d.Partial, key)
		default:
			d.Unknown = append(d.Unknown, key)
		}
	}
	return d
}

func showTime(s string) string {
	if s == "" {
		return "unavailable"
	}
	return s
}
func dateRanges(days []string) string {
	var spans []string
	for i := 0; i < len(days); {
		j := i + 1
		t, _ := time.Parse(time.DateOnly, days[i])
		for j < len(days) && days[j] == t.AddDate(0, 0, j-i).Format(time.DateOnly) {
			j++
		}
		span := days[i]
		if j > i+1 {
			span += ".." + days[j-1]
		}
		spans = append(spans, span)
		i = j
	}
	if len(spans) == 0 {
		return "none"
	}
	return strings.Join(spans, ", ")
}

func (d collectionHealth) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "scheduler: %s heartbeat=%s last_tick=%s\nlocal_scan: %s attempt=%s last_success=%s\n", d.Scheduler, d.Heartbeat, showTime(d.Local.Tick), d.Local.Result, showTime(d.Local.Attempt), showTime(d.Local.Success))
	ids := make([]string, 0, len(d.Local.Sources))
	for id := range d.Local.Sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		fmt.Fprintf(&b, "  %s: %s\n", id, d.Local.Sources[id])
	}
	fmt.Fprintf(&b, "cursor_browser: %s attempt=%s last_sync=%s stale=%t\ncursor_account: %s latest=%s\ngrok_bot: latest=%s (included in cursor)\ngrok_cli: latest=%s\n", d.Browser, showTime(d.BrowserAttempt), showTime(d.LastSync), d.BrowserStale, d.Cursor, showTime(d.Latest), showTime(d.Bot), showTime(d.Grok))
	if len(d.Complete)+len(d.Partial)+len(d.Unknown) > 0 {
		fmt.Fprintf(&b, "cursor (last 31 UTC dates)\n  audited: %s\n  partial: %s\n  unknown: %s\n", dateRanges(d.Complete), dateRanges(d.Partial), dateRanges(d.Unknown))
	}
	return b.String()
}
