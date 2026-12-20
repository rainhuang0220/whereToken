package scan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/claude"
	"github.com/rainhuang0220/whereToken/internal/adapter/cline"
	"github.com/rainhuang0220/whereToken/internal/adapter/codex"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/adapter/gemini"
	"github.com/rainhuang0220/whereToken/internal/adapter/grok"
	"github.com/rainhuang0220/whereToken/internal/adapter/kilo"
	"github.com/rainhuang0220/whereToken/internal/adapter/kimi"
	"github.com/rainhuang0220/whereToken/internal/adapter/minimax"
	"github.com/rainhuang0220/whereToken/internal/adapter/openclaw"
	"github.com/rainhuang0220/whereToken/internal/adapter/opencode"
	"github.com/rainhuang0220/whereToken/internal/adapter/qoder"
	"github.com/rainhuang0220/whereToken/internal/adapter/qwen"
	"github.com/rainhuang0220/whereToken/internal/adapter/roo"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/adapter/trae"
	"github.com/rainhuang0220/whereToken/internal/adapter/zcode"
	"github.com/rainhuang0220/whereToken/internal/community"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/insight"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/profile"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
	"github.com/rainhuang0220/whereToken/internal/report"
)

type Result struct {
	// Failure is a non-sensitive reason the scan could not produce a usable
	// result. Consumers must not publish, sync or overwrite an earlier snapshot.
	Failure    string
	Summary    metric.Summary
	Roots      []adapter.SourceRoot
	Errors     []string
	Events     []event.UsageEvent
	Turns      []event.TurnEvent
	ScannedAt  time.Time
	Offline    bool
	Scanning   bool
	Deltas     []index.Delta
	Compare    *metric.Compare
	Community  *community.View
	Collection *publicprofile.CollectionEvidence

	CursorWindows []CursorWindowResult `json:"-"`

	// home is the scanned home, carried so buildSummaryJSON can seed the
	// portrait with the install identity. Unexported: it identifies the
	// machine, so it never enters the JSON. Struct copies keep it.
	home          adapter.Home
	cursorSubject string
}

// AccountStableIDs supplies sync's private hash inputs from the very scan
// that collected account usage. Never re-open a possibly changed session.
func (r Result) AccountStableIDs() map[string]string {
	if r.cursorSubject == "" {
		return nil
	}
	return map[string]string{"cursor": r.cursorSubject}
}

// PortraitSeed resolves the anonymous install identity that seeds the
// dashboard portrait. The default reads the community participant_id or
// creates ~/.config/wheretoken/install-id. It is a seam for tests and the
// demo generator (which pins "demo-v1"); an override must return a
// non-empty, PII-free string.
var PortraitSeed = profile.IdentityFor

// portraitSeed runs the seam and enforces its never-empty contract.
func portraitSeed(home adapter.Home) string {
	if PortraitSeed != nil {
		if seed := PortraitSeed(home); seed != "" {
			return seed
		}
	}
	return profile.FallbackSeed
}

const (
	ProgressReading = "reading"
	ProgressDone    = "done"
	ProgressError   = "error"
)

type Progress struct {
	Source string `json:"source"`
	Label  string `json:"label"`
	Index  int    `json:"index"`
	Total  int    `json:"total"`
	Status string `json:"status"`
}

func readingLabel(id string) string {
	return "正在读 " + metric.SourceLabel(id) + "…"
}

func (p Progress) DisplayLabel(ascii bool) string {
	if !ascii {
		return p.Label
	}
	return strings.ReplaceAll(p.Label, "…", "...")
}

func AllAdapters() []adapter.Adapter {
	return Adapters(false)
}

func Adapters(offline bool) []adapter.Adapter {
	return []adapter.Adapter{
		claude.Adapter{},
		kimi.Adapter{},
		grok.Adapter{},
		minimax.Adapter{},
		openclaw.Adapter{},
		opencode.Adapter{},
		codex.Adapter{},
		cursor.Adapter{Offline: offline},
		trae.Adapter{Offline: offline},
		gemini.Adapter{},
		qoder.Adapter{}, qwen.Adapter{},
		cline.Adapter{},
		roo.Adapter{},
		kilo.Adapter{},
		zcode.Adapter{},
	}
}

func CloudSkipped(adapters []adapter.Adapter) bool {
	for _, a := range adapters {
		switch v := a.(type) {
		case cursor.Adapter:
			if v.Offline {
				return true
			}
		case trae.Adapter:
			if v.Offline {
				return true
			}
		}
	}
	return false
}

func extraHomes() []adapter.Home {
	raw := strings.TrimSpace(os.Getenv("WHERETOKEN_EXTRA_ROOTS"))
	if raw == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == rune(os.PathListSeparator) || r == ','
	})
	var out []adapter.Home
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		out = append(out, testhome.New(p))
	}
	return out
}

func Run(home adapter.Home, adapters []adapter.Adapter) Result {
	return RunWithProgress(home, adapters, nil)
}

func RunWithProgress(home adapter.Home, adapters []adapter.Adapter, report func(Progress)) Result {
	return runWithProgress(home, adapters, report, nil)
}

// RunWithCollection records collection evidence only on the refresh path.
func RunWithCollection(home adapter.Home, adapters []adapter.Adapter, report func(Progress), now func() time.Time) Result {
	return runWithProgress(home, adapters, report, &collectionRun{at: now(), now: now})
}

// CollectLocal scans only local logs. Omit both cloud-capable adapters
// entirely, including their desktop login discovery paths.
func CollectLocal(home adapter.Home, now func() time.Time) Result {
	var local []adapter.Adapter
	for _, ad := range Adapters(true) {
		if ad.ID() != "cursor" && ad.ID() != "trae" {
			local = append(local, ad)
		}
	}
	run := &collectionRun{local: true, at: now(), now: now}
	res := runWithProgress(home, local, nil, run)
	if run.failed {
		res.Errors = append(res.Errors, "local ledger unavailable")
	}
	res.Offline = true
	return res
}

func Failed(reason string) Result {
	return Result{Failure: reason, Errors: []string{reason}}
}

// CheckStorage must run before any SQLite write, including first creation.
func CheckStorage(home adapter.Home) error {
	if home == nil {
		return errors.New("missing scan home")
	}
	path, err := ledger.PathFor(home)
	if err != nil {
		return errors.New("ledger location unavailable")
	}
	return index.CheckPaths(index.PathFor(home), path)
}

// Adapters still share index.Active and the incremental parse counters.
// Hold one lease from binding through unbinding, even with indexing disabled.
// Reject reentrant scans instead of blocking a progress callback on itself.
var scanLease sync.Mutex

func runWithProgress(home adapter.Home, adapters []adapter.Adapter, report func(Progress), collection *collectionRun) Result {
	if !scanLease.TryLock() {
		return Failed("scan already in progress")
	}
	defer scanLease.Unlock()
	if err := CheckStorage(home); err != nil {
		return Failed(err.Error())
	}
	ledgerFailed := false
	ledgerFailure := func() {
		ledgerFailed = true
		collection.ledgerFailure()
	}
	index.ResetDeltas()
	var st *index.Store
	if os.Getenv("WHERETOKEN_NO_INDEX") != "1" {
		opened, err := index.Open(index.PathFor(home))
		if err != nil {
			return Failed("scan index unavailable or unrecognized")
		}
		st = opened
		defer st.Close()
		defer index.Use(st)()
	}
	lg := attachLedger(home, st)
	if lg == nil && (os.Getenv("WHERETOKEN_NO_LEDGER") != "1" || collection != nil && collection.local) {
		return Failed("local ledger unavailable")
	}
	if lg != nil {
		defer lg.Close()
	}
	cursorSource := "cursor"
	var subject string
	adapters = prepareCursor(home, adapters, lg, &cursorSource, &subject)
	var events []event.UsageEvent
	var cursorWindows []cursor.CoverageWindow
	var cursorResults []CursorWindowResult
	var cursorExpected, cursorObserved bool
	var cursorCategory string
	var cursorLookback cursor.CoverageWindow
	var haveCursorLookback bool
	var complete []event.UsageEvent
	var turns []event.TurnEvent
	var roots []adapter.SourceRoot
	var errs []string
	var seenInfos []os.FileInfo
	seenPath := map[string]struct{}{}
	homes := append([]adapter.Home{home}, extraHomes()...)
	total := len(adapters)
	for i, a := range adapters {
		if report != nil {
			report(Progress{
				Source: a.ID(),
				Label:  readingLabel(a.ID()),
				Index:  i + 1,
				Total:  total,
				Status: ProgressReading,
			})
		}
		hadErr := false
		missing := 0
		emitted := 0
		rootCount := len(roots)
		for _, h := range homes {
			found := a.Discover(h)
			for _, root := range found {
				// Profile collection audits one Cursor account against the
				// primary discovered root. Extra source homes can contain
				// another copy or a different account's session.
				if c, ok := a.(cursor.Adapter); ok && c.Scheduled && len(roots) > rootCount {
					break
				}
				if _, ok := seenPath[root.Path]; ok {
					continue
				}
				st, statErr := os.Stat(root.Path)
				statMissing := false
				if statErr != nil {
					if os.IsNotExist(statErr) {
						statMissing = true
					} else {
						hadErr = true
						errs = append(errs, a.ID()+": source metadata unavailable")
					}
				} else {
					dup := false
					for _, prev := range seenInfos {
						if os.SameFile(prev, st) {
							dup = true
							break
						}
					}
					if dup {
						continue
					}
					seenInfos = append(seenInfos, st)
				}
				seenPath[root.Path] = struct{}{}
				var rootEvents []event.UsageEvent
				err := a.Parse(root, func(e event.UsageEvent) {
					events = append(events, e)
					rootEvents = append(rootEvents, e)
				}, func(te event.TurnEvent) {
					turns = append(turns, te)
				})
				if a.ID() == "cursor" {
					if w, ok := cursor.TakeLookback(root.Path); ok {
						cursorLookback = w
						haveCursorLookback = true
					}
					cursorWindows = append(cursorWindows, cursor.TakeAccountCoverage(root.Path)...)
					if c, ok := a.(cursor.Adapter); ok && lg != nil && !c.Offline && collection != nil {
						if metaErr := lg.SetMeta(cursor.LastAttemptMeta, cursor.AttemptReason(err, c.NoOSKeychain)); metaErr != nil {
							ledgerFailure()
						}
					}
					if collection != nil && err != nil {
						cursorCategory = cursor.CollectionFailure(err)
					}
				}
				if err != nil {
					hadErr = true
					errs = append(errs, a.ID()+": "+scanError(err))
					if !statMissing {
						roots = append(roots, root)
					}
				} else if statMissing && len(rootEvents) == 0 {
					missing++
				} else {
					complete = append(complete, rootEvents...)
					if a.ID() == "qoder" {
						// Credits prove activity, but do not certify token coverage.
						for _, e := range rootEvents {
							if e.Quality == event.QualityAuthoritative {
								emitted++
							}
						}
					} else {
						emitted += len(rootEvents)
					}
					roots = append(roots, root)
				}
			}
		}
		if collection != nil {
			if c, ok := a.(cursor.Adapter); ok {
				cursorExpected = cursorCollectionExpected(c, lg, cursorSource) || haveCursorLookback
				if c.Scheduled && lg == nil && (cursorExpected || len(roots) > rootCount) {
					cursorExpected = true
					cursorCategory = "LEDGER"
				} else if cursorExpected && len(roots) == rootCount {
					cursorCategory = "AUTH"
				}
			} else {
				rootsFound := len(roots) - rootCount
				category := ""
				switch {
				case hadErr:
					category = "LOCAL_READ"
				case rootsFound == 0 && missing > 0:
					category = "ABSENT"
					rootsFound = missing
				case rootsFound > 0 && emitted == 0:
					category = "NO_EVENTS"
				}
				collection.add(a.ID(), rootsFound, category)
			}
		}
		if report != nil {
			st := ProgressDone
			if hadErr {
				st = ProgressError
			}
			report(Progress{
				Source: a.ID(),
				Label:  readingLabel(a.ID()),
				Index:  i + 1,
				Total:  total,
				Status: st,
			})
		}
	}
	if errs == nil {
		errs = []string{}
	}
	if lg != nil {
		// Commit after the adapters return so a parser that does not use the
		// scan index still persists. Commit is idempotent with the per-file
		// commit inside index.put. Unseen then adds facts whose source file
		// was not in this scan. Provider API authority suppresses that source.
		if err := lg.CommitUsage(events); err != nil {
			ledgerFailure()
		}
		if err := lg.ReconcileCodex(events, true); err != nil {
			errs = append(errs, "codex: LEDGER")
			ledgerFailure()
		}
		if len(cursorWindows) > 0 {
			store := cursorSource
			if store == "" {
				store = "cursor"
			}
			ranges := make([]ledger.DayRange, 0, len(cursorWindows))
			var rejected []ledger.DayRange
			for _, w := range cursorWindows {
				r := ledger.DayRange{From: w.From, To: w.To}
				windowEvents := cursorWindowEvents(events, w)
				var err error
				if w.Audit.Validation == "ok" || w.Audit.Validation == "open" {
					err = lg.NoteAuditedWindow(store, ledger.WindowAudit{
						From: w.From, To: w.To,
						Declared: w.Audit.Declared, RawRows: w.Audit.RawRows,
						Deduped: w.Audit.Deduped, Days: w.Audit.Days,
						Miss: w.Audit.Miss, CacheRead: w.Audit.CacheRead,
						CacheCreate: w.Audit.CacheCreate, Output: w.Audit.Output,
						Validation: w.Audit.Validation,
					}, observedAt(collection), windowEvents)
					cursorObserved = cursorObserved || err == nil
				} else {
					err = lg.NoteCoveredWindow(store, w.From, w.To, windowEvents)
				}
				result := cursorWindowResult(w, err)
				if collection != nil {
					cursorResults = append(cursorResults, result)
				}
				if err == nil {
					ranges = append(ranges, r)
					continue
				}
				rejected = append(rejected, r)
				if cursorCategory != "RECONCILIATION" {
					cursorCategory = result.Category
				}
			}
			if len(rejected) > 0 {
				errs = append(errs, "cursor: "+cursorCategory)
				events = withoutRejectedCursorWindows(events, rejected)
			}
			if err := lg.NoteAPI(withoutCursorProviderAPI(events)); err != nil {
				ledgerFailure()
			}
			var extra []event.UsageEvent
			var extraErr error
			if haveCursorLookback {
				extra, extraErr = lg.AccountSupplement(store, ledger.DayRange{
					From: cursorLookback.From,
					To:   cursorLookback.To,
				}, ranges, events)
			} else {
				extra, extraErr = lg.DaysOutside(store, ranges, events)
			}
			if extraErr != nil {
				ledgerFailure()
			} else if len(extra) > 0 {
				addCursorRetainedTotals(cursorResults, extra)
				if store != "cursor" {
					for i := range extra {
						extra[i].Source = "cursor"
					}
				}
				events = append(events, extra...)
			}
		} else {
			if err := lg.NoteAPI(events); err != nil {
				ledgerFailure()
			}
		}
		// complete is the successful rereads only. A parse error must not
		// omit facts that this scan did not see.
		if err := lg.NoteComplete(complete); err != nil {
			ledgerFailure()
		}
		// A Cursor-only refresh has not looked for Grok ancestry. Defer new
		// corrections until Grok is selected, even if it discovers no roots.
		if slices.ContainsFunc(adapters, func(ad adapter.Adapter) bool { return ad.ID() == "grok" }) {
			links := map[string]string{}
			for _, root := range roots {
				if root.ID == "grok" {
					for child, parent := range grok.ResumeLinks(root.Path) {
						if old, ok := links[child]; ok && old != parent {
							parent = child
						}
						links[child] = parent
					}
				}
			}
			if _, _, err := lg.ReconcileGrok(links); err != nil {
				ledgerFailure()
				errs = append(errs, "grok: resume reconciliation failed")
			}
		}
		if extra, err := lg.Unseen(events); err != nil {
			ledgerFailure()
		} else {
			events = append(events, extra...)
		}
		if visible, err := lg.WithoutGrokReplays(events); err == nil {
			events = visible
		} else {
			ledgerFailure()
			errs = append(errs, "grok: corrections unavailable")
		}
	}
	var pending int
	events, pending = codex.Visible(events)
	if lg != nil {
		if held, err := lg.CodexPending(); err != nil {
			ledgerFailure()
		} else if held {
			pending++
		}
	}
	if pending > 0 {
		errs = append(errs, codex.MixedWarning)
	}
	if ledgerFailed {
		return Failed("local ledger update failed")
	}
	now := time.Now()
	if collection != nil {
		now = collection.now()
	}
	sum := metric.AggregateAt(events, turns, now, time.Local)
	fillMissingSources(&sum, roots, errs, events)
	return Result{
		Summary:       sum,
		Roots:         roots,
		Errors:        errs,
		Events:        events,
		Turns:         turns,
		ScannedAt:     now,
		Collection:    collection.finish(lg, cursorSource, cursorCategory, cursorExpected, cursorObserved),
		CursorWindows: cursorResults,
		Deltas:        index.Deltas(),
		home:          home,
		cursorSubject: subject,
	}
}

func scanError(err error) string {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return "source read failed"
	}
	return report.Redact(err.Error())
}

func prepareCursor(home adapter.Home, adapters []adapter.Adapter, lg *ledger.Ledger, cursorSource, accepted *string) []adapter.Adapter {
	out := make([]adapter.Adapter, len(adapters))
	copy(out, adapters)
	for i, item := range out {
		c, ok := item.(cursor.Adapter)
		if !ok {
			continue
		}
		if c.ConsentPath == "" {
			c.ConsentPath = cursor.ConsentPath(home)
		}
		c.AllowPrompt = false
		if c.Scheduled && lg == nil {
			// Account rows require an available ledger for identity binding.
			// Keep local facts and turns available if that store fails.
			c.Offline = true
			c.NoOSKeychain = true
		}
		if lg != nil && len(c.Covered) == 0 {
			source := "cursor"
			prev, _ := lg.Meta(cursor.AccountSubjectMeta)
			decision, _ := lg.Meta(cursor.HistoryDecisionMeta)
			who, _ := lg.Meta(cursor.HistoryDecisionSubjectMeta)
			// A declined account keeps its own finished windows. Those windows
			// must not be treated as coverage of the old unbound chain.
			if prev == "" && decision == cursor.HistoryDeclined && who != "" {
				source = cursor.AccountNamespace(who)
			}
			if c.Scheduled {
				c.Covered = closedCursorWindows(lg, source)
			} else if ranges, err := lg.CoveredRanges(source); err == nil {
				for _, r := range ranges {
					c.Covered = append(c.Covered, cursor.CoverageWindow{From: r.From, To: r.To})
				}
			}
		}
		if lg != nil && c.ProtectedThrough == "" {
			// The old snapshot belongs to the current account only after an
			// explicit confirmed link. A declined account lives in its own
			// namespace and must not inherit another account's cutoff.
			if current, err := lg.Meta(cursor.AccountSubjectMeta); err == nil && current != "" {
				if last, err := lg.VerifiedSnapshotLastDay("cursor"); err == nil {
					c.ProtectedThrough = last
				}
			}
		}
		if c.AccountOnly && lg != nil && c.ObserveQuota == nil {
			c.ObserveQuota = func(key string, value float64, stamp time.Time) {
				if cursorSource != nil && *cursorSource == "cursor" {
					_ = lg.SetMeta(key, fmt.Sprintf("%s %.4f", stamp.UTC().Format(time.RFC3339), value))
				}
			}
		}
		if c.AcceptSubject == nil && lg != nil {
			bound := lg
			c.AcceptSubject = func(sub string) error {
				prev, err := bound.Meta(cursor.AccountSubjectMeta)
				if err != nil {
					return err
				}
				if prev == "" {
					has, err := bound.HasObservation("cursor")
					if err != nil {
						return err
					}
					if has {
						decision, err := bound.Meta(cursor.HistoryDecisionMeta)
						if err != nil {
							return err
						}
						who, err := bound.Meta(cursor.HistoryDecisionSubjectMeta)
						if err != nil {
							return err
						}
						if decision == cursor.HistoryDeclined && who != "" && who == sub {
							if cursorSource != nil {
								*cursorSource = cursor.AccountNamespace(sub)
							}
							return nil
						}
						return cursor.UnboundHistoryError()
					}
					if sub == "" {
						return nil
					}
					return bound.SetMeta(cursor.AccountSubjectMeta, sub)
				}
				if sub == "" {
					return nil
				}
				if prev != sub {
					return cursor.AccountMismatchError()
				}
				return nil
			}
		}
		accept := c.AcceptSubject
		c.AcceptSubject = func(sub string) error {
			if *accepted != "" && sub != *accepted {
				return cursor.AccountMismatchError()
			}
			if accept != nil {
				if err := accept(sub); err != nil {
					return err
				}
			}
			*accepted = sub
			return nil
		}
		out[i] = c
	}
	return out
}

func cursorWindowEvents(events []event.UsageEvent, w cursor.CoverageWindow) []event.UsageEvent {
	var out []event.UsageEvent
	for _, e := range events {
		if e.Source != "cursor" || e.Derivation != event.DeriveProviderAPI || e.Timestamp.IsZero() {
			continue
		}
		day := e.Timestamp.UTC().Format("2006-01-02")
		if day >= w.From && day <= w.To {
			out = append(out, e)
		}
	}
	return out
}

func withoutCursorProviderAPI(events []event.UsageEvent) []event.UsageEvent {
	out := make([]event.UsageEvent, 0, len(events))
	for _, e := range events {
		if e.Source == "cursor" && e.Derivation == event.DeriveProviderAPI {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ResetIndex is called with the CLI scan lock held. The first run after
// upgrading may be a rebuild, before any ordinary scan imported the cache.
func ResetIndex(home adapter.Home) error {
	if !scanLease.TryLock() {
		return errors.New("scan already in progress")
	}
	defer scanLease.Unlock()
	if err := CheckStorage(home); err != nil {
		return err
	}
	return index.WipeAfter(index.PathFor(home), func(st *index.Store) error {
		lg := attachLedger(home, st)
		if lg == nil {
			return errors.New("cannot preserve scan history")
		}
		return lg.Close()
	})
}

func attachLedger(home adapter.Home, st *index.Store) *ledger.Ledger {
	if home == nil || os.Getenv("WHERETOKEN_NO_LEDGER") == "1" {
		return nil
	}
	p, err := ledger.PathFor(home)
	if err != nil {
		return nil
	}
	lg, err := ledger.Open(p)
	if err != nil {
		return nil
	}
	if st != nil && !lg.Imported() {
		// A failed import leaves the ledger unmarked. The next scan retries.
		// The scan cache is not deleted.
		if err := importIndexIntoLedger(home, st, lg); err != nil {
			_ = lg.Close()
			return nil
		}
	}
	if st != nil {
		versioned, err := lg.Meta(ledger.CodexIndexV4)
		if err == nil && versioned == "" {
			var cached []event.UsageEvent
			cached, _, err = st.ExportUsage(codex.SkipCachedRollout(home))
			if err == nil {
				err = lg.MigrateCodexIndex(cached)
			}
		}
		if err != nil {
			_ = lg.Close()
			return nil
		}
		st.SetFacts(lg)
	}
	return lg
}

func importIndexIntoLedger(home adapter.Home, st *index.Store, lg *ledger.Ledger) error {
	dir := filepath.Join(filepath.Dir(lg.Path()), "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	dest := filepath.Join(dir, fmt.Sprintf("index-pre-import-%d.db", time.Now().UnixNano()))
	if err := st.BackupTo(dest); err != nil {
		return err
	}
	evs, gaps, err := st.ExportUsage(codex.SkipCachedRollout(home))
	if err != nil {
		return err
	}
	return lg.Import(evs, gaps)
}

func fillMissingSources(sum *metric.Summary, roots []adapter.SourceRoot, errs []string, events []event.UsageEvent) {
	seen := map[string]struct{}{}
	for _, e := range events {
		seen[e.Source] = struct{}{}
	}
	for _, root := range roots {
		if _, ok := seen[root.ID]; ok {
			continue
		}
		already := false
		for _, s := range sum.BySource {
			if s.ID == root.ID {
				already = true
				break
			}
		}
		if already {
			continue
		}
		q := event.QualityAbsent
		for _, msg := range errs {
			if strings.HasPrefix(msg, root.ID+": ") {
				q = event.QualityDegraded
				break
			}
		}
		sum.BySource = append(sum.BySource, metric.Slice{
			ID:      root.ID,
			Label:   metric.SourceLabel(root.ID),
			Quality: q,
		})
	}
}

// ApplyWindow returns a copy of r whose events, turns, and summary are limited
// to w. The original scan (and index) is not re-run.
func ApplyWindow(r Result, w metric.Window, loc *time.Location) Result {
	if w.IsAll() {
		return r
	}
	return windowed(r, metric.CanonicalEvents(r.Events), w, loc, false)
}

func windowed(r Result, rows metric.Requests, w metric.Window, loc *time.Location, projection bool) Result {
	evs := rows.In(w, loc)
	var turns []event.TurnEvent
	for _, t := range r.Turns {
		if w.Contains(t.Timestamp, loc) {
			turns = append(turns, t)
		}
	}
	out := r
	if r.Community != nil {
		v := *r.Community
		out.Community = &v
	}
	out.Events = evs
	out.Turns = turns
	now := r.ScannedAt
	if now.IsZero() {
		now = time.Now()
	}
	aggregate := evs.AggregateAt
	if projection {
		aggregate = evs.ProjectionAt
	}
	sum := aggregate(turns, now, loc)
	// Presence is all-time: a source that has history must not become
	// "absent" just because this window is empty.
	fillMissingSources(&sum, r.Roots, r.Errors, r.Events)
	out.Summary = sum
	return out
}

// WindowWithComparison normalizes the stream once for both adjacent periods.
func WindowWithComparison(full Result, w metric.Window, loc *time.Location) Result {
	if w.IsAll() {
		return full
	}
	rows := metric.CanonicalEvents(full.Events)
	cur := windowed(full, rows, w, loc, false)
	if w.Bounded() {
		prev := windowed(full, rows, w.Previous(), loc, true)
		c := metric.NewCompare(cur.Summary, prev.Summary)
		cur.Compare = &c
	}
	return cur
}
func CompareWindows(full Result, w metric.Window, loc *time.Location) *metric.Compare {
	if !w.Bounded() {
		return nil
	}
	return WindowWithComparison(full, w, loc).Compare
}

func FormatDeltas(ds []index.Delta) string {
	if len(ds) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Scanning usage data...\n\n")
	for _, d := range ds {
		extra := ""
		if d.Mode != index.ModeUnchanged && d.Added > 0 {
			extra = "+" + strconv.Itoa(d.Added)
		}
		b.WriteString(pad(metric.SourceLabel(d.Source), 16))
		b.WriteString(pad(d.Mode, 14))
		b.WriteString(extra)
		b.WriteByte('\n')
	}
	return b.String()
}

func pad(s string, n int) string {
	if len(s) >= n {
		return s + " "
	}
	return s + strings.Repeat(" ", n-len(s))
}

type sourceVendorView struct {
	StandardTierTokens int64 `json:"standard_fallback_tokens,omitempty"`
	LongTierTokens     int64 `json:"long_tier_tokens,omitempty"`

	Source         string   `json:"source"`
	Vendor         string   `json:"vendor"`
	SourceLabel    string   `json:"source_label"`
	VendorLabel    string   `json:"vendor_label"`
	Miss           int64    `json:"miss"`
	CacheRead      int64    `json:"cache_read"`
	CacheCreate    int64    `json:"cache_create"`
	Output         int64    `json:"output"`
	Total          int64    `json:"total"`
	MissM          string   `json:"miss_m"`
	CacheReadM     string   `json:"cache_read_m"`
	CacheCreateM   string   `json:"cache_create_m"`
	OutputM        string   `json:"output_m"`
	TotalM         string   `json:"total_m"`
	Requests       int64    `json:"requests"`
	Quality        string   `json:"quality"`
	PricedTokens   int64    `json:"priced_tokens"`
	CostCoverage   *float64 `json:"cost_coverage_pct,omitempty"`
	UnpricedTokens int64    `json:"unpriced_tokens,omitempty"`
	CostStatus     string   `json:"cost_status,omitempty"`
	CostUSD        string   `json:"cost_usd,omitempty"`
}

type drillJSON struct {
	All      metric.DrillTablesView            `json:"all"`
	BySource map[string]metric.DrillTablesView `json:"by_source"`
	ByVendor map[string]metric.DrillTablesView `json:"by_vendor"`
}

type summaryJSON struct {
	ScannedAt      string             `json:"scanned_at,omitempty"`
	All            metric.SliceView   `json:"all"`
	BySource       []metric.SliceView `json:"by_source"`
	ByVendor       []metric.SliceView `json:"by_vendor"`
	BySourceVendor []sourceVendorView `json:"by_source_vendor"`
	ByModel        []metric.ModelView `json:"by_model,omitempty"`
	Calendar       metric.Calendar    `json:"calendar"`
	Drill          drillJSON          `json:"drill"`
	Errors         []string           `json:"errors"`
	Offline        bool               `json:"offline,omitempty"`
	Scanning       bool               `json:"scanning,omitempty"`
	Scan           []scanDeltaJSON    `json:"scan,omitempty"`
	Why            []whyJSON          `json:"why,omitempty"`
	Compare        *metric.Compare    `json:"compare,omitempty"`
	Insights       []insight.Line     `json:"insights,omitempty"`
	Evaluation     insight.Evaluation `json:"evaluation"`
	Portrait       profile.Portrait   `json:"portrait"`
	Community      *community.View    `json:"community,omitempty"`
}

type scanDeltaJSON struct {
	Source string `json:"source"`
	Label  string `json:"label"`
	Mode   string `json:"mode"`
	Added  int    `json:"added"`
}

type whyJSON struct {
	Source      string `json:"source"`
	Label       string `json:"label"`
	Records     int64  `json:"records"`
	Miss        int64  `json:"miss"`
	CacheRead   int64  `json:"cache_read"`
	CacheCreate int64  `json:"cache_create"`
	Output      int64  `json:"output"`
	Total       int64  `json:"total"`
	Quality     string `json:"quality"`
	Derivation  string `json:"derivation"`
}

// crossTokenText keeps a measured zero as 0.00 M. A degraded or absent
// zero is missing usage, so the cell says 不可用 instead of a fake measurement.
func crossTokenText(n int64, q event.Quality, total int64) string {
	if q == event.QualityAbsent || (q == event.QualityDegraded && total == 0) {
		return "不可用"
	}
	return metric.FormatM(n)
}

func viewWithError(s metric.Slice, errs []string) metric.SliceView {
	v := metric.View(s)
	prefix := s.ID + ": "
	for _, msg := range errs {
		msg = report.Redact(msg)
		if strings.HasPrefix(msg, prefix) {
			v.Error = strings.TrimPrefix(msg, prefix)
			break
		}
	}
	return v
}

func redactErrors(errs []string) []string {
	if errs == nil {
		return []string{}
	}
	out := make([]string, len(errs))
	for i, e := range errs {
		out[i] = report.Redact(e)
	}
	return out
}

func buildSummaryJSON(r Result) summaryJSON {
	out := summaryJSON{
		All:      metric.View(r.Summary.All),
		Calendar: r.Summary.Calendar,
		Drill: drillJSON{
			All:      metric.ViewDrill(r.Summary.DrillAll),
			BySource: map[string]metric.DrillTablesView{},
			ByVendor: map[string]metric.DrillTablesView{},
		},
		Errors:     redactErrors(r.Errors),
		Offline:    r.Offline,
		Scanning:   r.Scanning,
		Compare:    r.Compare,
		Insights:   insight.Lines(r.Summary),
		Evaluation: insight.Evaluate(r.Summary),
		Portrait:   profile.Evaluate(r.Summary, portraitSeed(r.home)),
		Community:  r.Community,
	}
	if r.Community != nil {
		v := *r.Community
		v.Today = community.SanitizeStanding(v.Today)
		v.All = community.SanitizeStanding(v.All)
		// The community block stays for API compat, but the dashboard no
		// longer surfaces rank lines: no AppendStanding into insights.
		out.Community = &v
	}
	if !r.ScannedAt.IsZero() {
		out.ScannedAt = r.ScannedAt.Format(time.RFC3339)
	}
	if out.Errors == nil {
		out.Errors = []string{}
	}
	for _, s := range r.Summary.BySource {
		out.BySource = append(out.BySource, viewWithError(s, r.Errors))
	}
	for _, s := range r.Summary.ByVendor {
		out.ByVendor = append(out.ByVendor, viewWithError(s, r.Errors))
	}
	if out.BySource == nil {
		out.BySource = []metric.SliceView{}
	}
	if out.ByVendor == nil {
		out.ByVendor = []metric.SliceView{}
	}
	for _, s := range r.Summary.BySourceVendor {
		total := s.Total()
		row := sourceVendorView{
			Source:             s.Source,
			Vendor:             s.Vendor,
			SourceLabel:        s.SourceLabel,
			VendorLabel:        s.VendorLabel,
			Miss:               s.Miss,
			CacheRead:          s.CacheRead,
			CacheCreate:        s.CacheCreate,
			Output:             s.Output,
			Total:              total,
			MissM:              crossTokenText(s.Miss, s.Quality, total),
			CacheReadM:         crossTokenText(s.CacheRead, s.Quality, total),
			CacheCreateM:       crossTokenText(s.CacheCreate, s.Quality, total),
			OutputM:            crossTokenText(s.Output, s.Quality, total),
			TotalM:             crossTokenText(total, s.Quality, total),
			Requests:           s.Requests,
			Quality:            string(s.Quality),
			StandardTierTokens: s.StandardTierTokens, LongTierTokens: s.LongTierTokens,
			PricedTokens: s.PricedTokens, UnpricedTokens: s.UnpricedTokens, CostCoverage: metric.CostCoverage(s.PricedTokens, s.Total()),
			CostStatus: s.CostStatus,
			CostUSD:    metric.FormatCostUSD(s.CostStatus, s.CostMicro),
		}
		out.BySourceVendor = append(out.BySourceVendor, row)
	}
	if out.BySourceVendor == nil {
		out.BySourceVendor = []sourceVendorView{}
	}
	for _, m := range r.Summary.ByModel {
		out.ByModel = append(out.ByModel, metric.ViewModel(m))
	}
	for id, pack := range r.Summary.DrillBySource {
		out.Drill.BySource[id] = metric.ViewDrill(pack)
	}
	for id, pack := range r.Summary.DrillByVendor {
		out.Drill.ByVendor[id] = metric.ViewDrill(pack)
	}
	for _, d := range r.Deltas {
		out.Scan = append(out.Scan, scanDeltaJSON{
			Source: d.Source,
			Label:  metric.SourceLabel(d.Source),
			Mode:   d.Mode,
			Added:  d.Added,
		})
	}
	for _, s := range r.Summary.BySource {
		out.Why = append(out.Why, whyJSON{
			Source:      s.ID,
			Label:       s.Label,
			Records:     s.Records,
			Miss:        s.Miss,
			CacheRead:   s.CacheRead,
			CacheCreate: s.CacheCreate,
			Output:      s.Output,
			Total:       s.Total(),
			Quality:     string(s.Quality),
			Derivation:  s.Derivation,
		})
	}
	return out
}

func MarshalSummary(r Result) ([]byte, error) {
	return json.Marshal(buildSummaryJSON(r))
}

func EncodeSummary(w io.Writer, r Result) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(buildSummaryJSON(r))
}
