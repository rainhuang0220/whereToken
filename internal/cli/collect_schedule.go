package cli

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/proclock"
)

const collectorLabel = "io.github.rainhuang0220.wheretoken.collect"

var errCollectSchedule = errors.New("local collector unavailable")

func collectorEnabled(h adapter.Home) bool {
	b, err := os.ReadFile(collectPath(h, "enabled"))
	return err == nil && string(b) == collectorLabel
}

func (a *App) collectorCmd(name string, args ...string) error {
	if a.RunCmd != nil {
		return a.RunCmd(name, args...)
	}
	// Do not relay scheduler diagnostics containing installation paths.
	return exec.Command(name, args...).Run()
}

// Only remove files this installation owns. A failed unregister leaves a
// disabled tombstone so another off can retry, and tick remains a no-op.
func (a *App) scheduleCollector(h adapter.Home, on bool) error {
	home, err := a.userHome()
	if err != nil || home == "" || a.euid() == 0 {
		return errCollectSchedule
	}
	unlock, err := proclock.Lock(collectPath(h, "schedule.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	marker := collectPath(h, "enabled")
	pending := collectPath(h, "removing")
	enabled := collectorEnabled(h)
	if !on {
		if enabled {
			if err := os.Rename(marker, pending); err != nil {
				return err
			}
		}
		if b, err := os.ReadFile(pending); err != nil || string(b) != collectorLabel {
			if os.IsNotExist(err) {
				return nil
			}
			return errCollectSchedule
		}
		if err := a.changeSchedule(h, home, "", false); err != nil {
			return err
		}
		return os.Remove(pending)
	}
	if enabled {
		return nil
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		return errCollectSchedule
	}
	exe, err := a.refreshProgramPath()
	if err != nil || !filepath.IsAbs(exe) || strings.ContainsAny(exe, "\x00\r\n") {
		return errCollectSchedule
	}
	if err := writePrivateFile(marker, []byte(collectorLabel)); err != nil {
		return err
	}
	if err := a.changeSchedule(h, home, exe, true); err != nil {
		_ = os.Remove(marker)
		return err
	}
	return nil
}

func (a *App) changeSchedule(h adapter.Home, home, exe string, on bool) error {
	switch a.GOOS {
	case "darwin":
		path := filepath.Join(home, "Library", "LaunchAgents", collectorLabel+".plist")
		domain := fmt.Sprintf("gui/%d", a.uid())
		if !on {
			if err := a.collectorCmd("launchctl", "bootout", domain, path); err != nil {
				if a.collectorCmd("launchctl", "print", domain+"/"+collectorLabel) == nil {
					return err
				}
			}
			return removeCollectorFile(path)
		}
		body := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>` + collectorLabel + `</string>
<key>ProgramArguments</key><array><string>` + html.EscapeString(exe) + `</string><string>collect</string><string>tick</string></array>
<key>RunAtLoad</key><true/><key>StartInterval</key><integer>3600</integer>
<key>ProcessType</key><string>Background</string>
</dict></plist>
`
		if err := createCollectorFile(path, body); err != nil {
			return err
		}
		if err := a.collectorCmd("launchctl", "bootstrap", domain, path); err != nil {
			_ = os.Remove(path)
			return err
		}
		return nil
	case "linux":
		dir := h.XDGConfig("systemd/user")
		name := "wheretoken-collect"
		service, timer := filepath.Join(dir, name+".service"), filepath.Join(dir, name+".timer")
		ctl := func(args ...string) error { return a.collectorCmd("systemctl", append([]string{"--user"}, args...)...) }
		if !on {
			if err := ctl("disable", "--now", name+".timer"); err != nil {
				return err
			}
			if err := errors.Join(removeCollectorFile(service), removeCollectorFile(timer)); err != nil {
				return err
			}
			return ctl("daemon-reload")
		}
		// Both systemd specifiers and environment expansions must be literal.
		escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(exe)
		body := "[Service]\nType=oneshot\nExecStart=\"" + escaped + "\" collect tick\n"
		if err := createCollectorFile(service, body); err != nil {
			return err
		}
		if err := createCollectorFile(timer, "[Timer]\nOnStartupSec=60s\nOnCalendar=hourly\nPersistent=true\n[Install]\nWantedBy=timers.target\n"); err != nil {
			_ = os.Remove(service)
			return err
		}
		if ctl("daemon-reload") != nil || ctl("enable", "--now", name+".timer") != nil {
			_ = ctl("disable", "--now", name+".timer")
			_ = os.Remove(timer)
			_ = os.Remove(service)
			_ = ctl("daemon-reload")
			return errCollectSchedule
		}
		return nil
	case "windows":
		identity := sha256.Sum256([]byte(strings.ToLower(home)))
		task := fmt.Sprintf("whereToken-collect-%x", identity[:8])
		if !on {
			return a.collectorCmd("schtasks.exe", "/Delete", "/TN", task, "/F")
		}
		if strings.Contains(exe, `"`) {
			return errCollectSchedule
		}
		return a.collectorCmd("schtasks.exe", "/Create", "/SC", "HOURLY", "/TN", task, "/TR", `"`+exe+`" collect tick`, "/IT", "/RL", "LIMITED")
	}
	return errCollectSchedule
}
func createCollectorFile(path, body string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(body)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}
func removeCollectorFile(path string) error {
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
