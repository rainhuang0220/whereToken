package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/codex"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/metric"
)

func mixedFixture(t *testing.T, end int) (adapter.Home, string, string, []event.UsageEvent) {
	t.Helper()
	for _, key := range []string{"WHERETOKEN_INDEX", "WHERETOKEN_NO_INDEX", "WHERETOKEN_EXTRA_ROOTS", "WHERETOKEN_NO_LEDGER", "CODEX_HOME"} {
		t.Setenv(key, "")
	}
	dir := t.TempDir()
	h := testhome.New(dir)
	root := h.DotDir("codex")
	path := filepath.Join(root, "sessions", "rollout-test.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	var old []event.UsageEvent
	for i, k := range []string{"total", "last", "total", "total"} {
		n := []int{100, 20, end, end + 5}[i]
		fmt.Fprintf(&body, `{"timestamp":"2026-11-01T20:0%d:00Z","type":"event_msg","payload":{"type":"token_count","info":{"%s_token_usage":{"input_tokens":%d}}}}`+"\n", i, k, n)
		amount := int64([]int{100, 20, end - 100, 5}[i])
		proof := &event.CodexProof{First: i == 0, Delta: event.CodexCounts{InputTokens: amount}}
		if k == "total" {
			proof.Total.InputTokens = int64(n)
		}
		old = append(old, event.UsageEvent{Source: "codex", SourceRoot: root, Vendor: "unknown", RequestID: fmt.Sprintf("%s:%d", path, i+1), SessionID: "rollout-test", Timestamp: time.Date(2026, 11, 1, 20, i, 0, 0, time.UTC), Miss: amount, Quality: event.QualityAuthoritative, Derivation: event.DeriveDerived, Codex: proof})
	}
	if err := os.WriteFile(path, []byte(body.String()), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := ledger.PathFor(h)
	if err != nil {
		t.Fatal(err)
	}
	return h, path, p, old
}

func TestMixedCodexV4MigrationAndRevert(t *testing.T) {
	for _, end := range []int{120, 145} {
		t.Run(fmt.Sprint(end), func(t *testing.T) {
			h, path, p, old := mixedFixture(t, end)
			st, err := index.Open(index.PathFor(h))
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := st.LoadOrReplay("codex", path, func(*os.File) ([]event.UsageEvent, []event.TurnEvent, int64, error) { return old, nil, 0, nil }); err != nil {
				t.Fatal(err)
			}
			st.Close()
			want := int64(end + 5)
			check := func(target int64, revisions int, drop int64) {
				t.Helper()
				r := Run(h, []adapter.Adapter{codex.Adapter{}})
				if r.Failure != "" || len(r.Errors) > 0 || r.Summary.All.Total() != target {
					t.Fatalf("scan=%d wanted=%d failure=%v errors=%v", r.Summary.All.Total(), target, r.Failure, r.Errors)
				}
				for _, e := range r.Events {
					if e.Derivation == event.CodexReplay {
						t.Fatal("visible marker")
					}
				}
				lg, err := ledger.Open(p)
				if err != nil {
					t.Fatal(err)
				}
				defer lg.Close()
				status, err := lg.Status()
				if err != nil || status.Tokens != target || status.Revisions != revisions {
					t.Fatalf("status=%+v err=%v", status, err)
				}
				proofs, err := lg.ActiveCodexCorrections(time.UTC)
				if err != nil || drop == 0 && len(proofs) != 0 || drop != 0 && len(proofs) != 1 {
					t.Fatal(proofs, err)
				}
				if drop != 0 {
					e := proofs[0]
					if e.Before.Miss != int64(end-100) || e.After.Miss != int64(end-120) || e.Standalone.Miss != 20 || e.Current.Miss != target || e.Anchor.Miss != 100 || e.NextTotal.Miss != int64(end) || e.After.Requests != map[int]int64{120: 0, 145: 1}[end] {
						t.Fatal(e)
					}
				}
				if why, n, ok, err := lg.CorrectionPermit(); err != nil || ok != (drop > 0) || n != drop || ok && why != "codex-mixed-overlap" {
					t.Fatalf("permit=%s,%d,%v err=%v", why, n, ok, err)
				}
				cached := append([]event.UsageEvent(nil), old...)
				if err := lg.ReconcileCodex(cached, false); err != nil {
					t.Fatal(err)
				}
				if got := metric.Aggregate(cached, nil).All.Total(); got != target {
					t.Errorf("stale cached report %d", got)
				}
				facts, err := lg.Unseen(nil)
				if err != nil || metric.Aggregate(facts, nil).All.Total() != target {
					t.Fatal("retained facts", facts, err)
				}
				if err := lg.CommitUsage(old); err != nil {
					t.Fatal(err)
				}
			}
			check(want, 1, 20)
			check(want, 1, 20)
			if err := ResetIndex(h); err != nil {
				t.Fatal(err)
			}
			check(want, 1, 20)
			lg, err := ledger.Open(p)
			if err != nil {
				t.Fatal(err)
			}
			id, _ := ledger.Key(old[2])
			if ok, err := lg.Revert(id, "undo"); !ok || err != nil {
				t.Fatal(ok, err)
			}
			if ok, err := lg.Revert(id, "undo"); ok || err != nil {
				t.Fatal(ok, err)
			}
			lg.Close()
			check(want+20, 2, 0)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			check(want+20, 2, 0)
		})
	}
}

func TestMixedCodexFreshNeverGrantsCorrection(t *testing.T) {
	h, path, p, _ := mixedFixture(t, 120)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	for i, n := range []int64{120, 120, 125} {
		if err := os.WriteFile(path, []byte(strings.Join(lines[:i+2], "\n")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		got := Run(h, []adapter.Adapter{codex.Adapter{}})
		if got.Failure != "" || len(got.Errors) != 0 || got.Summary.All.Total() != n {
			t.Fatalf("step %d got=%d err=%v %s", i, got.Summary.All.Total(), got.Errors, got.Failure)
		}
	}
	lg, err := ledger.OpenReadOnly(p)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	if status, err := lg.Status(); err != nil || status.Tokens != 125 || status.Revisions != 0 || status.Facts != 3 {
		t.Fatal(status, err)
	}
	if _, _, ok, err := lg.CorrectionPermit(); ok || err != nil {
		t.Fatal(ok, err)
	}
}

func TestMixedCodexPendingSurvivesMissingSourceAndClearsOnRepair(t *testing.T) {
	h, path, p, _ := mixedFixture(t, 120)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	bad := lines[0] + "\n" + strings.Replace(lines[2], "120", "90", 1) + "\n"
	if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(n int64, pending bool) {
		t.Helper()
		got := Run(h, []adapter.Adapter{codex.Adapter{}})
		if got.Failure != "" || got.Summary.All.Total() != n || strings.Contains(strings.Join(got.Errors, " "), codex.MixedWarning) != pending {
			t.Fatalf("n=%d errors=%v failure=%s", got.Summary.All.Total(), got.Errors, got.Failure)
		}
		lg, err := ledger.OpenReadOnly(p)
		if err != nil {
			t.Fatal(err)
		}
		defer lg.Close()
		if held, err := lg.CodexPending(); err != nil || held != pending {
			t.Fatal(held, err)
		}
	}
	check(100, true)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := ResetIndex(h); err != nil {
		t.Fatal(err)
	}
	check(100, true)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	check(125, false)
}

func TestMixedCodexConflictingFactNotOverwritten(t *testing.T) {
	h, _, p, old := mixedFixture(t, 120)
	old[2].Miss = 30
	lg, err := ledger.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := lg.CommitUsage(old); err != nil {
		t.Fatal(err)
	}
	lg.Close()
	r := Run(h, []adapter.Adapter{codex.Adapter{}})
	if r.Summary.All.Total() != 155 || !strings.Contains(strings.Join(r.Errors, " "), codex.MixedWarning) {
		t.Fatal(r.Summary.All.Total(), r.Errors)
	}
	lg, err = ledger.OpenReadOnly(p)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	if status, err := lg.Status(); err != nil || status.Tokens != 155 || status.Revisions != 0 {
		t.Fatal(status, err)
	}
}

func TestMixedDeletedLegacyIndexNeedsEvidence(t *testing.T) {
	h, path, p, old := mixedFixture(t, 120)
	st, err := index.Open(index.PathFor(h))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.LoadOrReplay("codex", path, func(*os.File) ([]event.UsageEvent, []event.TurnEvent, int64, error) { return old, nil, 0, nil }); err != nil {
		t.Fatal(err)
	}
	st.Close()
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := ResetIndex(h); err != nil {
		t.Fatal(err)
	}
	got := Run(h, []adapter.Adapter{codex.Adapter{}})
	if got.Summary.All.Total() != 145 || !strings.Contains(strings.Join(got.Errors, " "), codex.MixedWarning) {
		t.Fatalf("missing source total=%d errors=%v", got.Summary.All.Total(), got.Errors)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	got = Run(h, []adapter.Adapter{codex.Adapter{}})
	if got.Summary.All.Total() != 125 || len(got.Errors) > 0 {
		t.Fatal(got.Summary.All.Total(), got.Errors)
	}
	lg, err := ledger.OpenReadOnly(p)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	if status, err := lg.Status(); err != nil || status.Revisions != 1 || status.Tokens != 125 {
		t.Fatal(status, err)
	}
}

func TestMixedConflictInRetainedCallPreservesLedger(t *testing.T) {
	for _, index := range []int{0, 1} {
		h, _, p, old := mixedFixture(t, 120)
		old[index].Miss += 10
		lg, err := ledger.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := lg.CommitUsage(old); err != nil {
			t.Fatal(err)
		}
		lg.Close()
		got := Run(h, []adapter.Adapter{codex.Adapter{}})
		if got.Summary.All.Total() != 155 || !strings.Contains(strings.Join(got.Errors, " "), codex.MixedWarning) {
			t.Fatalf("conflicting row %d got=%d err=%v", index, got.Summary.All.Total(), got.Errors)
		}
	}
}

func TestMixedInterruptedCheckpointCannotLoseWarning(t *testing.T) {
	h, path, p, old := mixedFixture(t, 120)
	lg, err := ledger.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := lg.Import(nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := lg.CommitUsage(old); err != nil {
		t.Fatal(err)
	}
	var fresh []event.UsageEvent
	if err := (codex.Adapter{}).Parse(adapter.SourceRoot{ID: "codex", Path: h.DotDir("codex")}, func(e event.UsageEvent) { fresh = append(fresh, e) }, func(event.TurnEvent) {}); err != nil {
		t.Fatal(err)
	}
	st, err := index.Open(index.PathFor(h))
	if err != nil {
		t.Fatal(err)
	}
	st.SetFacts(lg)
	if _, _, _, err := st.LoadOrReplay("codex", path, func(*os.File) ([]event.UsageEvent, []event.TurnEvent, int64, error) {
		return fresh, nil, 0, nil
	}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	lg.Close() // stop before batch reconciliation
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := ResetIndex(h); err != nil {
		t.Fatal(err)
	}
	r := Run(h, []adapter.Adapter{codex.Adapter{}})
	if r.Summary.All.Total() != 145 || !strings.Contains(strings.Join(r.Errors, " "), codex.MixedWarning) {
		t.Fatalf("interrupted migration total=%d errors=%v", r.Summary.All.Total(), r.Errors)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r = Run(h, []adapter.Adapter{codex.Adapter{}})
		if r.Summary.All.Total() != 125 || len(r.Errors) != 0 {
			t.Fatal(r.Summary.All.Total(), r.Errors)
		}
	}
}

func TestMixedCodexConservesReasoningAcrossParserVersions(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			h, path, p, old := mixedFixture(t, 120)
			var body strings.Builder
			for i, kind := range []string{"total", "last", "total", "total"} {
				input := []int64{100, 20, 120, 125}[i]
				output := []int64{5, 3, 8, 9}[i]
				reason := []int64{2, 2, 4, 4}[i]
				fmt.Fprintf(&body, `{"timestamp":"2026-11-01T20:0%d:00Z","type":"event_msg","payload":{"type":"token_count","info":{"%s_token_usage":{"input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":%d,"total_tokens":%d}}}}`+"\n", i, kind, input, output, reason, input+output)
				e := &old[i]
				e.Output = []int64{5, 3, 3, 1}[i]
				e.Reasoning = []int64{2, 2, 2, 0}[i]
				if version == 1 {
					e.Output += e.Reasoning
					e.Codex = nil
				} else {
					e.Codex.Inclusive = true
					e.Codex.Delta.OutputTokens = e.Output
					e.Codex.Delta.ReasoningOutputTokens = e.Reasoning
					e.Codex.Delta.TotalTokens = e.Miss + e.Output
				}
			}
			if err := os.WriteFile(path, []byte(body.String()), 0600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				lg, err := ledger.Open(p)
				if err != nil {
					t.Fatal(err)
				}
				if err := lg.CommitUsage(old); err != nil {
					t.Fatal(err)
				}
				lg.Close()
				got := Run(h, []adapter.Adapter{codex.Adapter{}})
				if got.Summary.All.Total() != 134 || got.Summary.All.Requests != 3 || len(got.Errors) != 0 {
					t.Fatalf("total=%d requests=%d err=%v", got.Summary.All.Total(), got.Summary.All.Requests, got.Errors)
				}
			}
			lg, err := ledger.OpenReadOnly(p)
			if err != nil {
				t.Fatal(err)
			}
			defer lg.Close()
			if status, err := lg.Status(); err != nil || status.Tokens != 134 || status.Revisions != map[int]int{1: 3, 2: 1}[version] {
				t.Fatal(status, err)
			}
			proofs, err := lg.ActiveCodexCorrections(time.UTC)
			if err != nil || len(proofs) != map[int]int{1: 3, 2: 1}[version] {
				t.Fatal(proofs, err)
			}
			var actual int64
			for _, proof := range proofs {
				if proof.FromVersion != version || !proof.Inclusive || proof.Current.Miss != 125 || proof.Current.Output != 9 || proof.Current.Requests != 3 {
					t.Fatal(proof)
				}
				actual += proof.Before.Miss + proof.Before.Output - proof.After.Miss - proof.After.Output
			}
			if actual != map[int]int64{1: 29, 2: 23}[version] {
				t.Fatal(proofs)
			}
			if _, drop, ok, err := lg.CorrectionPermit(); err != nil || !ok || drop != map[int]int64{1: 29, 2: 23}[version] {
				t.Fatal(drop, ok, err)
			}
		})
	}
}

func TestCodexCorrectionEvidenceAcrossMidnight(t *testing.T) {
	h, path, p, old := mixedFixture(t, 120)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	lines[2] = strings.Replace(lines[2], "2026-11-01T20:02:00Z", "2026-11-02T00:02:00Z", 1)
	old[2].Timestamp = old[2].Timestamp.Add(4 * time.Hour)
	if err := os.WriteFile(path, []byte(strings.Join(lines[:3], "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	lg, err := ledger.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := lg.CommitUsage(old[:3]); err != nil {
		t.Fatal(err)
	}
	lg.Close()
	got := Run(h, []adapter.Adapter{codex.Adapter{}})
	if len(got.Errors) != 0 || got.Summary.All.Total() != 120 {
		t.Fatal(got.Errors, got.Summary.All)
	}
	lg, err = ledger.OpenReadOnly(p)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	read := func(loc *time.Location) ledger.CodexCorrection {
		proofs, err := lg.ActiveCodexCorrections(loc)
		if err != nil || len(proofs) != 1 {
			t.Fatal(proofs, err)
		}
		return proofs[0]
	}
	utc := read(time.UTC)
	if utc.Date != "2026-11-02" || utc.Before.Miss != 20 || utc.After != (ledger.CodexAmounts{}) || utc.Current != (ledger.CodexAmounts{}) {
		t.Fatal(utc)
	}
	west := read(time.FixedZone("west", -7*3600))
	if west.ID != utc.ID || west.Date != "2026-11-01" || west.Current.Miss != 120 || west.Current.Requests != 2 {
		t.Fatal(west)
	}
}
