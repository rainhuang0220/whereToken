package cli

import (
	"encoding/xml"
	"errors"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/credstore"
)

func TestAutoScheduleFlags(t *testing.T) {
	for _, action := range []string{"on", "off", "tick", "check", "status"} {
		f, err := Parse([]string{"sync", "auto", action})
		if err != nil || f.Command != CommandSync || f.AutoSync != action {
			t.Fatalf("%s: %+v, %v", action, f, err)
		}
	}
	for _, input := range []string{"--offline sync auto status --json", "sync auto check --json", "sync auto off --offline"} {
		if _, err := Parse(strings.Fields(input)); err != nil {
			t.Errorf("%s: %v", input, err)
		}
	}
	for _, input := range []string{"sync auto", "sync auto yes", "sync auto off on", "sync auto on --tool codex", "--json sync auto on", "sync --home x auto tick", "sync auto tick --no-sync", "sync auto check --apply ID", "sync auto on --yes"} {
		if _, err := Parse(strings.Fields(input)); !IsUsage(err) {
			t.Errorf("accepted %s", input)
		}
	}
}

func fakeAutoScheduler(t *testing.T, platform string) (*App, string, *[]string) {
	t.Helper()
	t.Setenv("WHERETOKEN_LEDGER", "")
	t.Setenv("WHERETOKEN_INDEX", "")
	root := t.TempDir()
	a, _, _ := testApp(nil)
	a.GOOS = platform
	a.Home = testhome.New(root)
	a.UserHome = func() (string, error) { return root, nil }
	a.Uid = func() int { return 505 }
	a.Euid = a.Uid
	a.Executable = func() (string, error) { return filepath.Join(root, "A & B % test", "wheretoken"), nil }
	var calls []string
	a.RunCmd = func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	}
	return a, root, &calls
}

func TestAutoScheduleLifecycleIndependentOfCollector(t *testing.T) {
	for _, platform := range []string{"darwin", "linux", "windows"} {
		t.Run(platform, func(t *testing.T) {
			a, root, calls := fakeAutoScheduler(t, platform)
			h := a.Home
			if err := a.scheduleCollector(h, true); err != nil {
				t.Fatal(err)
			}
			*calls = nil
			if err := a.scheduleAutoSync(h, true); err != nil || !autoSyncScheduled(h) {
				t.Fatal("private registration failed", err)
			}
			n := len(*calls)
			if err := a.scheduleAutoSync(h, true); err != nil || n == 0 || len(*calls) != n {
				t.Fatal("registration was not idempotent", err)
			}
			var files []string
			exe, _ := a.Executable()
			switch platform {
			case "darwin":
				path := filepath.Join(root, "Library", "LaunchAgents", autoSyncLabel+".plist")
				files = []string{path}
				body, err := os.ReadFile(path)
				if err != nil || xml.Unmarshal(body, new(any)) != nil || !strings.Contains(string(body), html.EscapeString(exe)+"</string><string>sync</string><string>auto</string><string>tick</string>") || !strings.Contains(string(body), "<integer>1800</integer>") {
					t.Fatalf("unsafe launch agent %q (%v)", body, err)
				}
			case "linux":
				base := h.XDGConfig("systemd/user/wheretoken-private-sync")
				files = []string{base + ".service", base + ".timer"}
				service, _ := os.ReadFile(files[0])
				timer, _ := os.ReadFile(files[1])
				if !strings.Contains(string(service), "%% test") || !strings.Contains(string(service), "\" sync auto tick\n") || !strings.Contains(string(timer), "*:00,30:00") {
					t.Fatalf("unsafe systemd units %q %q", service, timer)
				}
			case "windows":
				if !strings.Contains((*calls)[0], "/SC MINUTE /MO 30") || !strings.Contains((*calls)[0], "/TR \""+exe+"\" sync auto tick /IT /RL LIMITED") {
					t.Fatal(*calls)
				}
			}
			if err := a.scheduleAutoSync(h, false); err != nil || autoSyncScheduled(h) || !collectorEnabled(h) {
				t.Fatal("removing private task affected a different task", err)
			}
			n = len(*calls)
			if err := a.scheduleAutoSync(h, false); err != nil || len(*calls) != n {
				t.Fatal("unexpected repeated unregistration", err)
			}
			for _, path := range files {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("file survived unregister", path)
				}
			}
			all := strings.Join(*calls, "\n")
			if strings.Contains(all, "collect") || strings.Contains(all, "profile") || !strings.Contains(all, "private-sync") {
				t.Fatal(all)
			}
		})
	}
}

func TestAutoScheduleRollbackAndRetry(t *testing.T) {
	a, _, _ := fakeAutoScheduler(t, "linux")
	h := a.Home
	run := a.RunCmd
	fail := func(string, ...string) error { return errors.New("private data in a scheduler error") }
	a.RunCmd = fail
	if err := a.scheduleAutoSync(h, true); err == nil || autoSyncScheduled(h) {
		t.Fatal("failed registration appeared active")
	}
	a.RunCmd = run
	if err := a.scheduleAutoSync(h, true); err != nil {
		t.Fatal(err)
	}
	a.RunCmd = fail
	if err := a.scheduleAutoSync(h, false); err == nil || autoSyncScheduled(h) {
		t.Fatal("failed removal appeared active")
	}
	a.RunCmd = run
	if err := a.scheduleAutoSync(h, false); err != nil {
		t.Fatal("retry failed", err)
	}
	if err := a.scheduleAutoSync(h, true); err != nil {
		t.Fatal("reenabling failed", err)
	}
}

func TestAutoScheduleRefusesRootAndForeignUnits(t *testing.T) {
	a, _, calls := fakeAutoScheduler(t, "linux")
	h := a.Home
	a.Euid = func() int { return 0 }
	if err := a.scheduleAutoSync(h, true); err == nil || autoSyncScheduled(h) || len(*calls) != 0 {
		t.Fatal("root registered task")
	}
	a.Euid = a.Uid
	unit := h.XDGConfig("systemd/user/wheretoken-private-sync.service")
	if err := writePrivateFile(unit, []byte("foreign")); err != nil {
		t.Fatal(err)
	}
	if err := a.scheduleAutoSync(h, true); err == nil || autoSyncScheduled(h) {
		t.Fatal("overwrote a unit")
	}
	if err := a.scheduleAutoSync(h, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(unit); string(got) != "foreign" || len(*calls) != 0 {
		t.Fatal("removed or modified a foreign unit")
	}
}

func TestAutoScheduleRequiresNewApprovalAndSuccessfulInitialSync(t *testing.T) {
	for _, scenario := range []string{"approved", "no-sync", "legacy", "failed-sync", "alternate", "scheduler-unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			a, _, stderr := sourceLogin(t, map[string]string{}, scenario != "legacy")
			if scenario != "no-sync" {
				a.Args = []string{"login"}
			}
			if scenario == "alternate" {
				a.LookupEnv = func(key string) string {
					if key == "WHERETOKEN_EXTRA_ROOTS" {
						return "fixture"
					}
					return ""
				}
			}
			fixture, _, calls := fakeAutoScheduler(t, "linux")
			a.GOOS, a.UserHome, a.Executable, a.Euid, a.RunCmd = fixture.GOOS, fixture.UserHome, fixture.Executable, fixture.Euid, fixture.RunCmd
			if scenario == "scheduler-unavailable" {
				a.RunCmd = func(string, ...string) error { return errors.New("secret path") }
			}
			stdout := new(strings.Builder)
			a.Stdout = stdout
			do := a.HTTPDo
			uploaded := false
			a.HTTPDo = func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/api/v1/devices/self/usage-source":
					return jsonRes(200, map[string]string{"device_id": approvedDevice})
				case "/api/v1/sync/batch":
					if len(*calls) != 0 {
						t.Fatal("scheduler started before initial sync")
					}
					uploaded = true
					if scenario == "failed-sync" {
						return jsonRes(500, nil)
					}
					return jsonRes(200, map[string]any{"ok": true})
				case "/api/v1/sync/public-profile":
					return jsonRes(200, map[string]any{"ok": true})
				default:
					return do(req)
				}
			}
			want := ExitOK
			if scenario == "failed-sync" {
				want = ExitFail
			}
			if code := a.Run(); code != want || uploaded == (scenario == "no-sync") {
				t.Fatalf("exit=%d uploaded=%v stdout=%s stderr=%s", code, uploaded, stdout, stderr)
			}
			if autoSyncScheduled(a.Home) != (scenario == "approved") {
				t.Fatalf("wrong registration stdout=%s stderr=%s", stdout, stderr)
			}
			if scenario == "scheduler-unavailable" && (!strings.Contains(stderr.String(), "sync auto") || strings.Contains(stderr.String(), "secret path")) {
				t.Fatal("missing safe warning", stderr)
			}
			if scenario == "no-sync" && (len(*calls) != 0 || strings.Contains(stdout.String(), "every 30 minutes")) {
				t.Fatal("no-sync enabled a schedule")
			}
			if scenario == "approved" {
				if !strings.Contains(strings.Split(stdout.String(), "Waiting for approval")[0], "every 30 minutes") {
					t.Fatal("missing pre-approval privacy disclosure")
				}
				a.Args = []string{"logout"}
				if code := a.Run(); code != ExitOK || autoSyncScheduled(a.Home) {
					t.Fatalf("logout exit=%d stderr=%s", code, stderr)
				}
			}
		})
	}
}

func TestAutoScheduleUninstallRequiresSuccessfulCleanup(t *testing.T) {
	a, root, _ := fakeAutoScheduler(t, "linux")
	a.Args = []string{"uninstall"}
	exe := filepath.Join(root, "wheretoken")
	if err := os.WriteFile(exe, nil, 0700); err != nil {
		t.Fatal(err)
	}
	a.Executable = func() (string, error) { return exe, nil }
	if err := a.scheduleAutoSync(a.Home, true); err != nil {
		t.Fatal(err)
	}
	run := a.RunCmd
	a.RunCmd = func(string, ...string) error { return errors.New("unavailable") }
	if code := a.Run(); code != ExitFail {
		t.Fatal("uninstall ignored a scheduler error")
	}
	if _, err := os.Stat(exe); err != nil {
		t.Fatal("binary removed before disabling task")
	}
	a.RunCmd = run
	if code := a.Run(); code != ExitOK || autoSyncScheduled(a.Home) {
		t.Fatal("uninstall retry failed")
	}
	if _, err := os.Stat(exe); !os.IsNotExist(err) {
		t.Fatal("binary survived uninstall")
	}
}

func TestAutoScheduleRetiresOnlyTheReplacedGrant(t *testing.T) {
	a, _, calls := fakeAutoScheduler(t, "linux")
	old := credstore.Pairing{DeviceID: "same-device", Token: "first"}
	active := credstore.Pairing{DeviceID: "same-device", Token: "replacement"}
	if err := autoSave(a.Home, "grant", autoGrant{Pair: pairGeneration(active)}); err != nil {
		t.Fatal(err)
	}
	if err := a.scheduleAutoSync(a.Home, true); err != nil {
		t.Fatal(err)
	}
	n := len(*calls)
	a.removePairingSchedule(a.Home, old)
	if !autoSyncScheduled(a.Home) || privateStatus(a.Home).State == "off" || len(*calls) != n {
		t.Fatal("stale logout removed the replacement task")
	}
	a.removePairingSchedule(a.Home, active)
	if autoSyncScheduled(a.Home) || privateStatus(a.Home).State != "off" || len(*calls) == n {
		t.Fatal("matching logout left an active task")
	}
}

func TestAutoScheduleOfflineActionsStayLocal(t *testing.T) {
	for action, want := range map[string]int{"tick": ExitOK, "status": ExitOK, "off": ExitOK, "on": ExitUsage, "check": ExitUsage} {
		t.Run(action, func(t *testing.T) {
			a, _, calls := fakeAutoScheduler(t, "linux")
			a.Args = []string{"sync", "auto", action, "--offline"}
			a.HTTPDo = func(*http.Request) (*http.Response, error) { t.Fatal("offline network access"); return nil, nil }
			if code := a.Run(); code != want || len(*calls) != 0 {
				t.Fatalf("exit=%d calls=%v", code, *calls)
			}
		})
	}
}
