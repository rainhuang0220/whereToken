package cli

import (
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
)

func finishCorrections(f *Flags, args []string) (Flags, error) {
	bad := usageError{msg: "usage: wheretoken [--home DIR] corrections [undo ID]"}
	for k := range f.seen {
		switch k {
		case "home", "offline", "h", "help":
		default:
			return Flags{}, bad
		}
	}
	if len(args) == 0 {
		return *f, nil
	}
	if len(args) != 2 || args[0] != "undo" || len(args[1]) != 64 || strings.ToLower(args[1]) != args[1] {
		return Flags{}, bad
	}
	if _, err := hex.DecodeString(args[1]); err != nil {
		return Flags{}, bad
	}
	f.CorrectionID = args[1]
	return *f, nil
}

// No scan, network request or credential reads. Only undo opens a writer.
func (a *App) runCorrections(home adapter.Home, id string) int {
	path, err := ledger.PathFor(home)
	if err != nil {
		fmt.Fprintln(a.Stderr, "local ledger unavailable")
		return ExitFail
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		if os.IsNotExist(err) && id == "" {
			fmt.Fprintln(a.Stdout, "No local ledger yet.")
			return ExitOK
		}
		fmt.Fprintln(a.Stderr, "local ledger unavailable")
		return ExitFail
	}
	if id != "" {
		unlock, ok, err := proclock.TryLock(a.scanLockPath(home))
		if err != nil || !ok {
			fmt.Fprintln(a.Stderr, "scan lock unavailable")
			return ExitFail
		}
		defer unlock()
		lg, err := ledger.Open(path)
		if err != nil {
			fmt.Fprintln(a.Stderr, "local ledger unavailable")
			return ExitFail
		}
		defer lg.Close()
		if changed, err := lg.UndoMixedCorrection(id); err != nil || !changed {
			fmt.Fprintln(a.Stderr, "could not undo this correction. Check wheretoken corrections for an active ID")
			return ExitFail
		}
		fmt.Fprintln(a.Stdout, "Restored the previous local Codex amount. Hosted history is unchanged.")
		return ExitOK
	}
	lg, err := ledger.OpenReadOnly(path)
	if err != nil {
		fmt.Fprintln(a.Stderr, "local ledger unavailable")
		return ExitFail
	}
	defer lg.Close()
	rows, err := lg.MixedCorrections()
	if err != nil {
		fmt.Fprintln(a.Stderr, "local correction history unavailable")
		return ExitFail
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Stdout, "No recorded Codex overlap corrections.")
		return ExitOK
	}
	fmt.Fprintln(a.Stdout, "Local Codex overlap corrections · event time · tokens before -> after")
	active := false
	for _, r := range rows {
		status := "inactive"
		if r.Active {
			status = "active"
			active = true
		}
		fmt.Fprintf(a.Stdout, "%s  %d -> %d  %s  %s\n", r.At.In(a.Loc).Format(time.RFC3339), r.Before, r.After, status, r.ID)
	}
	if active {
		fmt.Fprintln(a.Stdout, "To restore a previous amount locally, use wheretoken corrections undo ID. This can restore a duplicate.")
	}
	return ExitOK
}
