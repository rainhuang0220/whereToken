package syncagg

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
)

// CodexAmounts uses the accounting components. Reasoning only establishes
// the old output convention. It never contributes to the daily total.
type CodexAmounts struct {
	Miss        int64 `json:"miss"`
	CacheRead   int64 `json:"cache_read"`
	CacheCreate int64 `json:"cache_create"`
	Output      int64 `json:"output"`
	Reasoning   int64 `json:"reasoning"`
	Requests    int64 `json:"requests"`
}

// CodexWithdrawal names an absent model explicitly. The batch has no
// fabricated zero row. The submitted revision must still be newer.
type CodexWithdrawal struct {
	Date     string `json:"date"`
	Vendor   string `json:"vendor"`
	Model    string `json:"model"`
	Revision int64  `json:"revision"`
}

func (p CodexProof) Withdrawal() CodexWithdrawal {
	return CodexWithdrawal{p.Date, p.Vendor, p.Model, p.WithdrawRevision}
}

// CodexProof is a single active ledger revision, without a request, session,
// filename, provider identity or event timestamp.
type CodexProof struct {
	PriorID          string       `json:"prior_id,omitempty"`
	PriorBefore      CodexAmounts `json:"prior_before,omitzero"`
	UsePrior         bool         `json:"use_prior,omitempty"`
	WithdrawRevision int64        `json:"withdraw_revision,omitempty"`
	ID               string       `json:"id"`
	Date             string       `json:"date"`
	Vendor           string       `json:"vendor"`
	Model            string       `json:"model"`
	Reason           string       `json:"reason"`
	FromVersion      int          `json:"from_version"`
	ToVersion        int          `json:"to_version"`
	Inclusive        bool         `json:"inclusive"`
	Before           CodexAmounts `json:"before"`
	After            CodexAmounts `json:"after"`
	Anchor           CodexAmounts `json:"anchor"`
	Standalone       CodexAmounts `json:"standalone"`
	NextTotal        CodexAmounts `json:"next_total"`
	Binding          string       `json:"binding"`
}

// The server decides whether the prior step has already been consumed.
func (p CodexProof) submitted() CodexProof {
	p.UsePrior = false
	return p
}

// Bind prevents reusing a real witness on a different baseline or proposal.
// It authenticates the paired client's statement, not the provider. Both
// sides check arithmetic and the server also checks ownership and prior use.
func (p *CodexProof) Bind(key []byte, old, next DailyModel) {
	p.Binding = ""
	mac := hmac.New(sha256.New, key)
	_ = json.NewEncoder(mac).Encode([]any{"codex-ledger-proof-v1", p.submitted(), old, next})
	p.Binding = hex.EncodeToString(mac.Sum(nil))
}

func (a CodexAmounts) valid() bool {
	return a.Miss >= 0 && a.CacheRead >= 0 && a.CacheCreate >= 0 && a.Output >= 0 && a.Reasoning >= 0 && a.Requests >= 0
}

func (a CodexAmounts) sub(b CodexAmounts) CodexAmounts {
	return CodexAmounts{a.Miss - b.Miss, a.CacheRead - b.CacheRead, a.CacheCreate - b.CacheCreate, a.Output - b.Output, a.Reasoning - b.Reasoning, a.Requests - b.Requests}
}

func (a *CodexAmounts) includeReasoning() bool {
	if a.Output > math.MaxInt64-a.Reasoning {
		return false
	}
	a.Output += a.Reasoning
	return true
}

func (p CodexProof) consistent() bool {
	if !ValidReviewID(p.ID) || p.FromVersion < 1 || p.FromVersion > 2 || !p.Anchor.valid() || !p.NextTotal.valid() || !p.Standalone.valid() || !p.Before.valid() || !p.After.valid() || p.Anchor.Requests != 0 || p.NextTotal.Requests != 0 {
		return false
	}
	if p.PriorID != "" {
		prior := p.Before
		if !ValidReviewID(p.PriorID) || p.PriorID == p.ID || p.FromVersion != 2 || !p.Inclusive || prior.Reasoning <= 0 || !prior.includeReasoning() || prior != p.PriorBefore {
			return false
		}
	} else if p.UsePrior || p.PriorBefore != (CodexAmounts{}) {
		return false
	}
	delta := p.NextTotal.sub(p.Anchor)
	if !delta.valid() {
		return false
	}
	before, after := delta, delta
	switch p.Reason {
	case "codex-mixed-overlap":
		if p.ToVersion != 4 || p.Standalone.Requests == 0 {
			return false
		}
		if (p.FromVersion == 1 || !p.Inclusive) && !before.includeReasoning() {
			return false
		}
		if !p.Inclusive && !after.includeReasoning() {
			return false
		}
		overlap := p.Standalone
		overlap.Requests = 0
		after = after.sub(overlap)
		if !after.valid() {
			return false
		}
	case "codex-inclusive-output":
		if p.FromVersion != 1 || p.ToVersion != 2 || !p.Inclusive || p.Standalone != (CodexAmounts{}) || delta.Reasoning == 0 || !before.includeReasoning() {
			return false
		}
	case "codex-inherited-prefix":
		before = p.NextTotal
		if p.ToVersion != 3 || !p.Inclusive || p.Standalone != (CodexAmounts{}) || (p.FromVersion == 1 && !before.includeReasoning()) {
			return false
		}
	default:
		return false
	}
	before.Requests = 1
	if p.Reason != "codex-mixed-overlap" || after != (CodexAmounts{}) {
		after.Requests = 1
	}
	return p.Before == before && p.After == after && before.sub(after).valid() && before != after
}

func dayAmounts(r DailyModel) CodexAmounts {
	return CodexAmounts{Miss: r.Miss, CacheRead: r.CacheRead, CacheCreate: r.CacheCreate, Output: r.Output, Requests: r.Requests}
}

// ReviewCodex compares each affected key separately. Subtract each exact old and new
// contribution from its own side. The unexplained remainder can only grow,
// and new tokens need a corresponding new request on that same model.
func ReviewCodex(before, after []DailyModel, proofs []CodexProof, key []byte) bool {
	if len(key) != HashKeySize || len(before) == 0 || len(proofs) == 0 || len(before) < len(after) {
		return false
	}
	previous := map[rowKey]DailyModel{}
	for _, r := range before {
		previous[reviewKey(r)] = r
	}
	seen := map[string]bool{}
	byKey := map[rowKey][]CodexProof{}
	for _, p := range proofs {
		if seen[p.ID] || !p.consistent() {
			return false
		}
		seen[p.ID] = true
		k := rowKey{ScopeDeviceLocal, "codex", before[0].SourceKeyHash, p.Date, p.Vendor, p.Model}
		byKey[k] = append(byKey[k], p)
	}
	for _, r := range after {
		k := reviewKey(r)
		old, found := previous[k]
		if !found || r.Tool != "codex" || r.SourceScope != ScopeDeviceLocal || r.Date != before[0].Date || r.SourceKeyHash != before[0].SourceKeyHash || r.Revision != after[0].Revision || r.Revision <= old.Revision || r.UserTurns < old.UserTurns {
			return false
		}
		delete(previous, k)
		a, b := dayAmounts(old), dayAmounts(r)
		ps := byKey[k]
		if len(ps) > 0 && b.sub(a).valid() {
			return false
		}
		for _, p := range ps {
			want := p.Binding
			p.Bind(key, old, r)
			if p.WithdrawRevision != 0 || !hmac.Equal([]byte(want), []byte(p.Binding)) {
				return false
			}
			if p.UsePrior {
				p.Before = p.PriorBefore
			}
			p.Before.Reasoning, p.After.Reasoning = 0, 0
			a, b = a.sub(p.Before), b.sub(p.After)
			if !a.valid() || !b.valid() {
				return false
			}
		}
		growth := b.sub(a)
		if !growth.valid() || (len(ps) > 0 && growth.Requests == 0 && growth != (CodexAmounts{})) {
			return false
		}
		delete(byKey, k)
	}
	// Every last unit of an absent key must be explained, including
	// requests. No evidence can authorize the loss of a user turn.
	var revision int64
	if len(after) > 0 {
		revision = after[0].Revision
	}
	for k, old := range previous {
		if old.UserTurns != 0 || len(byKey[k]) == 0 {
			return false
		}
		left := dayAmounts(old)
		for _, p := range byKey[k] {
			if revision == 0 {
				revision = p.WithdrawRevision
			}
			if p.WithdrawRevision <= old.Revision || p.WithdrawRevision != revision || p.After != (CodexAmounts{}) || p.Reason != "codex-mixed-overlap" {
				return false
			}
			binding := p.Binding
			p.Bind(key, old, DailyModel{})
			if !hmac.Equal([]byte(binding), []byte(p.Binding)) {
				return false
			}
			if p.UsePrior {
				p.Before = p.PriorBefore
			}
			p.Before.Reasoning = 0
			left = left.sub(p.Before)
			if !left.valid() {
				return false
			}
		}
		if left != (CodexAmounts{}) {
			return false
		}
		delete(byKey, k)
	}
	return len(byKey) == 0
}
