package cli

import (
	"encoding/base64"
	"errors"
	"slices"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

var errPrivateRepair = errors.New("private history could not be verified")

// repairPrivateSource receives a complete source after a bound inventory
// comparison. Each request rechecks the pairing, and requestReview verifies
// the exact rows and revisions committed to by the plan. Keep the scan lock
// across the final checks and bounded exchange, as for manual corrections.
func (a *App) repairPrivateSource(h adapter.Home, pair credstore.Pairing, b syncagg.Batch, version string, unchanged func() bool) (string, error) {
	key, err := base64.RawURLEncoding.DecodeString(pair.HMAC)
	if err != nil || len(key) != syncagg.HashKeySize || b.DeviceID != pair.DeviceID || a.Loc == nil ||
		b.Timezone != a.Loc.String() || !validRepairSource(b, key) || !syncagg.ValidReviewID(version) || unchanged == nil {
		return "", errPrivateRepair
	}
	release, ok, err := proclock.TryLock(a.scanLockPath(h))
	if err != nil || !ok {
		return "", errPrivateRepair
	}
	defer release()
	binding, err := a.readUsageBinding(h, pair, a.hostedBase())
	if err != nil || binding == "" || !unchanged() {
		return "", errPrivateRepair
	}
	first := b.DailyModelUsage[0]
	in := syncagg.ReconcileRequest{InventoryVersion: version, Action: "plan", Batch: b, CursorHistory: first.SourceScope == syncagg.ScopeAccountGlobal}
	var active map[string]syncagg.CodexProof
	var subject, path string
	if in.CursorHistory {
		path, err = ledger.PathFor(h)
		if err != nil || in.CursorSource() == "" {
			return "", errPrivateRepair
		}
		subject, err = a.verifyRepairCursor(path, b, key)
		if err != nil {
			return "", errPrivateRepair
		}
	} else if first.Tool == "codex" {
		active, err = a.activeCodexProofs(h, b, true)
		if err != nil {
			return "", errPrivateRepair
		}
		in.Batch.CodexReceipts = activeReceipts(active)
		if len(b.CodexReceipts) > 0 && !slices.Equal(b.CodexReceipts, in.Batch.CodexReceipts) {
			return "", errPrivateRepair
		}
		seen := map[syncagg.CodexWithdrawal]bool{}
		for _, id := range in.Batch.CodexReceipts {
			if w := active[id].Withdrawal(); w.Revision > 0 && !seen[w] {
				in.Withdraw = append(in.Withdraw, w)
				seen[w] = true
			}
		}
	}

	plan, err := a.requestReview(h, pair, in)
	if err != nil {
		return "", errPrivateRepair
	}
	if plan.Status == "blocked" && len(active) > 0 {
		// Send only existing de-identified witnesses for the exact declining
		// rows on this device. An absent model alone proves nothing.
		in.Codex = bindCodexChanges(plan, active, key)
		if len(in.Codex) == 0 || !provableCodexReview(plan, in.Codex, key, b.DeviceID) || !unchanged() {
			return "", errPrivateRepair
		}
		plan, err = a.requestReview(h, pair, in)
		if err != nil {
			return "", errPrivateRepair
		}
	}
	if plan.Status != "ready" {
		return "", errPrivateRepair
	}
	prefix, err := a.checkPrivateChanges(plan, path, subject)
	if err != nil {
		return "", err
	}
	if first.Tool == "codex" {
		current, err := a.activeCodexProofs(h, b, true)
		if err != nil || checkActiveCorrections(in, current) != nil {
			return "", errPrivateRepair
		}
	}
	if !unchanged() {
		return "", errPrivateRepair
	}
	in.Action, in.PlanID = "apply", plan.PlanID
	if _, err = a.requestReview(h, pair, in); err != nil {
		return "", errPrivateRepair
	}
	if len(prefix) > 0 {
		// A logout may win immediately after Hosted commits. Retain the
		// receipt, but never import old account data under a new pairing.
		if !unchanged() {
			return plan.PlanID, errPrivateRepair
		}
		err = a.pairings(h).WithCurrent(pair, func() error {
			lg, err := ledger.Open(path)
			if err != nil {
				return err
			}
			defer lg.Close()
			return lg.RestoreCursorPrefix(subject, prefix, a.Now())
		})
		if err != nil {
			return plan.PlanID, errPrivateRepair
		}
	}
	return plan.PlanID, nil
}

// A verified interactive plan can still contain ambiguous changes that
// require a human. Reject the entire plan if any day fails this policy.
func (a *App) checkPrivateChanges(plan syncagg.ReconcileResult, path, subject string) ([]event.UsageEvent, error) {
	var prefix []event.UsageEvent
	var err error
	for _, c := range plan.Changes {
		switch c.Reason {
		case "model_rekey":
			if !losslessRekey(c) {
				return nil, errPrivateRepair
			}
		case "cursor_push", "codex_ledger_correction":
			// ReconcileResult.Verify checked CursorDay or ReviewCodex,
			// including the source hash, proof IDs and counter bindings.
			continue
		case "cursor_prefix":
			prefix, err = appendCursorPrefix(prefix, c.Before, a.Loc)
			if err != nil {
				return nil, errPrivateRepair
			}
		default:
			return nil, errPrivateRepair
		}
	}
	if len(prefix) > 0 {
		lg, err := ledger.OpenReadOnly(path)
		if err != nil {
			return nil, errPrivateRepair
		}
		err = lg.ValidateCursorPrefix(subject, prefix, a.Now())
		lg.Close()
		if err != nil {
			return nil, errPrivateRepair
		}
	}
	return prefix, nil
}

func validRepairSource(b syncagg.Batch, key []byte) bool {
	rows := b.DailyModelUsage
	if len(rows) == 0 || len(rows) > 20000 || len(b.Sources) != 0 || b.IdempotencyKey == "" || b.Validate() != nil || !syncagg.LocalSourcesMatch(rows, b.DeviceID, key) {
		return false
	}
	first := rows[0]
	if first.Tool != "codex" && len(b.CodexReceipts) > 0 {
		return false
	}
	for _, r := range rows {
		tokens := r.Miss > 0 || r.CacheRead > 0 || r.CacheCreate > 0 || r.Output > 0
		if r.Tool != first.Tool || r.SourceScope != first.SourceScope || r.SourceKeyHash != first.SourceKeyHash || r.Revision != first.Revision ||
			!tokens && r.Requests == 0 && r.UserTurns == 0 || tokens && r.Tool == "cursor" && r.SourceScope == syncagg.ScopeDeviceLocal {
			return false
		}
	}
	return true
}

// Compare all dates, including any missing from the proposed snapshot.
// Fresh and retained observations can label the same measurements differently.
func (a *App) verifyRepairCursor(path string, b syncagg.Batch, key []byte) (string, error) {
	lg, err := ledger.OpenReadOnly(path)
	if err != nil {
		return "", errPrivateRepair
	}
	defer lg.Close()
	subject, events, err := confirmedCursorRows(lg)
	if err != nil {
		return "", errPrivateRepair
	}
	verified, err := syncagg.Build(syncagg.BuildInput{
		DeviceID: b.DeviceID, Loc: a.Loc, Timezone: b.Timezone, UserHashKey: key,
		AccountStableID: map[string]string{"cursor": subject}, Revision: b.DailyModelUsage[0].Revision, Events: events,
	})
	if err != nil || syncagg.DayHash(verified.DailyModelUsage) != syncagg.DayHash(b.DailyModelUsage) {
		return "", errPrivateRepair
	}
	return subject, nil
}

// The interactive review permits matching day totals. Unattended relabeling
// must preserve every key that stayed, and the full multiset for renamed keys.
func losslessRekey(c syncagg.ReconcileChange) bool {
	if len(c.Before) != len(c.After) {
		return false
	}
	vector := func(r syncagg.DailyModel) [6]int64 {
		return [6]int64{r.Miss, r.CacheRead, r.CacheCreate, r.Output, r.Requests, r.UserTurns}
	}
	counts := map[[6]int64]int{}
	kept := map[[2]string][6]int64{}
	for _, r := range c.Before {
		v := vector(r)
		counts[v]++
		kept[[2]string{r.Vendor, r.Model}] = v
	}
	for _, r := range c.After {
		v := vector(r)
		if old, ok := kept[[2]string{r.Vendor, r.Model}]; ok && old != v {
			return false
		}
		counts[v]--
		if counts[v] < 0 {
			return false
		}
	}
	return true
}

// Do not disclose a counter witness when it cannot explain the decline.
// Hosted independently decides whether prior corrections have been consumed.
func provableCodexReview(plan syncagg.ReconcileResult, proofs []syncagg.CodexProof, key []byte, device string) bool {
	byDay := map[string][]syncagg.CodexProof{}
	for _, p := range proofs {
		byDay[p.Date] = append(byDay[p.Date], p)
	}
	for _, c := range plan.Changes {
		if c.Reason == "model_rekey" && losslessRekey(c) {
			continue
		}
		if c.Reason != "insufficient_evidence" || !syncagg.LocalSourcesMatch(c.Before, device, key) {
			return false
		}
		ps := byDay[c.Date]
		if syncagg.ReviewCodex(c.Before, c.After, ps, key) {
			continue
		}
		for i, p := range ps {
			ps[i].UsePrior = p.PriorID != ""
		}
		if !syncagg.ReviewCodex(c.Before, c.After, ps, key) {
			return false
		}
	}
	return true
}
