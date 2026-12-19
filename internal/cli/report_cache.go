package cli

import (
	"os"
	"slices"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/codex"
	"github.com/rainhuang0220/whereToken/internal/adapter/qoder"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

const cachedReportNotice = "缓存报告 · 本地索引数据（扫描时可能分批更新），非实时；最新用量可能滞后（wheretoken scan 可主动完整扫描）"

// cachedReport is a read-only, non-live report path for owners who already
// enabled the macOS background refresh. The watcher remains the only automatic
// refresher; interactive reads should not reparse multi-gigabyte Cursor DBs.
// The index persists per-source checkpoints, not a globally atomic completed
// scan; the public note therefore explicitly disclaims live/complete data.
// Missing/corrupt cache or an incomplete ledger fails closed to the normal scan.
func (a *App) cachedReport(home adapter.Home) (scan.Result, bool) {
	if a.Scan != nil || a.GOOS != "darwin" || os.Getenv("WHERETOKEN_NO_INDEX") == "1" {
		return scan.Result{}, false
	}
	on, err := publicprofile.LoadRefreshSwitch(publicprofile.RefreshConfigPath(home))
	if err != nil || !on {
		return scan.Result{}, false
	}
	if scan.CheckStorage(home) != nil {
		return scan.Result{}, false
	}
	st, err := index.OpenReadOnly(index.PathFor(home))
	if err != nil {
		return scan.Result{}, false
	}
	defer st.Close()
	events, turns, gaps, err := st.ExportCached(codex.SkipCachedRollout(home))
	if err != nil || gaps != 0 || len(events)+len(turns) == 0 {
		return scan.Result{}, false
	}
	// Never publish an old Codex checkpoint without checking the rollout.
	if slices.ContainsFunc(events, func(e event.UsageEvent) bool {
		return e.Source == "codex" && (e.Codex == nil || e.Codex.Format < event.CodexFormat)
	}) {
		return scan.Result{}, false
	}
	// An index created before Qoder support has no Qoder checkpoint.
	// Read only that adapter once for this report. The next scheduled
	// scan persists its checkpoint without forcing a live account scan.
	if !slices.ContainsFunc(events, func(e event.UsageEvent) bool { return e.Source == "qoder" }) {
		ad := qoder.Adapter{}
		for _, root := range ad.Discover(home) {
			if err := ad.Parse(root, func(e event.UsageEvent) { events = append(events, e) }, nil); err != nil {
				return scan.Result{}, false
			}
		}
	}
	if os.Getenv("WHERETOKEN_NO_LEDGER") != "1" {
		path, err := ledger.PathFor(home)
		if err != nil {
			return scan.Result{}, false
		}
		lg, err := ledger.OpenReadOnly(path)
		if err != nil {
			return scan.Result{}, false
		}
		defer lg.Close()
		if pending, err := lg.CodexPending(); err != nil || pending {
			return scan.Result{}, false
		}
		if err := lg.ReconcileCodex(events, false); err != nil {
			return scan.Result{}, false
		}
		extra, err := lg.Unseen(events)
		if err != nil {
			return scan.Result{}, false
		}
		events, err = lg.WithoutGrokReplays(append(events, extra...))
		if err != nil {
			return scan.Result{}, false
		}
	}
	events, pending := codex.Visible(events)
	if pending > 0 {
		return scan.Result{}, false
	}
	return scan.Result{
		Events:  events,
		Turns:   turns,
		Summary: metric.AggregateProjectionAt(events, turns, a.Now(), a.Loc),
		Offline: true,
	}, true
}
