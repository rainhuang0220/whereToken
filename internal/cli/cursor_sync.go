package cli

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/cursor"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

var errCursorPreview = errors.New("Cursor history changed or could not be verified. Run wheretoken cursor sync --dry-run again")

// This explicit command never invokes a provider, other adapters, community,
// or the public profile. Only previously confirmed account observations enter
// the transaction. Hosted checks the paired source and matching account hash.
func (a *App) cursorSync(home adapter.Home, f Flags) error {
	if f.Reconcile != "plan" && f.Reconcile != "apply" {
		return errCursorPreview
	}
	release, ok, err := proclock.TryLock(a.scanLockPath(home))
	if err != nil || !ok {
		return errors.New("scan busy")
	}
	defer release()
	path, err := ledger.PathFor(home)
	if err != nil {
		return errCursorPreview
	}
	lg, err := ledger.OpenReadOnly(path)
	if err != nil {
		return errCursorPreview
	}
	subject, events, err := confirmedCursorRows(lg)
	lg.Close()
	if err != nil {
		return err
	}
	pair, err := a.syncCreds(home)
	if err != nil {
		return err
	}
	key, err := base64.RawURLEncoding.DecodeString(pair.HMAC)
	if err != nil {
		return errCursorPreview
	}
	now := a.Now()
	in := syncagg.ReconcileRequest{CursorHistory: true, Action: "plan"}
	revision := now.Unix()
	if f.Reconcile == "apply" {
		in, err = a.loadReview(home, f.PlanID, pair.DeviceID)
		if err != nil || in.CursorSource() == "" || in.Batch.Timezone != a.Loc.String() {
			return errCursorPreview
		}
		revision = in.Batch.DailyModelUsage[0].Revision
	}
	b, err := syncagg.Build(syncagg.BuildInput{
		DeviceID: pair.DeviceID, Timezone: a.Loc.String(), Loc: a.Loc, UserHashKey: key,
		AccountStableID: map[string]string{"cursor": subject}, Revision: revision, GeneratedAt: now,
		IdempotencyKey: "cursor-" + strconv.FormatInt(now.UnixNano(), 10), ClientVersion: a.Version, Events: events,
	})
	if err != nil || b.Validate() != nil {
		return errCursorPreview
	}
	if in.Action == "plan" {
		in.Batch = b
	} else if !slices.Equal(in.Batch.DailyModelUsage, b.DailyModelUsage) {
		return errCursorPreview
	}
	if in.CursorSource() == "" {
		return errCursorPreview
	}
	result, err := a.requestReview(home, pair, in)
	if err != nil {
		return fmt.Errorf("Cursor history review failed. Check the account, source and Hosted version. %w", err)
	}
	var prefix []event.UsageEvent
	var pushDays, pullDays int
	var up, down int64
	total := func(rows []syncagg.DailyModel) int64 {
		var n int64
		for _, r := range rows {
			n += r.Miss + r.CacheRead + r.CacheCreate + r.Output
		}
		return n
	}
	for _, c := range result.Changes {
		if c.Reason == "cursor_push" {
			pushDays++
			up += total(c.After) - total(c.Before)
			continue
		}
		if c.Reason != "cursor_prefix" {
			return errCursorPreview
		}
		pullDays++
		down += total(c.Before)
		prefix, err = appendCursorPrefix(prefix, c.Before, a.Loc)
		if err != nil {
			return err
		}
	}
	fmt.Fprintf(a.Stdout, "Cursor confirmed tokens=%d upload_days=%d upload_tokens=%d restore_days=%d restore_tokens=%d\n", total(b.DailyModelUsage), pushDays, up, pullDays, down)
	switch result.Status {
	case "unchanged":
		fmt.Fprintln(a.Stdout, "Cursor account history matches. Coverage gaps remain unknown.")
	case "ready":
		if len(prefix) > 0 {
			read, err := ledger.OpenReadOnly(path)
			if err != nil {
				return errCursorPreview
			}
			err = read.ValidateCursorPrefix(subject, prefix, now)
			read.Close()
			if err != nil {
				return errors.New("older Cursor days overlap existing evidence or cannot be restored. No changes applied")
			}
		}
		if err := a.saveReview(home, result, in); err != nil {
			return errCursorPreview
		}
		a.printReview(result)
		fmt.Fprintf(a.Stdout, "To confirm, run wheretoken cursor sync --apply %s\n", result.PlanID)
	case "applied":
		if len(prefix) > 0 {
			store, err := ledger.Open(path)
			if err != nil {
				return errCursorPreview
			}
			defer store.Close()
			if err = store.RestoreCursorPrefix(subject, prefix, now); err != nil {
				return errors.New("Hosted confirmed. Local prefix not restored. Keep the ledger and repeat the private preview")
			}
		}
		fmt.Fprintln(a.Stdout, "Applied private Cursor history. Verify with wheretoken cursor sync --dry-run.")
	default:
		return errCursorPreview
	}
	return nil
}

func confirmedCursorRows(lg *ledger.Ledger) (string, []event.UsageEvent, error) {
	sub, e1 := lg.Meta(cursor.AccountSubjectMeta)
	decision, e2 := lg.Meta(cursor.HistoryDecisionMeta)
	who, e3 := lg.Meta(cursor.HistoryDecisionSubjectMeta)
	if e1 != nil || e2 != nil || e3 != nil || sub == "" || who != sub || decision != cursor.HistoryConfirmed {
		return "", nil, errors.New("explicitly confirmed Cursor history required")
	}
	events, ok, err := lg.ChainedRetainedEvents("cursor")
	if err != nil || !ok {
		return "", nil, errCursorPreview
	}
	return sub, events, nil
}

func appendCursorPrefix(prefix []event.UsageEvent, rows []syncagg.DailyModel, loc *time.Location) ([]event.UsageEvent, error) {
	for _, r := range rows {
		day, err := time.ParseInLocation(time.DateOnly+" 15:04", r.Date+" 12:00", loc)
		if err != nil {
			return nil, errCursorPreview
		}
		prefix = append(prefix, event.UsageEvent{Source: "cursor", Timestamp: day, Model: r.Model, Vendor: r.Vendor, SkipRequest: true, Derivation: event.DeriveRetained, Quality: event.QualityDegraded, Provenance: "hosted_history", Miss: r.Miss, CacheRead: r.CacheRead, CacheCreate: r.CacheCreate, Output: r.Output})
	}
	return prefix, nil
}
