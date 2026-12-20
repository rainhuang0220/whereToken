package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func amendmentSample(p Plan) Amendment {
	d := p.Days[0]
	d.Reason = "retain_metadata"
	old := d.Before[0]
	old.Turns = 8
	old.Requests = 3
	d.Before = []Counter{{Vendor: "example", Model: "legacy", Requests: 1, Turns: 8}, old}
	prev := old
	prev.Requests = 2
	prev.Turns = 0
	d.Reported = []Counter{prev}
	other := d
	other.Date = "2020-01-03"
	p.Days = []Day{d, other}
	next := prev
	next.Miss = 100
	next.Requests = 1
	return Amendment{Previous: p, Tool: d.Tool, Date: d.Date, Evidence: strings.Repeat("c", 64), Reported: []Counter{next}}
}

func TestAmendmentStrictInput(t *testing.T) {
	valid := amendmentSample(sample())
	raw, _ := json.Marshal(valid)
	var a Amendment
	if !parseAmendment(raw, &a) {
		t.Fatal("valid amendment rejected")
	}
	for _, field := range []string{"Miss", "Read", "Create", "Output", "Requests", "Turns"} {
		i := bytes.LastIndex(raw, []byte(`"`+field+`":`))
		j := i + bytes.IndexAny(raw[i:], ",}")
		for _, edit := range []string{"null", "-1", "1.5", "0," + string(raw[i:j])} {
			var out Amendment
			b := string(raw[:i]) + `"` + field + `":` + edit + string(raw[j:])
			if parseAmendment([]byte(b), &out) {
				if _, err := out.replacement(lockedDay{Day: out.Previous.Days[0]}); err == nil {
					t.Fatalf("unsafe %s", field)
				}
			}
		}
		if parseAmendment(append(bytes.Clone(raw[:i-1]), raw[j:]...), &a) {
			t.Fatalf("omitted %s", field)
		}
	}
	for _, change := range []func(*Amendment){
		func(x *Amendment) { x.Reported[0].Turns++ },
		func(x *Amendment) { x.Reported[0].Requests++ },
		func(x *Amendment) { x.Reported[0].Create++ },
		func(x *Amendment) { x.Reported[0].Model = "different" },
		func(x *Amendment) { x.Evidence = x.Previous.Evidence },
		func(x *Amendment) { x.Previous.Days[0].Reason = "remove_replay" },
	} {
		m := amendmentSample(sample())
		change(&m)
		if _, err := m.replacement(lockedDay{Day: m.Previous.Days[0]}); err == nil {
			t.Fatal("unsafe amendment")
		}
	}
}

func TestAmendRetainedReplay(t *testing.T) {
	store, db, base := operatorFixture(t)
	ctx := t.Context()
	a := amendmentSample(base)
	p := a.Previous
	for _, d := range p.Days {
		var rows []syncagg.DailyModel
		for _, r := range d.Before {
			rows = append(rows, syncagg.DailyModel{Date: d.Date, Tool: d.Tool, SourceScope: syncagg.ScopeDeviceLocal, SourceKeyHash: d.Source, Vendor: r.Vendor, Model: r.Model, Miss: r.Miss, Requests: r.Requests, UserTurns: r.Turns, Revision: 1})
		}
		if err := store.ApplyUsage(ctx, p.User, p.Device, rows); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := run(ctx, db, p, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = run(ctx, db, p, parent, "", false); err != nil {
		t.Fatal(err)
	}
	amend := func(apply, undo string, check bool) (string, error) {
		return execute(ctx, db, p, apply, undo, check, parent, &a)
	}
	id, err := amend("", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = amend(parent, "", false); err == nil {
		t.Fatal("wrong approval accepted")
	}
	a.Date = p.Days[1].Date
	if _, err = amend(id, "", false); err == nil {
		t.Fatal("wrong target accepted")
	}
	a.Date = p.Days[0].Date
	if _, err = amend(id, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err = amend(id, "", false); err == nil {
		t.Fatal("applied twice")
	}
	if _, err = run(ctx, db, p, "", parent, false); err == nil {
		t.Fatal("parent reverted over amendment")
	}
	check := func() {
		if _, err := amend("", id, true); err != nil {
			t.Fatal(err)
		}
		var miss, requests, turns, other int
		err := db.QueryRow("SELECT SUM(miss),SUM(requests),SUM(user_turns),SUM(date<>? AND revision=1) FROM usage_daily_model WHERE user_id=?", a.Date, p.User).Scan(&miss, &requests, &turns, &other)
		if err != nil || miss != 300 || requests != 7 || turns != 32 || other != 2 {
			t.Fatal(miss, requests, turns, other, err)
		}
	}
	check()
	// Exact reduced report replays, with neither the request-only model nor
	// historical turns, must preserve the approved metadata across retries.
	incoming := syncagg.DailyModel{Date: a.Date, Tool: a.Tool, SourceScope: syncagg.ScopeDeviceLocal, SourceKeyHash: p.Days[0].Source, Vendor: "example", Model: "v1", Miss: 100, Requests: 1, Revision: 10}
	for i := 0; i < 2; i++ {
		if err := store.ApplyUsage(ctx, p.User, p.Device, []syncagg.DailyModel{incoming}); err != nil {
			t.Fatal(err)
		}
		check()
	}
	incoming.Miss = 200
	incoming.Requests = 2
	if err := store.ApplyUsage(ctx, p.User, p.Device, []syncagg.DailyModel{incoming}); err == nil {
		t.Fatal("stale replay accepted")
	}
	// Revision drift in any of the original days blocks the whole action.
	// A failed undo must leave the active approval undisturbed.
	for _, d := range p.Days {
		for _, delta := range []int{1, -1} {
			if _, err := db.Exec("UPDATE usage_daily_model SET revision=revision+? WHERE user_id=? AND date=?", delta, p.User, d.Date); err != nil {
				t.Fatal(err)
			}
			if delta == 1 {
				if _, err = amend("", id, false); err == nil {
					t.Fatal("revision drift accepted")
				}
			}
		}
		check()
	}
	if _, err = amend("", id, false); err != nil {
		t.Fatal(err)
	}
	if _, err = amend("", id, false); err == nil {
		t.Fatal("undone twice")
	}
	if _, err = amend(id, "", false); err == nil {
		t.Fatal("reused approval")
	}
	if _, err = run(ctx, db, p, "", parent, true); err != nil {
		t.Fatal("original batch did not recover", err)
	}
	if _, err = run(ctx, db, p, "", parent, false); err != nil {
		t.Fatal(err)
	}
}
