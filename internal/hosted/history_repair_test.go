package hosted

import (
	"testing"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestHistoricalRepairReplay(t *testing.T) {
	f := reconciliationDevice(t, User{})
	row := f.row("grok", "model", 100, 1, syncagg.ScopeDeviceLocal)
	row.Requests = 3
	row.UserTurns = 8
	legacy := f.row("grok", "legacy", 0, 1, syncagg.ScopeDeviceLocal)
	legacy.Requests = 1
	f.send("PUT", "batch", f.batch(row, legacy), 200)
	partial := row
	partial.UserTurns = 0
	partial.Revision = 2
	f.send("PUT", "batch", f.batch(partial), 409)
	_, err := f.st.db.ExecContext(t.Context(), `INSERT INTO usage_history_repairs(user_id,device_id,tool,date,source_key_hash,repair_id,reason,before_json,stored_json,reported_json,applied_at) VALUES (?,?,?,?,?,REPEAT('c',64),'metadata','[]',?,?,NOW())`, f.user.ID, f.dev.ID, row.Tool, row.Date, row.SourceKeyHash, `[["openai","legacy",0,0,0,0,1,0],["openai","model",100,0,0,0,3,8]]`, `[["openai","model",100,0,0,0,3,0]]`)
	if err != nil {
		t.Fatal(err)
	}
	f.reconcile("plan", "", f.batch(partial), "unchanged")
	next := row
	next.Date = "2026-11-03"
	next.Miss = 75
	f.send("PUT", "batch", f.batch(partial, next), 200)
	f.send("PUT", "batch", f.batch(partial), 200)
	f.total("grok", 100)
	var turns, days int
	if err = f.st.db.QueryRow("SELECT SUM(user_turns),COUNT(*) FROM usage_daily_model WHERE user_id=?", f.user.ID).Scan(&turns, &days); err != nil || turns != 16 || days != 3 {
		t.Fatal(err, turns, days)
	}
	for _, delta := range []int64{1, -1} {
		wrong := partial
		wrong.Miss += delta
		wrong.UserTurns = 12
		wrong.Revision = 10
		f.send("PUT", "batch", f.batch(wrong, legacy), 409)
		f.reconcile("plan", "", f.batch(wrong), "blocked")
	}
	f.send("PUT", "batch", f.batch(partial, legacy), 409)
	second := independentDevice(t, f.user)
	other := second.row("grok", "model", 20, 1, syncagg.ScopeDeviceLocal)
	second.send("PUT", "batch", second.batch(other), 200)
	f.total("grok", 120)
	if err = f.st.DeleteUsage(t.Context(), f.user.ID); err != nil {
		t.Fatal(err)
	}
	if err = f.st.db.QueryRow("SELECT count(*) FROM usage_history_repairs WHERE user_id=?", f.user.ID).Scan(&days); err != nil || days != 0 {
		t.Fatal(err, days)
	}
}

// Even a malformed approval must never make a token change look like a
// metadata-only replay. Writer and exact counters are checked independently.
func TestHistoricalRepairRejectsDrift(t *testing.T) {
	r := syncagg.DailyModel{Tool: "codex", SourceScope: syncagg.ScopeDeviceLocal, SourceKeyHash: "one", Requests: 5, UserTurns: 4, Revision: 3, Miss: 7}
	other := r
	other.Model = "different"
	other.Miss = 0
	d := dayComparison{before: []syncagg.DailyModel{r, other}, writers: map[usageKey]int64{keyOf(r): 5, keyOf(other): 5}}
	p := r
	p.UserTurns = 0
	p.Requests = 4
	p.Revision = 4
	d.after = []syncagg.DailyModel{p}
	ok := func() bool { return d.matchesRepair(5, "one", historyCounters(d.before), historyCounters(d.after)) }
	if !ok() {
		t.Fatal("exact reported state rejected")
	}
	if d.matchesRepair(6, "one", historyCounters(d.before), historyCounters(d.after)) || d.matchesRepair(5, "two", historyCounters(d.before), historyCounters(d.after)) || d.matchesRepair(5, "one", "[]", historyCounters(d.after)) {
		t.Fatal("wrong owner or damaged state accepted")
	}
	d.before[1].Output = 1
	if ok() {
		t.Fatal("missing token row")
	}
	d.before[1] = other
	for _, change := range []func(*syncagg.DailyModel){
		func(x *syncagg.DailyModel) { x.Revision = 2 },
		func(x *syncagg.DailyModel) { x.Revision = 3 },
		func(x *syncagg.DailyModel) { x.Miss--; x.CacheRead++ },
		func(x *syncagg.DailyModel) { x.CacheCreate++ },
		func(x *syncagg.DailyModel) { x.Output++ },
		func(x *syncagg.DailyModel) { x.Requests = 6 },
		func(x *syncagg.DailyModel) { x.UserTurns = 5 },
		func(x *syncagg.DailyModel) { x.SourceScope = syncagg.ScopeAccountGlobal },
	} {
		d.after[0] = p
		change(&d.after[0])
		if ok() {
			t.Fatal("unexpected state accepted")
		}
	}
}
