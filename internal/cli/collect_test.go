package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
)

func TestCollectOncePersistsOfflineAndStatusDoesNotScan(t *testing.T) {
	root := t.TempDir()
	h := testhome.New(root)
	t.Setenv("WHERETOKEN_EXTRA_ROOTS", "")
	t.Setenv("WHERETOKEN_NO_LEDGER", "")
	p := filepath.Join(h.DotDir("qoder"), "projects", "a")
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("../../testdata/adapters/qoder/usage.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(p, "a.jsonl"), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(action string, want int) string {
		a, out, stderr := testApp([]string{"collect", action})
		a.Home = h
		a.Scan = nil
		a.Now = func() time.Time { return time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC) }
		if code := a.Run(); code != want {
			t.Fatalf("%s got %d %s", action, code, stderr)
		}
		if strings.Contains(out.String()+stderr.String(), root) {
			t.Fatal("path exposed")
		}
		return out.String()
	}
	path, _ := ledger.PathFor(h)
	run("status", 0)
	run("tick", 0)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("disabled collector wrote ledger")
	}
	run("once", 0)
	run("once", 0)
	lg, err := ledger.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lg.Close()
	f, err := lg.DiagnoseSpan(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC))
	if err != nil || len(f) != 1 || f[0].Tokens != 46 {
		t.Fatal(f, err)
	}
	out := run("status", 0)
	if !strings.Contains(out, "qoder") || !strings.Contains(out, "local_scan: ok") || !strings.Contains(out, "scheduler: off") {
		t.Fatal(out)
	}
	release, ok, err := proclock.TryLock((&App{}).scanLockPath(h))
	if !ok || err != nil {
		t.Fatal(err)
	}
	defer release()
	run("once", ExitFail)
	if d := run("status", 0); !strings.Contains(d, "local_scan: busy") || !strings.Contains(d, "last_success=2026-12-10") {
		t.Fatal(d)
	}
}
func TestCollectPerUserSchedulerLifecycle(t *testing.T) {
	for _, platform := range []string{"linux", "darwin", "windows"} {
		t.Run(platform, func(t *testing.T) {
			root := t.TempDir()
			var commands []string
			failed := true
			run := func(action string, want int) string {
				a, out, stderr := testApp([]string{"collect", action})
				a.GOOS = platform
				a.Home = testhome.New(root)
				a.UserHome = func() (string, error) { return root, nil }
				a.Uid = func() int { return 505 }
				a.Euid = a.Uid
				exe := filepath.Join(root, "A & B % test", "wheretoken")
				a.Executable = func() (string, error) { return exe, nil }
				a.RunCmd = func(name string, args ...string) error {
					commands = append(commands, name+" "+strings.Join(args, " "))
					if failed {
						return errors.New("failure with private path " + root)
					}
					return nil
				}
				if code := a.Run(); code != want {
					t.Fatalf("%s got %d %s", action, code, stderr)
				}
				if strings.Contains(stderr.String(), root) {
					t.Fatal("leaked path")
				}
				return out.String()
			}
			run("on", ExitFail)
			if !strings.Contains(run("status", 0), "scheduler: off") {
				t.Fatal("false registration")
			}
			failed = false
			run("on", 0)
			if !strings.Contains(run("status", 0), "scheduler: enabled") {
				t.Fatal("registration missing")
			}
			run("off", 0)
			if !strings.Contains(run("status", 0), "scheduler: off") {
				t.Fatal("not disabled")
			}
			calls := strings.Join(commands, "\n")
			if strings.Contains(calls, "profile") || !strings.Contains(calls, map[string]string{"linux": "--user", "darwin": "gui/505", "windows": "collect tick"}[platform]) {
				t.Fatal(calls)
			}
		})
	}
}
func TestCollectCoverageAfterBrowserSync(t *testing.T) {
	home := testhome.New(t.TempDir())
	app, out, stderr := testApp([]string{"collect", "status", "--json"})
	app.Home = home
	if err := installBrowser(home, "linux", "/example", nil); err != nil {
		t.Fatal(err)
	}
	csv := "Date,Model,Input (w/o Cache Write),Cache Read,Input (w/ Cache Write),Output Tokens,Total Tokens\n2026-08-15T00:01:00Z,grok-bot-default,1,2,3,4,10\n"
	if r := app.browserMessage(home, browserRequest{Action: "connect", CSV: csv}); r.Added != 1 {
		t.Fatal(r)
	}
	if code := app.Run(); code != 0 {
		t.Fatal(stderr)
	}
	var d struct {
		Partial []string `json:"partial_utc"`
		Unknown []string `json:"unknown_utc"`
		Bot     string   `json:"grok_bot_latest"`
	}
	if err := json.Unmarshal(out.Bytes(), &d); err != nil || len(d.Partial) != 1 || d.Partial[0] != "2026-08-15" || len(d.Unknown) != 30 || !strings.HasPrefix(d.Bot, "2026-08-15") {
		t.Fatal(out, err)
	}
}

func TestCollectStopsAndReportsMissingSources(t *testing.T) {
	root := t.TempDir()
	h := testhome.New(root)
	t.Setenv("WHERETOKEN_EXTRA_ROOTS", "")
	t.Setenv("WHERETOKEN_NO_LEDGER", "")
	dir := filepath.Join(h.DotDir("qoder"), "projects", "local")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("../../testdata/adapters/qoder/usage.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.jsonl"), fixture[:strings.IndexByte(string(fixture), '\n')+1], 0600); err != nil {
		t.Fatal(err)
	}
	a, _, _ := testApp([]string{"collect", "tick"})
	a.Home = h
	a.Now = func() time.Time { return time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC) }
	if err := writePrivateFile(collectPath(h, "enabled"), []byte(collectorLabel)); err != nil {
		t.Fatal(err)
	}
	if a.Run() != ExitOK {
		t.Fatal("tick")
	}
	if got := collectHealth(h, a.Now()).String(); !strings.Contains(got, "qoder: credits_only") {
		t.Error(got)
	}
	if got := a.formatDayDiagnosis(h, "2026-12-08"); strings.Contains(got, "source=qoder status=measured") || !strings.Contains(got, "tokens=unavailable") {
		t.Error(got)
	}
	if err := os.Rename(h.DotDir("qoder"), filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	if a.Run() != ExitOK {
		t.Fatal("tick after removal")
	}
	got := collectHealth(h, a.Now().Add(3*time.Hour)).String()
	if !strings.Contains(got, "qoder: missing") || !strings.Contains(got, "heartbeat=stale") {
		t.Error(got)
	}
}

func TestCollectUninstallRemovesSchedule(t *testing.T) {
	root := t.TempDir()
	a, _, stderr := testApp([]string{"uninstall"})
	a.Home = testhome.New(root)
	a.UserHome = func() (string, error) { return root, nil }
	a.GOOS = "linux"
	a.Euid = func() int { return 500 }
	exe := filepath.Join(root, "wheretoken")
	if err := os.WriteFile(exe, nil, 0700); err != nil {
		t.Fatal(err)
	}
	a.Executable = func() (string, error) { return exe, nil }
	a.RunCmd = func(string, ...string) error { return nil }
	if err := a.scheduleCollector(a.Home, true); err != nil {
		t.Fatal(err)
	}
	if a.Run() != 0 || collectorEnabled(a.Home) {
		t.Fatal("schedule survived uninstall", stderr)
	}
}

func TestCollectInvalidActions(t *testing.T) {
	for _, input := range []string{"collect on --home tmp", "collect on --json", "collect once --today", "collect once --tool grok", "collect xyz", "collect off on"} {
		if _, err := Parse(strings.Fields(input)); err == nil {
			t.Error(input)
		}
	}
}

func TestCollectorProblemsSurfaceInReport(t *testing.T) {
	h := testhome.New(t.TempDir())
	a, out, stderr := testApp([]string{"--offline", "--no-community", "--json"})
	a.Home = h
	if err := installBrowser(h, "linux", "/example", nil); err != nil {
		t.Fatal(err)
	}
	writeBrowserAttempt(h, "forbidden", a.Now())
	if a.Run() != 0 {
		t.Fatal(stderr)
	}
	if !strings.Contains(out.String(), "wheretoken collect status") || !strings.Contains(out.String(), "403") {
		t.Fatal("missing access warning")
	}
}
