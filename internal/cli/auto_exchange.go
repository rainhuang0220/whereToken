package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

type privateExchange struct {
	*App
	h              adapter.Home
	pair           credstore.Pairing
	binding, stamp string
}

func (x privateExchange) unchanged() bool {
	got, err := x.storageStamp(x.h)
	return err == nil && got == x.stamp
}

var errReviewRequired = errors.New("private review required")

type calendarConflict string

func (calendarConflict) Error() string { return "usage timezone mismatch" }

func (x privateExchange) post(route string, input any, result *syncagg.Inventory) error {
	body, err := json.Marshal(input)
	if err != nil || len(body) > 2<<20 {
		return errAutoSync
	}
	req, err := http.NewRequest(http.MethodPost, x.hostedBase()+"/api/v1/sync/"+route, bytes.NewReader(body))
	if err != nil {
		return errAutoSync
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WhereToken-Usage-Source", x.binding)
	req.Header.Set("Authorization", "Bearer "+x.pair.Token)
	resp, err := x.pairedDo(x.h, x.pair, x.doHTTP)(req)
	if err != nil {
		return errAutoSync
	}
	defer resp.Body.Close()
	if resp.StatusCode == 409 {
		switch {
		case resp.Header.Get("X-WhereToken-Sync") == "paused":
			return errAutoPaused
		case resp.Header.Get("X-WhereToken-Usage-Source") == "required":
			return errSourceIdentity
		case route == "inventory" && resp.Header.Get("X-WhereToken-Timezone") != "":
			return calendarConflict(resp.Header.Get("X-WhereToken-Timezone"))
		case route == "advance" && resp.Header.Get("X-WhereToken-Reconcile") == "required":
			return errReviewRequired
		}
	}
	if resp.StatusCode != http.StatusOK {
		return errAutoSync
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	if err != nil || len(raw) > 4<<20 || result != nil && json.Unmarshal(raw, result) != nil {
		return errAutoSync
	}
	return nil
}

func (x privateExchange) advance(p autoProjection, d privateDelta, s *autoStatus) (bool, error) {
	b := p.batch
	b.IdempotencyKey = serviceID(fmt.Sprintf("advance/%d/%s/%s/%s", x.Now().UnixNano(), d.Tool, d.Scope, d.version))
	if d.CloudOnly == 0 {
		b.DailyModelUsage = d.rows
		if d.Tool == "codex" && x.attachCorrectionReceipts(x.h, &b) != nil {
			return false, errAutoSync
		}
		if !x.unchanged() {
			return false, errAutoBusy
		}
		err := x.post("advance", syncagg.AdvanceRequest{InventoryRequest: p.request, Version: d.version, Batch: b}, nil)
		if err == nil {
			s.Sent += d.LocalOnly + d.Changed
			return true, nil
		}
		if err != errReviewRequired {
			return false, err
		}
	}
	b.DailyModelUsage = d.full
	b.CodexReceipts = nil
	b.IdempotencyKey = serviceID("review/" + b.IdempotencyKey)
	id, err := x.repairPrivateSource(x.h, x.pair, b, d.version, x.unchanged)
	if id != "" {
		s.Repairs = append(s.Repairs, id)
		if autoSave(x.h, "last-repair", s.Repairs) != nil {
			return true, errAutoSync
		}
	}
	return id != "", err
}

func (a *App) verifyPrivate(h adapter.Home, current autoGrant, check bool, last autoCheckpoint, cp *autoCheckpoint, s *autoStatus) error {
	pair, err := a.syncCreds(h)
	if err != nil {
		return errSourceIdentity
	}
	grant, binding, err := a.autoGrant(h, pair)
	if err != nil || !check && grant != current {
		return errSourceIdentity
	}
	key, _ := base64.RawURLEncoding.DecodeString(pair.HMAC)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	copyApp := *a
	x := privateExchange{&copyApp, h, pair, binding, cp.Stamp}
	// All private calls, including proof review, share a deadline. Check the
	// local generation after acquiring the pairing lock, immediately before IO.
	copyApp.HTTPDo = func(req *http.Request) (*http.Response, error) {
		if ctx.Err() != nil || !x.unchanged() {
			return nil, errAutoBusy
		}
		return a.doHTTP(req.WithContext(ctx))
	}
	// If both sides are unchanged, reading hundreds of thousands of events
	// again buys nothing. This shortcut cannot authorize a write. A full local
	// comparison is still mandatory daily and whenever either side changes.
	if !check && last.State == "verified" && cp.Stamp == last.Stamp && last.FullRead > 0 && s.Checked >= last.FullRead && s.Checked-last.FullRead < 86400 &&
		(last.CursorSource == "" || syncagg.ValidReviewID(last.CursorSource)) && syncagg.ValidReviewID(last.InventoryHash) {
		req := syncagg.InventoryRequest{DeviceID: pair.DeviceID, Timezone: last.Zone, CursorSource: last.CursorSource}
		var inv syncagg.Inventory
		err = x.post("inventory", req, &inv)
		if _, tz := err.(calendarConflict); err != nil && !tz {
			return err
		}
		if err == nil && x.unchanged() && inventoryHash(inv) == last.InventoryHash {
			cp.Zone, cp.CursorSource, cp.InventoryHash, cp.FullRead = last.Zone, last.CursorSource, last.InventoryHash, last.FullRead
			s.Compared = last.Compared
			s.Undated = last.Undated
			s.Preserved = last.Preserved
			return nil
		}
	}
	p, err := x.privateProjection(h, pair)
	if err != nil {
		return err
	}
	if got, err := a.privateStamp(h); err != nil || got != cp.Stamp {
		return errAutoBusy
	}
	var inv syncagg.Inventory
	err = x.post("inventory", p.request, &inv)
	if zone, ok := err.(calendarConflict); ok && a.Loc.String() == "Local" && len(zone) <= 64 &&
		!strings.Contains(string(zone), "..") && !strings.HasPrefix(string(zone), "/") {
		// A previously named calendar must produce exactly the same days.
		if loc, e := time.LoadLocation(string(zone)); e == nil && calendarID(a.Loc) == calendarID(loc) {
			copyApp.Loc = loc
			other, e := x.privateProjection(h, pair)
			if e != nil || syncagg.DayHash(p.batch.DailyModelUsage) != syncagg.DayHash(other.batch.DailyModelUsage) {
				return errAutoSync
			}
			p = other
			err = x.post("inventory", p.request, &inv)
		}
	}
	if err != nil {
		return err
	}
	// A reviewed move can leave new, unrelated dates pending. Permit one
	// further guarded advance, with fresh preconditions, then always verify.
	reviewed := map[autoKey]bool{}
	for round := 0; ; round++ {
		if !x.unchanged() {
			return errAutoBusy
		}
		work, err := p.compare(inv, key, s)
		if err != nil || check {
			return err
		}
		if len(work) == 0 {
			cp.Zone, cp.CursorSource, cp.InventoryHash, cp.FullRead = p.request.Timezone, p.request.CursorSource, inventoryHash(inv), s.Checked
			cp.Stamp = x.stamp
			return nil
		}
		if round >= 2 {
			return nil
		}
		var changed bool
		for _, d := range work {
			k := autoKey{d.Tool, d.Scope}
			if d.Blocked || round > 0 && (!reviewed[k] || d.CloudOnly != 0 || d.Changed != 0) {
				continue
			}
			before := len(s.Repairs)
			wrote, e := x.advance(p, d, s)
			reviewed[k] = e == nil && len(s.Repairs) > before
			changed = changed || wrote
			if e != nil && e != errPrivateRepair {
				return e
			}
			if !x.unchanged() {
				// Only an audited Cursor prefix can legitimately change the local side.
				if !wrote || d.Scope != syncagg.ScopeAccountGlobal {
					return errAutoBusy
				}
				next, e := a.privateStamp(h)
				if e != nil {
					return e
				}
				if g, _, e := a.autoGrant(h, pair); e != nil || g != grant {
					return errSourceIdentity
				}
				x.stamp = next
				p, e = x.privateProjection(h, pair)
				if e != nil {
					return e
				}
				break
			}
		}
		if !changed {
			return nil
		}
		inv = syncagg.Inventory{}
		if err = x.post("inventory", p.request, &inv); err != nil {
			return err
		}
	}
}
func inventoryHash(inv syncagg.Inventory) string {
	raw, _ := json.Marshal(inv)
	return serviceID(string(raw))
}
