package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

type codexDayKey struct{ date, vendor, model string }

var errCorrectionLedger = errors.New("blocked: could not verify current Codex corrections. Check the local ledger")

// Only receipt identifiers accompany ordinary v1 sync. Counter witnesses
// are reserved for an explicit review of a particular Hosted reduction.
func (a *App) attachCorrectionReceipts(home adapter.Home, batch *syncagg.Batch) error {
	proofs, err := a.activeCodexProofs(home, *batch, false)
	if err != nil {
		return err
	}
	batch.CodexReceipts = activeReceipts(proofs)
	return nil
}

func activeReceipts(proofs map[string]syncagg.CodexProof) []string {
	var ids []string
	for id, p := range proofs {
		ids = append(ids, id)
		if p.PriorID != "" {
			ids = append(ids, p.PriorID)
		}
	}
	slices.Sort(ids)
	return ids
}

func hostedCorrectionID(local string) string {
	if local == "" {
		return ""
	}
	hash := sha256.Sum256([]byte("hosted-codex-v1/" + local))
	return hex.EncodeToString(hash[:])
}

func (a *App) activeCodexProofs(home adapter.Home, b syncagg.Batch, review bool) (map[string]syncagg.CodexProof, error) {
	rows := map[codexDayKey]syncagg.DailyModel{}
	for _, r := range b.DailyModelUsage {
		if r.Tool == "codex" && r.SourceScope == syncagg.ScopeDeviceLocal {
			rows[codexDayKey{r.Date, r.Vendor, r.Model}] = r
		}
	}
	if !review && len(rows) == 0 {
		return nil, nil
	}
	path, err := ledger.PathFor(home)
	if err != nil {
		return nil, errCorrectionLedger
	}
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, errCorrectionLedger
	}
	lg, err := ledger.OpenReadOnly(path)
	if err != nil {
		return nil, errCorrectionLedger
	}
	defer lg.Close()
	items, err := lg.ActiveCodexCorrections(a.Loc)
	if err != nil {
		return nil, errCorrectionLedger
	}
	if review {
		// Known active corrections without intact local evidence must not
		// masquerade as an empty Hosted diff.
		history, err := lg.MixedCorrections()
		if err != nil {
			return nil, errCorrectionLedger
		}
		valid := map[string]bool{}
		for _, item := range items {
			valid[item.ID] = true
		}
		for _, r := range history {
			if r.Active && !valid[r.ID] {
				return nil, errCorrectionLedger
			}
		}
	}
	proofs := map[string]syncagg.CodexProof{}
	for _, c := range items {
		r, ok := rows[codexDayKey{c.Date, c.Vendor, c.Model}]
		var withdraw int64
		if !ok {
			if !review {
				continue
			}
			at, err := time.Parse(time.RFC3339, b.GeneratedAt)
			if err != nil || c.Current != (ledger.CodexAmounts{}) || c.After != (ledger.CodexAmounts{}) || c.Reason != "codex-mixed-overlap" {
				return nil, errCorrectionLedger
			}
			withdraw = at.Unix()
		}
		v := c.Current
		if r.Miss != v.Miss || r.CacheRead != v.CacheRead || r.CacheCreate != v.CacheCreate || r.Output != v.Output || r.Requests != v.Requests {
			return nil, errCorrectionLedger
		}
		// Do not expose the ID accepted by the local undo command.
		id := hostedCorrectionID(c.ID)
		proofs[id] = syncagg.CodexProof{
			ID: id, Date: c.Date, Model: c.Model, Vendor: c.Vendor, Reason: c.Reason, WithdrawRevision: withdraw,
			FromVersion: c.FromVersion, ToVersion: c.ToVersion, Inclusive: c.Inclusive,
			Before: syncagg.CodexAmounts(c.Before), After: syncagg.CodexAmounts(c.After),
			Anchor: syncagg.CodexAmounts(c.Anchor), Standalone: syncagg.CodexAmounts(c.Standalone), NextTotal: syncagg.CodexAmounts(c.NextTotal),
			PriorID: hostedCorrectionID(c.PriorID), PriorBefore: syncagg.CodexAmounts(c.PriorBefore),
		}
	}
	return proofs, nil
}

// Bind only the witnesses needed for declining, existing device rows. A
// model that disappeared completely cannot be inferred to have zero usage.
func bindCodexChanges(first syncagg.ReconcileResult, active map[string]syncagg.CodexProof, key []byte) []syncagg.CodexProof {
	type pair struct{ old, next syncagg.DailyModel }
	changed := map[codexDayKey]pair{}
	for _, c := range first.Changes {
		if c.Tool != "codex" || c.Reason != "insufficient_evidence" {
			continue
		}
		prior := map[codexDayKey]syncagg.DailyModel{}
		for _, old := range c.Before {
			prior[codexDayKey{old.Date, old.Vendor, old.Model}] = old
		}
		for _, next := range c.After {
			k := codexDayKey{next.Date, next.Vendor, next.Model}
			old, ok := prior[k]
			delete(prior, k)
			if !ok || old.SourceKeyHash != next.SourceKeyHash || old.SourceScope != syncagg.ScopeDeviceLocal {
				continue
			}
			if next.Miss < old.Miss || next.CacheRead < old.CacheRead || next.CacheCreate < old.CacheCreate || next.Output < old.Output || next.Requests < old.Requests {
				changed[k] = pair{old, next}
			}
		}
		for k, old := range prior {
			changed[k] = pair{old: old}
		}
	}
	var selected []syncagg.CodexProof
	for _, proof := range active {
		if r, ok := changed[codexDayKey{proof.Date, proof.Vendor, proof.Model}]; ok && (r.next.Tool == "") == (proof.WithdrawRevision > 0) {
			proof.Bind(key, r.old, r.next)
			selected = append(selected, proof)
		}
	}
	slices.SortFunc(selected, func(a, b syncagg.CodexProof) int { return strings.Compare(a.ID, b.ID) })
	return selected
}

func checkActiveCorrections(req syncagg.ReconcileRequest, current map[string]syncagg.CodexProof) error {
	if !slices.Equal(req.Batch.CodexReceipts, activeReceipts(current)) {
		return errStalePlan
	}
	for _, proof := range req.Codex {
		proof.Binding = ""
		if current[proof.ID] != proof {
			return errStalePlan
		}
	}
	return nil
}
