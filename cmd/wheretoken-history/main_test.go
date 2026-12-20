package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/hosted"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func sample() Plan {
	c := Counter{Vendor: "example", Model: "v1", Miss: 200, Requests: 2, Turns: 1}
	n := c
	n.Miss = 100
	n.Requests = 1
	return Plan{User: 1, Device: 1, Evidence: strings.Repeat("a", 64), Days: []Day{{Date: "2020-01-02", Tool: "grok", Reason: "remove_replay", Source: strings.Repeat("b", 64), Before: []Counter{c}, Reported: []Counter{n}}}}
}
func TestReviewRequiresExplicitCounters(t *testing.T) {
	raw, _ := json.Marshal(sample())
	var out Plan
	if !parsePlan(raw, &out) {
		t.Fatal("valid plan rejected")
	}
	for _, into := range []string{"", "\"Read\":null,", "\"read\":0,", "\"Read\":0,\"Read\":0,", "\"Read\":-1,"} {
		if parsePlan([]byte(strings.Replace(string(raw), "\"Read\":0,", into, 1)), &out) {
			t.Fatal("unsafe counter accepted")
		}
	}
	if validRows([]Counter{{Miss: math.MaxInt64, Output: 1}}) {
		t.Fatal("overflow")
	}
	d := sample().Days[0]
	d.Reason = "retain_metadata"
	if d.valid() {
		t.Fatal("metadata reduction")
	}
	d.Reason = "replace_fixture"
	d.Reported[0] = Counter{Vendor: "example", Model: "v1"}
	if d.valid() {
		t.Fatal("zero fixture replacement")
	}
}

func operatorFixture(t *testing.T) (*hosted.Store, *sql.DB, Plan) {
	t.Helper()
	dsn := os.Getenv("WHERETOKEN_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("needs isolated MySQL")
	}
	ctx := context.Background()
	store, err := hosted.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err = store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	user, err := store.UpsertGitHubUser(ctx, hosted.GitHubIdentity{ID: time.Now().UnixNano(), Login: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.DeleteAccount(ctx, user.ID) })
	dev, _, err := store.InsertDevice(ctx, user.ID, hosted.DeviceMeta{})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p := sample()
	p.User = user.ID
	p.Device = dev.ID
	return store, db, p
}

func TestWithdrawOnlyDayKeepsUndo(t *testing.T) {
	store, db, p := operatorFixture(t)
	ctx := t.Context()
	day := &p.Days[0]
	day.Reason = "withdraw_fixture"
	day.Reported = []Counter{}
	row := syncagg.DailyModel{Date: day.Date, Tool: day.Tool, SourceScope: syncagg.ScopeDeviceLocal, SourceKeyHash: day.Source, Vendor: "example", Model: "v1", Miss: 200, Requests: 2, UserTurns: 1, Revision: 1}
	if err := store.ApplyUsage(ctx, p.User, p.Device, []syncagg.DailyModel{row}); err != nil {
		t.Fatal(err)
	}
	id, err := run(ctx, db, p, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = run(ctx, db, p, id, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err = run(ctx, db, p, "", id, true); err != nil {
		t.Fatal("check withdrawn day", err)
	}
	wrong := p
	wrong.Device++
	if _, err = run(ctx, db, wrong, "", id, false); err == nil {
		t.Fatal("restored into another device")
	}
	if _, err = run(ctx, db, p, "", id, false); err != nil {
		t.Fatal("undo withdrawn day", err)
	}
	if restored, err := run(ctx, db, p, "", "", false); err != nil || restored != id {
		t.Fatal("original image not restored", err)
	}
}

func TestOperatorRepairRoundTrip(t *testing.T) {
	store, db, p := operatorFixture(t)
	ctx := t.Context()
	var err error
	d := p.Days[0]
	d.Date = "2020-01-03"
	d.Reason = "withdraw_fixture"
	d.Reported = []Counter{}
	p.Days = append(p.Days, d)
	for _, day := range p.Days {
		r := syncagg.DailyModel{Date: day.Date, Tool: day.Tool, SourceScope: syncagg.ScopeDeviceLocal, SourceKeyHash: day.Source, Vendor: "example", Model: "v1", Miss: 200, Requests: 2, UserTurns: 1, Revision: 1}
		if err = store.ApplyUsage(ctx, p.User, p.Device, []syncagg.DailyModel{r}); err != nil {
			t.Fatal(err)
		}
	}
	total := func(want int64) {
		v, e := store.SumUsage(ctx, p.User, "2020-01-01", "2020-01-04")
		if e != nil || v["grok"] != want {
			t.Fatal(v, e)
		}
	}
	id, err := run(ctx, db, p, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	total(400)
	p.Days[1].Source = strings.Repeat("c", 64)
	if _, err = run(ctx, db, p, id, "", false); err == nil {
		t.Fatal("source drift accepted")
	}
	p.Days[1] = d
	if _, err = run(ctx, db, p, id, "", false); err != nil {
		t.Fatal(err)
	}
	total(100)
	if _, err = run(ctx, db, p, "", id, true); err != nil {
		t.Fatal(err)
	}
	if _, err = run(ctx, db, p, id, "", false); err == nil {
		t.Fatal("applied twice")
	}
	total(100)
	alter := func(revision int) {
		if _, e := db.Exec("UPDATE usage_daily_model SET revision=? WHERE user_id=?", revision, p.User); e != nil {
			t.Fatal(e)
		}
	}
	alter(3)
	if _, err = run(ctx, db, p, "", id, false); err == nil {
		t.Fatal("undo after revision drift")
	}
	total(100)
	alter(2)
	if _, err = run(ctx, db, p, "", id, false); err != nil {
		t.Fatal(err)
	}
	total(400)
	if _, err = run(ctx, db, p, "", id, false); err == nil {
		t.Fatal("reverted twice")
	}
	if _, err = run(ctx, db, p, id, "", false); err == nil {
		t.Fatal("spent digest committed")
	}
	total(400)
}
