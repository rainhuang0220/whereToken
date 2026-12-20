package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/credstore"
)

// Use the native plist decoder and a temporary Homebrew layout. All launchctl
// and brew operations remain mocked, including the upgrade itself.
func TestAutoScheduleDarwinSurvivesBrewUpgrade(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses macOS plutil")
	}
	a, home, calls := fakeAutoScheduler(t, "darwin")
	prefix := filepath.Join(home, "A & B's % 测试")
	stable := filepath.Join(prefix, "bin", "wheretoken")
	if err := os.MkdirAll(filepath.Dir(stable), 0700); err != nil {
		t.Fatal(err)
	}
	install := func(version string) string {
		t.Helper()
		p := filepath.Join(prefix, "Cellar", "wheretoken", version, "bin", "wheretoken")
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho "+version+" \"$@\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(p, stable); err != nil {
			t.Fatal(err)
		}
		return p
	}
	old := install("0.7.1")
	a.Executable = func() (string, error) { return old, nil }
	if err := a.scheduleAutoSync(a.Home, true); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", autoSyncLabel+".plist")
	program := func() []string {
		t.Helper()
		out, err := exec.Command("/usr/bin/plutil", "-extract", "ProgramArguments", "json", "-o", "-", plist).CombinedOutput()
		var args []string
		if err != nil || json.Unmarshal(out, &args) != nil || !slices.Equal(args, []string{stable, "sync", "auto", "tick"}) {
			t.Fatalf("invalid launchd program: %s, %v", out, err)
		}
		return args
	}
	program()
	record := a.RunCmd
	a.RunCmd = func(cmd string, args ...string) error {
		if cmd == "brew" && slices.Equal(args, []string{"upgrade", "wheretoken"}) {
			if err := os.Remove(stable); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(old); err != nil {
				t.Fatal(err)
			}
			install("0.7.2")
		}
		return record(cmd, args...)
	}
	if a.runUpdate(true) != ExitOK {
		t.Fatal("fixture upgrade failed", *calls)
	}
	args := program()
	out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "0.7.2 sync auto tick" {
		t.Fatalf("agent lost its command after upgrade: %s %v", out, err)
	}
}

func TestAutoScheduleNoSyncReloginRetiresPreviousTask(t *testing.T) {
	for _, denied := range []bool{false, true} {
		t.Run(map[bool]string{true: "denied", false: "approved"}[denied], func(t *testing.T) {
			fixture, _, calls := fakeAutoScheduler(t, "darwin")
			before := priorPairing()
			before[credstore.KeyDeviceID] = previousSource
			a, _, stderr := sourceLogin(t, before, true)
			a.UserHome, a.Executable, a.Uid, a.Euid, a.RunCmd = fixture.UserHome, fixture.Executable, fixture.Uid, fixture.Euid, fixture.RunCmd
			h := a.Home
			pair, err := a.syncCreds(h)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = a.usageBinding(h, pair, a.hostedBase()); err != nil {
				t.Fatal(err)
			}
			if err = a.enableAutoSync(h, pair); err != nil {
				t.Fatal(err)
			}
			do := a.HTTPDo
			a.HTTPDo = func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/api/v1/devices/self/usage-source":
					return jsonRes(200, map[string]string{"device_id": previousSource})
				case "/api/v1/pair/status":
					if denied {
						return jsonRes(200, map[string]string{"status": "denied"})
					}
				}
				return do(req)
			}
			want := ExitOK
			if denied {
				want = ExitFail
			}
			if code := a.Run(); code != want || autoSyncScheduled(h) != denied {
				t.Fatalf("re-pair --no-sync: exit=%d calls=%v err=%s", code, *calls, stderr)
			}
			if strings.Contains(strings.Join(*calls, " "), "bootout") == denied {
				t.Fatal("wrong launchd cleanup", *calls)
			}
			if !denied {
				if _, err := os.Stat(autoFile(h, "grant")); !os.IsNotExist(err) {
					t.Fatal("old permission survived login --no-sync")
				}
				a.Args = []string{"sync", "auto", "tick"}
				if a.Run() != ExitOK {
					t.Fatal("a late wake did not exit quietly")
				}
			}
		})
	}
}
