package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

var errAutoSync = errors.New("private sync unavailable")
var errAutoBusy = errors.New("private sync busy")
var errAutoPaused = errors.New("private sync paused")

// A grant is specific to one credential generation, service, ledger and local
// calendar. Copying preferences alone cannot authorize another installation.
type autoGrant struct {
	Pair, Ledger, Calendar string
}

func autoFile(h adapter.Home, name string) string {
	return filepath.Join(filepath.Dir(autoScheduleMarker(h)), name)
}
func autoRead(h adapter.Home, name string, v any) bool {
	f, err := os.Open(autoFile(h, name))
	if err != nil {
		return false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 65537))
	return err == nil && len(raw) <= 65536 && json.Unmarshal(raw, v) == nil
}
func autoSave(h adapter.Home, name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil || len(data) > 65536 || writePrivateFile(autoFile(h, name), data) != nil {
		return errAutoSync
	}
	return nil
}
func pairGeneration(p credstore.Pairing) string {
	raw, _ := json.Marshal(p)
	return serviceID(string(raw))
}
func (a *App) autoGrant(h adapter.Home, p credstore.Pairing) (autoGrant, string, error) {
	binding, err := a.readUsageBinding(h, p, a.hostedBase())
	if err != nil || binding == "" {
		return autoGrant{}, "", errSourceIdentity
	}
	return autoGrant{pairGeneration(p), serviceID(binding), calendarID(a.Loc)}, binding, nil
}

func (a *App) enableAutoSync(h adapter.Home, p credstore.Pairing) error {
	if a.alternateUsage(Flags{}) || a.envOffline() || a.LookupEnv("WHERETOKEN_NO_INDEX") == "1" {
		return errAutoSync
	}
	release, err := proclock.Lock(autoFile(h, "lock"))
	if err != nil {
		return errAutoSync
	}
	defer release()
	grant, _, err := a.autoGrant(h, p)
	if err != nil {
		return err
	}
	if err = a.pairings(h).WithCurrent(p, func() error {
		if err := os.Remove(autoFile(h, "status")); err != nil && !os.IsNotExist(err) {
			return errAutoSync
		}
		return autoSave(h, "grant", grant)
	}); err != nil {
		return errAutoSync
	}
	if err = a.scheduleAutoSync(h, true); err != nil {
		_ = os.Remove(autoFile(h, "grant"))
		return errAutoSchedule
	}
	return nil
}

func (a *App) disableAutoSync(h adapter.Home) error {
	return a.disableAutoSyncFor(h, credstore.Pairing{})
}
func (a *App) disableAutoSyncFor(h adapter.Home, p credstore.Pairing) error {
	release, err := proclock.Lock(autoFile(h, "lock"))
	if err != nil {
		return errAutoSync
	}
	defer release()
	var grant autoGrant
	if p.Token != "" && autoRead(h, "grant", &grant) && grant.Pair != pairGeneration(p) {
		return nil
	}
	// Revoke before consulting the OS. Even a stranded task will do nothing.
	if err := os.Remove(autoFile(h, "grant")); err != nil && !os.IsNotExist(err) {
		return errAutoSync
	}
	return a.scheduleAutoSync(h, false)
}

type autoDifference struct {
	Tool      string              `json:"tool"`
	Scope     syncagg.SourceScope `json:"scope"`
	LocalOnly int                 `json:"local_only_days,omitempty"`
	CloudOnly int                 `json:"cloud_only_days,omitempty"`
	Changed   int                 `json:"different_days,omitempty"`
	Blocked   bool                `json:"blocked,omitempty"`
}
type autoStatus struct {
	Preserved   int               `json:"preserved_history_days,omitempty"`
	Undated     []syncagg.Undated `json:"undated_local_only,omitempty"`
	State       string            `json:"state"`
	Checked     int64             `json:"last_attempt,omitempty"`
	Verified    int64             `json:"last_verified,omitempty"`
	Retry       int64             `json:"retry_after,omitempty"`
	Compared    int               `json:"compared_sources,omitempty"`
	Sent        int               `json:"sent_days,omitempty"`
	Repairs     []string          `json:"repair_ids,omitempty"`
	Differences []autoDifference  `json:"differences,omitempty"`
}
type autoCheckpoint struct {
	InventoryHash string
	CursorSource  string
	Zone          string
	FullRead      int64
	autoStatus
	Stamp    string
	Failures int
}

func privateStatus(h adapter.Home) autoStatus {
	var grant autoGrant
	if !autoRead(h, "grant", &grant) || !syncagg.ValidReviewID(grant.Pair) {
		return autoStatus{State: "off"}
	}
	if !autoSyncScheduled(h) {
		return autoStatus{State: "unscheduled"}
	}
	var cp autoCheckpoint
	if !autoRead(h, "status", &cp) {
		return autoStatus{State: "pending"}
	}
	return cp.autoStatus
}
func (a *App) printAutoStatus(s autoStatus, asJSON bool) {
	if asJSON {
		_ = json.NewEncoder(a.Stdout).Encode(s)
		return
	}
	fmt.Fprintf(a.Stdout, "私人同步 · %s · 核对 %d 个来源 · 已发送 %d 个来源日\n", s.State, s.Compared, s.Sent)
	if s.Verified > 0 {
		fmt.Fprintln(a.Stdout, "上次核对一致", time.Unix(s.Verified, 0).In(a.Loc).Format(time.RFC3339))
	}
	if s.Preserved > 0 {
		fmt.Fprintf(a.Stdout, "保留之前核实的历史计数 · %d 个来源日\n", s.Preserved)
	}
	for _, g := range s.Undated {
		fmt.Fprintf(a.Stdout, "%s · 缺少日期，仅留本机", g.Tool)
		if g.Requests > 0 {
			fmt.Fprintf(a.Stdout, " · %d 个请求", g.Requests)
		}
		if g.Turns > 0 {
			fmt.Fprintf(a.Stdout, " · %d 个回合", g.Turns)
		}
		if g.Tokens > 0 {
			fmt.Fprintf(a.Stdout, " · %d Token", g.Tokens)
		}
		fmt.Fprintln(a.Stdout)
	}
	for _, v := range s.Differences {
		fmt.Fprintf(a.Stdout, "%s (%s) · 仅本机 %d 天 · 仅云端 %d 天 · 不一致 %d 天", v.Tool, v.Scope, v.LocalOnly, v.CloudOnly, v.Changed)
		if v.Blocked {
			fmt.Fprint(a.Stdout, " · 已保留待核实")
		}
		fmt.Fprintln(a.Stdout)
	}
}

func (a *App) runAutoSync(f Flags, h adapter.Home) int {
	var err error
	switch f.AutoSync {
	case "status":
		a.printAutoStatus(privateStatus(h), f.JSON)
		return ExitOK
	case "off":
		err = a.disableAutoSync(h)
	case "tick", "check":
		if f.Offline || a.alternateUsage(f) || a.LookupEnv("WHERETOKEN_NO_INDEX") == "1" {
			if f.AutoSync == "tick" {
				return ExitOK
			}
			err = errAutoSync
			break
		}
		var s autoStatus
		s, err = a.privateWake(h, f.AutoSync == "check")
		if f.AutoSync == "tick" {
			if err == nil || errors.Is(err, errAutoBusy) {
				return ExitOK
			}
			return ExitFail
		}
		a.printAutoStatus(s, f.JSON)
	case "on":
		if a.alternateUsage(f) {
			err = errAutoSync
			break
		}
		var pair credstore.Pairing
		pair, err = a.syncCreds(h)
		if err == nil {
			err = a.enableAutoSync(h, pair)
		}
	}
	if err != nil {
		fmt.Fprintln(a.Stderr, "私人同步未完成，请检查配对、账本及服务状态")
		return ExitFail
	}
	if f.AutoSync != "check" {
		a.printAutoStatus(privateStatus(h), false)
	}
	return ExitOK
}

func (a *App) privateWake(h adapter.Home, check bool) (autoStatus, error) {
	var current autoGrant
	if !check && (!autoSyncScheduled(h) || !autoRead(h, "grant", &current) || !syncagg.ValidReviewID(current.Pair)) {
		return autoStatus{State: "off"}, nil
	}
	release, ok, err := proclock.TryLock(autoFile(h, "lock"))
	if err != nil || !ok {
		return autoStatus{State: "busy"}, errAutoBusy
	}
	defer release()
	if !check && (!autoSyncScheduled(h) || !autoRead(h, "grant", &current)) {
		return autoStatus{State: "off"}, nil
	}
	now := a.Now().Unix()
	var last autoCheckpoint
	if !check {
		autoRead(h, "status", &last)
	}
	stamp, err := a.privateStamp(h)
	if err == errAutoBusy {
		return autoStatus{State: "busy"}, err
	}
	if !check && err == nil && stamp == last.Stamp && last.Checked <= now &&
		(last.State == "verified" && now-last.Checked < 3600 || last.Retry > now && last.Retry <= now+6*3600) {
		return last.autoStatus, nil
	}
	s := autoStatus{State: "failed", Checked: now, Verified: last.Verified}
	cp := autoCheckpoint{Stamp: stamp}
	if err == nil {
		err = a.verifyPrivate(h, current, check, last, &cp, &s)
	}
	if err != nil {
		s.State = "failed"
		if errors.Is(err, errAutoPaused) {
			s.State = "paused"
		}
		if errors.Is(err, errSourceIdentity) {
			s.State = "binding"
		}
	} else if len(s.Differences) > 0 {
		s.State = "attention"
	} else if s.Compared == 0 {
		s.State = "empty"
	} else {
		s.State = "verified"
		s.Verified = now
	}
	if !check {
		cp.autoStatus = s
		if s.State != "verified" {
			cp.Failures = min(5, max(0, last.Failures)+1)
			cp.Retry = now + min(6*3600, int64(1800)<<(cp.Failures-1))
		}
		if e := autoSave(h, "status", cp); e != nil {
			return s, e
		}
	}
	return s, err
}

func autoNote(s autoStatus, now time.Time) string {
	switch s.State {
	case "off":
		return ""
	case "verified", "empty":
		if now.Unix()-s.Checked < 3*3600 && s.Checked <= now.Unix() {
			if len(s.Undated) > 0 {
				return "私人同步 · 仅核对有日期的汇总，缺少日期的记录保留在本机 · wheretoken sync auto status"
			}
			return ""
		}
		return "私人同步 · 核对结果已过期，当前显示本机记录"
	case "attention":
		return fmt.Sprintf("私人同步 · %d 个来源待核实，已保留历史 · wheretoken sync auto status", len(s.Differences))
	case "paused":
		return "私人同步 · 云端删除后已暂停，当前显示本机记录"
	case "binding":
		return "私人同步 · 配对、账本或时区待确认，已暂停写入"
	case "pending":
		return "私人同步 · 等待首次自动核对"
	default:
		return "私人同步 · 上次核对未完成，当前显示本机记录 · wheretoken sync auto status"
	}
}
