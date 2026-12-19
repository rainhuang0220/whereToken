package scan

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/codex"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/ledger"
)

func TestCodexCorrectionPersistsAcrossReplayAndParentRemoval(t *testing.T) {
	for _, k := range []string{"WHERETOKEN_EXTRA_ROOTS", "WHERETOKEN_NO_INDEX", "WHERETOKEN_NO_LEDGER", "WHERETOKEN_INDEX", "CODEX_HOME"} {
		t.Setenv(k, "")
	}
	root := t.TempDir()
	home := testhome.New(root)
	dir := filepath.Join(root, ".codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	header := `{"type":"turn_context","payload":{"model":"gpt-6.3-astra"}}` + "\n"
	parent := filepath.Join(dir, "rollout-parent.jsonl")
	child := filepath.Join(dir, "rollout-child.jsonl")
	if err := os.WriteFile(parent, []byte(header+`{"timestamp":"2026-01-01T00:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":100,"cached_input_tokens":80,"output_tokens":20,"reasoning_output_tokens":5,"total_tokens":120}}}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(child, []byte(header+`{"timestamp":"2026-01-01T00:00:01Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":110,"cached_input_tokens":85,"output_tokens":23,"reasoning_output_tokens":6,"total_tokens":133},"last_token_usage":{"input_tokens":10,"cached_input_tokens":5,"output_tokens":3,"reasoning_output_tokens":1,"total_tokens":13}}}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(want int64) {
		t.Helper()
		r := Run(home, []adapter.Adapter{codex.Adapter{}})
		if len(r.Errors) != 0 || r.Summary.All.Total() != want {
			t.Fatalf("scan=%d want=%d errors=%v", r.Summary.All.Total(), want, r.Errors)
		}
		path, err := ledger.PathFor(home)
		if err != nil {
			t.Fatal(err)
		}
		l, err := ledger.OpenReadOnly(path)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		proofs, err := l.ActiveCodexCorrections(time.UTC)
		if err != nil || len(proofs) != 1 {
			t.Fatal(proofs, err)
		}
		p := proofs[0]
		if p.FromVersion != 2 || p.ToVersion != 3 || p.Reason != "codex-inherited-prefix" || p.Anchor.Miss != 20 || p.Anchor.CacheRead != 80 || p.NextTotal.Output != 23 || p.Before.Miss != 25 || p.After.Miss != 5 || p.After.Output != 3 || p.After.Requests != 1 || p.Current.Miss+p.Current.CacheRead+p.Current.Output != want {
			t.Fatal(p)
		}
		all, err := l.Unseen(nil)
		if err != nil {
			t.Fatal(err)
		}
		var n int64
		for _, e := range all {
			n += e.Miss + e.CacheRead + e.Output
		}
		if n != want {
			t.Fatalf("ledger=%d want=%d", n, want)
		}
	}
	check(133)
	check(133)
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(index.PathFor(home)); err != nil {
		t.Fatal(err)
	}
	check(133)
	f, err := os.OpenFile(child, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"timestamp":"2026-01-01T00:00:02Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":130,"cached_input_tokens":95,"output_tokens":27,"reasoning_output_tokens":8,"total_tokens":157}}}}` + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	check(157)
}
