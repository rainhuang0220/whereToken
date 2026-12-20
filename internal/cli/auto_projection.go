package cli

import (
	"encoding/base64"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/codex"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/price"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

// "Local" is not a calendar identity. Pin recurring offsets (including DST)
// at fixed instants, so travelling cannot silently rebucket a paired ledger.
func calendarID(loc *time.Location) string {
	var offsets strings.Builder
	for year := 2023; year <= 2032; year++ {
		for month := time.January; month <= time.December; month++ {
			_, offset := time.Date(year, month, 15, 12, 0, 0, 0, time.UTC).In(loc).Zone()
			fmt.Fprintf(&offsets, "%d,", offset)
		}
	}
	return serviceID(offsets.String())
}

// Compare both offset schedules over the complete interval covered by the
// sorted batch, with room for dates either side of the international date
// line. This is stricter than comparing the aggregated rows after a second
// decode: two opposite transfers can cancel in an aggregate.
func sameReportingCalendar(local, remote *time.Location, rows []syncagg.DailyModel) bool {
	if calendarID(local) != calendarID(remote) {
		return false
	}
	if len(rows) == 0 {
		return true
	}
	start, err := time.Parse(time.DateOnly, rows[0].Date)
	last, e := time.Parse(time.DateOnly, rows[len(rows)-1].Date)
	if err != nil || e != nil || last.Before(start) {
		return false
	}
	end := last.AddDate(0, 0, 3)
	for t := start.AddDate(0, 0, -2); t.Before(end); {
		a, b := t.In(local), t.In(remote)
		_, offA := a.Zone()
		_, offB := b.Zone()
		if offA != offB {
			return false
		}
		next := end
		for _, v := range [...]time.Time{a, b} {
			_, until := v.ZoneBounds()
			if !until.IsZero() && until.Before(next) {
				next = until
			}
		}
		if !next.After(t) {
			return false
		}
		t = next
	}
	return true
}

func (a *App) privateStamp(h adapter.Home) (string, error) {
	release, ok, err := proclock.TryLock(a.scanLockPath(h))
	if err != nil || !ok {
		return "", errAutoBusy
	}
	defer release()
	return a.storageStamp(h)
}

// This is a bounded fast path, never an authority for accounting. Include
// uncheckpointed SQLite writes and recompare even unchanged stores hourly.
func (a *App) storageStamp(h adapter.Home) (string, error) {
	path, err := ledger.PathFor(h)
	if err != nil {
		return "", errAutoSync
	}
	var b strings.Builder
	fmt.Fprint(&b, a.Version, calendarID(a.Loc))
	for _, name := range []string{path, index.PathFor(h)} {
		for _, suffix := range []string{"", "-wal", "-journal"} {
			st, err := os.Stat(name + suffix)
			if suffix != "" && (os.IsNotExist(err) || err == nil && st.Size() == 0) {
				b.WriteString(":-")
				continue
			}
			if err != nil || !st.Mode().IsRegular() {
				return "", errAutoSync
			}
			fmt.Fprintf(&b, ":%d:%d", st.Size(), st.ModTime().UnixNano())
		}
	}
	return serviceID(b.String()), nil
}

type autoKey struct {
	tool  string
	scope syncagg.SourceScope
}
type autoProjection struct {
	undated []syncagg.Undated
	batch   syncagg.Batch
	request syncagg.InventoryRequest
	blocked map[autoKey]bool
}

// Only read normalized, persisted data. No plugin discovery, provider access,
// new source enrollment, raw conversations, or foreground scan lock during IO.
func (a *App) privateProjection(h adapter.Home, p credstore.Pairing) (autoProjection, error) {
	var out autoProjection
	out.blocked = map[autoKey]bool{}
	ix, err := index.OpenReadOnly(index.PathFor(h))
	if err != nil {
		return out, errAutoSync
	}
	events, turns, gaps, err := ix.ExportCached(codex.SkipCachedRollout(h))
	ix.Close()
	if err != nil || gaps != 0 {
		return out, errAutoSync
	}
	path, err := ledger.PathFor(h)
	if err != nil {
		return out, errAutoSync
	}
	lg, err := ledger.OpenReadOnly(path)
	if err != nil {
		return out, errAutoSync
	}
	defer lg.Close()
	cx := autoKey{"codex", syncagg.ScopeDeviceLocal}
	codex.MarkLegacyMixed(events)
	if pending, e := lg.CodexPending(); e != nil || pending || lg.ReconcileCodex(events, false) != nil || !lg.ConfirmArchivedCodex(events) {
		out.blocked[cx] = true
	}
	extra, err := lg.Unseen(events)
	if err != nil {
		return out, errAutoSync
	}
	events, err = lg.WithoutGrokReplays(append(events, extra...))
	if err != nil {
		return out, errAutoSync
	}
	events, unresolved := codex.Visible(events)
	if unresolved > 0 {
		out.blocked[cx] = true
	}
	key, err := base64.RawURLEncoding.DecodeString(p.HMAC)
	if err != nil {
		return out, errAutoSync
	}

	// Account usage supersedes the overlapping local token components. Requests
	// and turns are independent device facts, never added to the shared account.
	out.request = syncagg.InventoryRequest{DeviceID: p.DeviceID, Timezone: a.Loc.String()}
	account := autoKey{"cursor", syncagg.ScopeAccountGlobal}
	subject, chain, chainErr := confirmedCursorRows(lg)
	if chainErr == nil && len(chain) > 0 {
		out.request.CursorSource, err = syncagg.SourceKeyHash(key, "cursor", account.scope, subject)
		if err != nil {
			return out, errAutoSync
		}
	} else {
		if decision, e := lg.Meta(cursor.HistoryDecisionMeta); e != nil || decision == cursor.HistoryConfirmed || lg.BrowserOnly() {
			out.blocked[account] = true
		}
		chain = nil
	}
	kept := events[:0]
	for i := range events {
		e := events[i]
		if e.Source == "cursor" {
			if e.SkipRequest || syncagg.ScopeOf(e) == syncagg.ScopeAccountGlobal {
				continue
			}
			if len(chain) == 0 && (e.Miss|e.Output|e.CacheRead|e.CacheCreate) != 0 {
				out.blocked[account] = true
			}
			e.Miss, e.Output, e.CacheRead, e.CacheCreate, e.Reasoning = 0, 0, 0, 0, 0
		}
		if !out.blocked[autoKey{e.Source, syncagg.ScopeDeviceLocal}] {
			kept = append(kept, e)
		}
	}
	turns = slices.DeleteFunc(turns, func(t event.TurnEvent) bool { return out.blocked[autoKey{t.Source, syncagg.ScopeDeviceLocal}] })
	now := a.Now()
	out.batch, out.undated, err = syncagg.BuildWithCoverage(syncagg.BuildInput{
		DeviceID: p.DeviceID, Timezone: a.Loc.String(), PriceCatalogVersion: price.CardVersion, ClientVersion: a.Version,
		GeneratedAt: now, Loc: a.Loc, UserHashKey: key, AccountStableID: map[string]string{"cursor": subject},
		Revision: now.Unix(), Events: append(kept, chain...), Turns: turns,
	})
	if err != nil || out.batch.Validate() != nil {
		return out, errAutoSync
	}
	out.batch.Sources = []syncagg.Source{}
	out.batch.DailyModelUsage = slices.DeleteFunc(out.batch.DailyModelUsage, func(r syncagg.DailyModel) bool {
		return r.Miss|r.Output|r.CacheRead|r.CacheCreate|r.Requests|r.UserTurns == 0
	})
	return out, nil
}
