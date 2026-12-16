package codex

import (
	"github.com/rainhuang0220/whereToken/internal/event"
	"testing"
	"time"
)

func TestInclusiveAndInheritedEvidence(t *testing.T) {
	a := tokenUsage{InputTokens: 100, CachedInputTokens: 80, OutputTokens: 20, ReasoningOutputTokens: 5, TotalTokens: 120}
	b := tokenUsage{InputTokens: 110, CachedInputTokens: 85, OutputTokens: 23, ReasoningOutputTokens: 6, TotalTokens: 133}
	last := tokenUsage{InputTokens: 10, CachedInputTokens: 5, OutputTokens: 3, ReasoningOutputTokens: 1, TotalTokens: 13}
	parent := event.UsageEvent{Source: "codex", Model: "gpt-6-sol", SessionID: "a", Timestamp: time.Unix(1, 0), Codex: proof(tokenUsage{}, a, nil, true), Miss: 20, CacheRead: 80, Output: 25, Reasoning: 5}
	child := event.UsageEvent{Source: "codex", Model: parent.Model, SessionID: "b", Timestamp: time.Unix(2, 0), Codex: proof(tokenUsage{}, b, &last, true), Miss: 25, CacheRead: 85, Output: 29, Reasoning: 6}
	rows := []event.UsageEvent{child, parent}
	for range 2 {
		Reconcile(rows)
		if rows[0].Miss != 5 || rows[0].Output != 3 || rows[0].Reasoning != 1 || rows[0].CacheRead != 5 || rows[1].Output != 20 {
			t.Fatalf("unexpected correction %+v", rows)
		}
	}
	later := parent
	later.Timestamp = time.Unix(3, 0)
	for _, r := range [][]event.UsageEvent{{child}, {child, parent, parent}, {child, later}} {
		Reconcile(r)
		if r[0].Output != 23 || r[0].Miss != 25 || r[0].CacheRead != 85 {
			t.Fatal("unproved inherited prefix removed")
		}
	}
	for _, total := range []int64{0, 139, 125} {
		b.TotalTokens = total
		child.Codex = proof(tokenUsage{}, b, &last, true)
		r := []event.UsageEvent{child, parent}
		Reconcile(r)
		if r[0].Output != 29 || r[0].Miss != 25 {
			t.Fatal("ambiguous or separate reasoning lost")
		}
	}
}
