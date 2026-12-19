package cli

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/codex"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

func TestLocalCorrectionReviewAndUndo(t *testing.T) {
	for _, k := range []string{"CODEX_HOME", "WHERETOKEN_LEDGER", "WHERETOKEN_INDEX", "WHERETOKEN_NO_LEDGER", "WHERETOKEN_EXTRA_ROOTS", "WHERETOKEN_NO_INDEX"} {
		t.Setenv(k, "")
	}
	h := testhome.New(t.TempDir())
	a, out, errs := testApp([]string{"corrections"})
	a.Home = h
	a.HTTPDo = func(*http.Request) (*http.Response, error) { t.Fatal("local review made a request"); return nil, nil }
	a.Scan = func(adapter.Home) scan.Result { t.Fatal("local review triggered a rescan"); return scan.Result{} }
	path, err := ledger.PathFor(h)
	if err != nil {
		t.Fatal(err)
	}
	if a.Run() != ExitOK {
		t.Fatalf("empty ledger: %s", errs)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("list created the ledger")
	}
	root := h.DotDir("codex")
	file := filepath.Join(root, "sessions", "rollout-private.jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	var old []event.UsageEvent
	for i, kind := range []string{"total", "last", "total"} {
		ts := time.Date(2026, 11, 1, 20, i, 0, 0, time.UTC)
		fmt.Fprintf(&log, `{"timestamp":"%s","type":"event_msg","payload":{"type":"token_count","info":{"%s_token_usage":{"input_tokens":%d}}}}`+"\n", ts.Format(time.RFC3339), kind, []int{100, 20, 120}[i])
		old = append(old, event.UsageEvent{Source: "codex", SourceRoot: root, Vendor: "unknown", RequestID: fmt.Sprintf("%s:%d", file, i+1), SessionID: "rollout-private", Timestamp: ts, Miss: []int64{100, 20, 20}[i], Quality: event.QualityAuthoritative, Derivation: event.DeriveDerived})
	}
	if err := os.WriteFile(file, []byte(log.String()), 0600); err != nil {
		t.Fatal(err)
	}
	lg, err := ledger.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := lg.CommitUsage(old); err != nil {
		t.Fatal(err)
	}
	lg.Close()
	total := func() int64 { return scan.Run(h, []adapter.Adapter{codex.Adapter{}}).Summary.All.Total() }
	if got := total(); got != 120 {
		t.Fatalf("migrated total=%d", got)
	}
	out.Reset()
	if a.Run() != ExitOK || strings.Contains(out.String()+errs.String(), "rollout-private") || !strings.Contains(out.String(), "20 -> 0") {
		t.Fatalf("missing redacted correction: %s %s", out, errs)
	}
	var id string
	for _, v := range strings.Fields(out.String()) {
		if validPlanID(v) {
			id = v
		}
	}
	if id == "" {
		t.Fatal("missing review id")
	}
	a.Args = []string{"corrections", "undo", id}
	unlock, err := proclock.Lock(a.scanLockPath(h))
	if err != nil {
		t.Fatal(err)
	}
	code := a.Run()
	unlock()
	if code != ExitFail || total() != 120 {
		t.Fatal("undo raced scanner")
	}
	if a.Run() != ExitOK || total() != 140 {
		t.Fatalf("explicit undo failed: %s", errs)
	}
	if a.Run() != ExitFail || total() != 140 {
		t.Fatal("stale id changed the ledger")
	}
}

func TestRejectAmbiguousCorrectionArguments(t *testing.T) {
	for _, args := range []string{"corrections undo", "corrections --yes", "corrections undo xx", "--json corrections", "corrections undo " + strings.Repeat("a", 64) + " extra"} {
		if _, err := Parse(strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
}
