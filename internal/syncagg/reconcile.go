package syncagg

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// ReconcileRequest uses the same sanitized batch as normal sync. Apply
// replays the exact dry-run input, not another scan. Undo needs only PlanID.
type ReconcileRequest struct {
	InventoryVersion string            `json:"inventory_version,omitempty"`
	CursorHistory    bool              `json:"cursor_history,omitempty"`
	Withdraw         []CodexWithdrawal `json:"withdraw,omitempty"`
	Codex            []CodexProof      `json:"codex,omitempty"`
	Action           string            `json:"action"`
	Batch            Batch             `json:"batch"`
	PlanID           string            `json:"plan_id,omitempty"`
}

type ReconcileResult struct {
	BatchHash string            `json:"batch_hash"`
	PlanID    string            `json:"plan_id"`
	Status    string            `json:"status"`
	Changes   []ReconcileChange `json:"changes"`
}

// Before and After name just the aggregate keys involved. Never send an
// account subject, device credential, transcript or filesystem path here.
type ReconcileChange struct {
	Codex  []CodexProof `json:"codex,omitempty"`
	Tool   string       `json:"tool"`
	Date   string       `json:"date"`
	Reason string       `json:"reason"`
	Before []DailyModel `json:"before"`
	After  []DailyModel `json:"after"`
}

// The wire types contain only JSON scalars and slices. Hash their canonical
// Go encodings, independently of whitespace or field order in HTTP bodies.
func reviewHash(v any) string {
	body, _ := json.Marshal(v)
	hash := sha256.Sum256(body)
	return hex.EncodeToString(hash[:])
}

func (req ReconcileRequest) ReviewHash() string {
	if req.InventoryVersion != "" {
		// Plan and apply share a digest. Keep the wire's omitempty rules
		// for optional proof lists, including an empty withdrawal list.
		req.Action, req.PlanID = "", ""
		return reviewHash([]any{"inventory-review-v1", req})
	}
	if req.CursorHistory {
		return reviewHash([]any{"cursor-history-v1", req.Batch})
	}
	if len(req.Codex) == 0 && len(req.Withdraw) == 0 {
		return req.Batch.ReviewHash()
	}
	return reviewHash([]any{"codex-reviewed-v1", req.Batch, req.Codex, req.Withdraw})
}

// CorrectionMap also validates the link between each submitted proof and the
// active revisions that accompanied the same batch.
func (req ReconcileRequest) CorrectionMap() (map[string]CodexProof, bool) {
	missing := map[CodexWithdrawal]bool{}
	for _, w := range req.Withdraw {
		if _, err := time.Parse(time.DateOnly, w.Date); err != nil || missing[w] || w.Revision < 1 || len(w.Vendor) > 32 || len(w.Model) > 128 {
			return nil, false
		}
		missing[w] = true
	}
	seen := map[string]bool{}
	m := make(map[string]CodexProof, len(req.Codex))
	for _, p := range req.Codex {
		if _, ok := slices.BinarySearch(req.Batch.CodexReceipts, p.ID); !ok || !p.consistent() || !ValidReviewID(p.Binding) {
			return nil, false
		}
		if p.WithdrawRevision != 0 && !missing[p.Withdrawal()] {
			return nil, false
		}
		if p.UsePrior || seen[p.ID] {
			return nil, false
		}
		seen[p.ID] = true
		if p.PriorID != "" {
			if _, ok := slices.BinarySearch(req.Batch.CodexReceipts, p.PriorID); !ok || seen[p.PriorID] {
				return nil, false
			}
			seen[p.PriorID] = true
		}
		m[p.ID] = p
	}
	return m, len(m) == len(req.Codex)
}

func (b Batch) ReviewHash() string            { return reviewHash(b) }
func (r ReconcileResult) ChangesHash() string { return reviewHash(r.Changes) }

// ReviewPlanID is a consistency check, never an authorization credential.
// Hashes let undo verify the reviewed rows without retaining a local batch,
// and apply verify the saved batch without storing a second copy of history.
func ReviewPlanID(deviceID, batchHash, changesHash string) string {
	return reviewHash([4]string{"usage-reconcile-v2", deviceID, batchHash, changesHash})
}

func (r ReconcileResult) ExpectedID(deviceID string) string {
	return ReviewPlanID(deviceID, r.BatchHash, r.ChangesHash())
}

func ValidReviewID(id string) bool {
	if len(id) != 64 || strings.ToLower(id) != id {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// LocalSourcesMatch also covers legacy local Cursor rows in a change
// whose proposed batch may contain only an account-global observation.
func LocalSourcesMatch(rows []DailyModel, deviceID string, userKey []byte) bool {
	local := map[string]string{}
	for _, r := range rows {
		if r.SourceScope == ScopeDeviceLocal {
			if local[r.Tool] == "" {
				hash, err := SourceKeyHash(userKey, r.Tool, r.SourceScope, deviceID)
				if err != nil {
					return false
				}
				local[r.Tool] = hash
			}
			if r.SourceKeyHash != local[r.Tool] {
				return false
			}
		}
	}
	return true
}

// Verify checks identity and semantics before displaying a change, saving a
// review or accepting a receipt. Ownership of stored rows is verified by
// Hosted, under lock. The client cannot infer it from daily amounts.
func (r ReconcileResult) Verify(req ReconcileRequest, deviceID string, userKey []byte) bool {
	if deviceID == "" || len(userKey) != HashKeySize || !ValidReviewID(r.BatchHash) || r.Changes == nil {
		return false
	}
	if req.Action != "undo" {
		if req.Batch.DeviceID != deviceID || req.Batch.Validate() != nil || req.ReviewHash() != r.BatchHash {
			return false
		}
	}
	source := req.CursorSource()
	if req.CursorHistory && source == "" {
		return false
	}
	first := "9999-12-31"
	for _, row := range req.Batch.DailyModelUsage {
		first = min(first, row.Date)
	}
	switch req.Action {
	case "plan":
		if req.PlanID != "" {
			return false
		}
		switch r.Status {
		case "unchanged":
			return r.PlanID == "" && len(r.Changes) == 0
		case "ready":
			if r.PlanID == "" {
				return false
			}
		case "blocked":
			if r.PlanID != "" {
				return false
			}
		default:
			return false
		}
	case "apply", "undo":
		if req.PlanID == "" || r.PlanID != req.PlanID || req.Action == "apply" && r.Status != "applied" || req.Action == "undo" && r.Status != "reverted" {
			return false
		}
	default:
		return false
	}
	if len(r.Changes) == 0 || r.Status != "blocked" && r.ExpectedID(deviceID) != r.PlanID {
		return false
	}
	type day struct{ tool, date string }
	groups := map[day][]DailyModel{}
	for _, row := range req.Batch.DailyModelUsage {
		k := day{row.Tool, row.Date}
		groups[k] = append(groups[k], row)
	}
	proofs, ok := req.CorrectionMap()
	if !ok {
		return false
	}
	blocked := false
	for i, c := range r.Changes {
		if i > 0 {
			prev := r.Changes[i-1]
			if prev.Date > c.Date || prev.Date == c.Date && prev.Tool >= c.Tool {
				return false
			}
		}
		if len(c.After) == 0 && !(c.Tool == "codex" && (c.Reason == "codex_ledger_correction" || c.Reason == "insufficient_evidence" && slices.ContainsFunc(req.Withdraw, func(w CodexWithdrawal) bool { return w.Date == c.Date }))) {
			return false
		}
		if len(c.Before) == 0 && c.Reason != "insufficient_evidence" && c.Reason != "cursor_push" {
			return false
		}
		for _, rows := range [][]DailyModel{c.Before, c.After} {
			b := Batch{SchemaVersion: SchemaVersion, DeviceID: deviceID, DailyModelUsage: rows}
			if b.Validate() != nil || c.Reason != "insufficient_evidence" && !LocalSourcesMatch(rows, deviceID, userKey) {
				return false
			}
			for _, row := range rows {
				if row.Date != c.Date || row.Tool != c.Tool {
					return false
				}
			}
		}
		submitted := groups[day{c.Tool, c.Date}]
		if len(c.Codex) > 0 && c.Reason != "codex_ledger_correction" {
			return false
		}
		if req.CursorHistory && c.Reason != "cursor_push" && c.Reason != "cursor_prefix" {
			return false
		}
		switch c.Reason {
		case "cursor_push", "cursor_prefix":
			if c.Tool != "cursor" || req.Action != "undo" && !req.CursorHistory {
				return false
			}
			if req.Action != "undo" {
				if c.Reason == "cursor_prefix" {
					if !CursorPrefixSeparated(c.Date, first) || !CursorRows(c.Before, source) || !slices.Equal(c.Before, c.After) {
						return false
					}
				} else if after, ok := CursorDay(c.Before, submitted); !ok || !slices.Equal(after, c.After) {
					return false
				}
			}
		case "codex_ledger_correction":
			if !ReviewCodex(c.Before, c.After, c.Codex, userKey) {
				return false
			}
			if req.Action != "undo" {
				if !slices.Equal(c.After, submitted) {
					return false
				}
				for _, p := range c.Codex {
					if proofs[p.ID] != p.submitted() {
						return false
					}
					delete(proofs, p.ID)
				}
			}
		case "insufficient_evidence":
			if r.Status != "blocked" || !slices.Equal(c.After, submitted) {
				return false
			}
			blocked = true
		case "model_rekey", "cursor_scope", "cursor_duplicate":
			// Undo has no submitted batch. The caller-supplied ID already
			// commits to the complete, originally verified before/after rows.
			if req.Action != "undo" {
				after, reason := ReviewDay(c.Before, submitted)
				if reason != c.Reason || !slices.Equal(after, c.After) {
					return false
				}
			}
		default:
			return false
		}
	}
	return blocked == (r.Status == "blocked")
}
