package syncagg

import (
	"strings"
	"testing"
)

func TestCodexCorrectionRequiresExactArithmeticAndOwnership(t *testing.T) {
	key := testKey(t, 1)
	source, _ := SourceKeyHash(key, "codex", ScopeDeviceLocal, "test-device")
	old := DailyModel{Date: "2026-11-02", Tool: "codex", SourceScope: ScopeDeviceLocal, SourceKeyHash: source, Vendor: "openai", Model: "gpt", Revision: 1, Miss: 140, Requests: 3}
	fresh := old
	fresh.Miss, fresh.Revision, fresh.Requests = 120, 2, 2
	p := CodexProof{ID: strings.Repeat("a", 64), Reason: "codex-mixed-overlap", FromVersion: 2, ToVersion: 4, Date: old.Date, Vendor: old.Vendor, Model: old.Model, Inclusive: true,
		Before: CodexAmounts{Miss: 20, Requests: 1}, Anchor: CodexAmounts{Miss: 100}, Standalone: CodexAmounts{Miss: 20, Requests: 1}, NextTotal: CodexAmounts{Miss: 120}}
	p.Bind(key, old, fresh)
	check := func(old, fresh DailyModel, proofs ...CodexProof) bool {
		return ReviewCodex([]DailyModel{old}, []DailyModel{fresh}, proofs, key)
	}
	if !check(old, fresh, p) {
		t.Fatal("rejected exact duplicate")
	}
	if check(old, fresh) || check(old, fresh, p, p) {
		t.Fatal("empty or duplicate proof")
	}
	for name, change := range map[string]func(*CodexProof){
		"unrecognized":     func(v *CodexProof) { v.Reason = "manual" },
		"cross day":        func(v *CodexProof) { v.Date = "2026-11-03" },
		"cross model":      func(v *CodexProof) { v.Model = "gpt2" },
		"wrong revision":   func(v *CodexProof) { v.FromVersion = 4 },
		"wrong cumulative": func(v *CodexProof) { v.NextTotal.Miss++ },
		"wrong overlap":    func(v *CodexProof) { v.Standalone.Miss-- },
		"no standalone":    func(v *CodexProof) { v.Standalone.Requests = 0 },
		"phantom request":  func(v *CodexProof) { v.After.Requests++ },
		"overflow":         func(v *CodexProof) { v.NextTotal.Output = 1<<63 - 1; v.NextTotal.Reasoning = 5; v.Inclusive = false },
	} {
		v := p
		change(&v)
		v.Bind(key, old, fresh)
		if check(old, fresh, v) {
			t.Errorf("accepted %s", name)
		}
	}
	different := old
	different.Revision++
	if check(different, fresh, p) {
		t.Fatal("stale baseline")
	}
	newDay := fresh
	newDay.Miss += 5
	p.Bind(key, old, newDay)
	if check(old, newDay, p) {
		t.Fatal("new tokens without a new request")
	}
	newDay.Requests++
	p.Bind(key, old, newDay)
	if !check(old, newDay, p) {
		t.Fatal("legitimate same-day growth rejected")
	}
}

func TestCodexWithdrawalNeedsCompleteCoverage(t *testing.T) {
	key := testKey(t, 1)
	old := DailyModel{Date: "2026-11-02", Tool: "codex", SourceScope: ScopeDeviceLocal, SourceKeyHash: strings.Repeat("c", 64), Model: "gpt", Revision: 5, Miss: 20, Requests: 1}
	p := CodexProof{ID: strings.Repeat("b", 64), WithdrawRevision: 6, Date: old.Date, Model: old.Model, Reason: "codex-mixed-overlap", FromVersion: 1, ToVersion: 4, Before: CodexAmounts{Miss: 20, Requests: 1}, Anchor: CodexAmounts{Miss: 100}, NextTotal: CodexAmounts{Miss: 120}, Standalone: CodexAmounts{Miss: 20, Requests: 1}}
	for _, mutate := range []func(*DailyModel){
		func(r *DailyModel) { r.UserTurns++ },
		func(r *DailyModel) { r.Requests++ },
		func(r *DailyModel) { r.CacheRead++ },
		func(r *DailyModel) { r.Revision++ },
		func(r *DailyModel) { r.Model = "other" },
	} {
		row := old
		mutate(&row)
		p.Bind(key, row, DailyModel{})
		if ReviewCodex([]DailyModel{row}, nil, []CodexProof{p}, key) {
			t.Fatal("withdrawn despite unresolved prior facts")
		}
	}
}
