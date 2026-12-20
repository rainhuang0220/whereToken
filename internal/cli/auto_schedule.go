package cli

import (
	"errors"
	"flag"
	"os"
	"path/filepath"

	"github.com/rainhuang0220/whereToken/internal/adapter"
)

const autoSyncLabel = "io.github.rainhuang0220.wheretoken.private-sync"

var errAutoSchedule = errors.New("private sync scheduler unavailable")

func autoScheduleMarker(h adapter.Home) string {
	return filepath.Join(h.XDGConfig("wheretoken"), "private-sync", "scheduled")
}

// Registration records ownership of the OS task only. Each tick must
// independently validate consent and the current pairing before syncing.
func autoSyncScheduled(h adapter.Home) bool {
	b, err := os.ReadFile(autoScheduleMarker(h))
	return err == nil && string(b) == autoSyncLabel
}

func (a *App) scheduleAutoSync(h adapter.Home, enable bool) error {
	if !enable {
		marker := autoScheduleMarker(h)
		_, current := os.Stat(marker)
		_, pending := os.Stat(filepath.Join(filepath.Dir(marker), "removing"))
		if os.IsNotExist(current) && os.IsNotExist(pending) {
			return nil
		}
	}
	// A simulated login in a test must never reach the user's task manager.
	if flag.Lookup("test.v") != nil && a.RunCmd == nil {
		return errAutoSchedule
	}
	if err := a.scheduleUserTask(h, enable, userSchedule{
		label: autoSyncLabel, name: "private-sync", command: "sync auto tick",
		intervalSeconds: 1800, calendar: "*-*-* *:00,30:00", windowsFrequency: []string{"MINUTE", "/MO", "30"},
		marker: autoScheduleMarker(h),
	}); err != nil {
		// Scheduler errors can contain installation paths and OS account names.
		return errAutoSchedule
	}
	return nil
}
