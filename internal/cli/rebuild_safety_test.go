package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

func TestRebuildOwnsLockAndNeverSharesLedger(t *testing.T) {
	h := testhome.New(t.TempDir())
	p, err := ledger.PathFor(h)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WHERETOKEN_INDEX", p)
	app, _, errb := testApp([]string{"rebuild", "--offline", "--quiet"})
	app.Home = h
	runs := 0
	app.Scan = func(adapter.Home) scan.Result {
		runs++
		release, ok, err := proclock.TryLock(app.scanLockPath(h))
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			release()
			t.Error("scan outside rebuild lock")
		}
		return fixtureResult()
	}
	if app.Run() != ExitFail || runs != 0 {
		t.Error("accepted ledger as index")
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("created conflicting file")
	}
	t.Setenv("WHERETOKEN_INDEX", "")
	if app.Run() != ExitOK || runs != 1 {
		t.Errorf("rebuild runs=%d err=%s", runs, errb)
	}
}
func TestScanStorageCollision(t *testing.T) {
	h := testhome.New(t.TempDir())
	p, err := ledger.PathFor(h)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WHERETOKEN_INDEX", p)
	r := scan.Run(h, nil)
	if len(r.Errors) == 0 {
		t.Error("missed conflict")
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("created conflicting file")
	}
}

func TestFirstUpgradeRebuildPreservesIndexHistory(t *testing.T) {
	for _, fail := range []bool{false, true} {
		dir := t.TempDir()
		h := testhome.New(dir)
		idx := index.PathFor(h)
		st, err := index.Open(idx)
		if err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(dir, "gone.jsonl")
		if err := os.WriteFile(src, []byte("x\n"), 0600); err != nil {
			t.Fatal(err)
		}
		_, _, _, err = st.LoadOrParse("claude", src, func(*os.File) ([]event.UsageEvent, []event.TurnEvent, int64, error) {
			return []event.UsageEvent{{Source: "claude", RequestID: "one", SessionID: "s", Miss: 123456, Quality: event.QualityAuthoritative}}, nil, 2, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		st.Close()
		if err := os.Remove(src); err != nil {
			t.Fatal(err)
		}
		if fail {
			path, err := ledger.PathFor(h)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(filepath.Dir(path), "backups"), []byte("blocked"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		app, out, errb := testApp([]string{"rebuild", "--home", dir, "--offline", "--quiet", "--json"})
		app.Scan = nil
		code := app.Run()
		if !fail {
			if code != ExitOK || !strings.Contains(out.String(), `"total": 123456`) {
				t.Errorf("lost history: exit %d %s", code, errb)
			}
			continue
		}
		if code != ExitFail {
			t.Error("allowed wipe without a backup")
		}
		st, err = index.OpenReadOnly(idx)
		if err != nil {
			t.Fatal(err)
		}
		ev, gaps, err := st.ExportUsage(nil)
		st.Close()
		if err != nil || gaps != 0 || len(ev) != 1 || ev[0].Miss != 123456 {
			t.Error("previous index changed")
		}
	}
}
