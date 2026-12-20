package ledger

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

// Synthetic fork: A, AB, ABC and AD. Each session has a different birth
// time and one new prompt. B, C and D all replay A, C also replays B.
func archivedGrokEvents() []event.UsageEvent {
	stamp := func(i int) time.Time { return at(2).Add(time.Duration(i) * time.Minute) }
	id := func(i int) string {
		ms := stamp(i).UnixMilli()
		return fmt.Sprintf("%08x-%04x-7000-8000-000000000000", ms>>16, ms&65535)
	}
	var events []event.UsageEvent
	for i, history := range [][]int{{0}, {0, 1}, {0, 1, 2}, {0, 3}} {
		s := id(i * 3)
		for _, j := range history {
			row := ev("grok", s, s+":"+id(j*3+1), int64(100+j))
			row.Timestamp = stamp(j*3 + 2)
			row.Derivation = event.DeriveDerived
			row.Reasoning = 7
			events = append(events, row)
		}
	}
	return events
}

func TestGrokArchivedFork(t *testing.T) {
	l := openTest(t)
	rows := archivedGrokEvents()
	if err := l.Import(rows, 0); err != nil {
		t.Fatal(err)
	}
	const drop = 3*101 + 102
	for i := 0; i < 2; i++ {
		if i > 0 {
			if err := l.CommitUsage(rows); err != nil {
				t.Fatal(err)
			}
		}
		n, tokens, err := l.ReconcileGrok(nil)
		if err != nil || n != 4*(1-i) || tokens != int64(drop*(1-i)) {
			t.Fatal(n, tokens, err)
		}
		visible, err := l.WithoutGrokReplays(append([]event.UsageEvent{}, rows...))
		if err != nil || len(visible) != 4 || tokensOf(visible) != 410 {
			t.Fatal(len(visible), tokensOf(visible), err)
		}
		restored, err := l.Unseen(nil)
		if err == nil {
			restored, err = l.WithoutGrokReplays(restored)
		}
		if err != nil || len(restored) != 4 || tokensOf(restored) != 410 {
			t.Fatal(len(restored), tokensOf(restored), err)
		}
		reason, delta, ok, err := l.CorrectionPermit()
		if err != nil || !ok || delta != drop || reason != "grok_archived_prefix_replay" {
			t.Fatal(reason, delta, ok, err)
		}
	}
	for _, i := range []int{1, 3, 4, 6} {
		id, _ := Key(rows[i])
		if ok, err := l.Revert(id, "user"); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	if n, tokens, err := l.ReconcileGrok(nil); err != nil || n != 0 || tokens != 0 {
		t.Fatal(n, tokens, err)
	}
	restored, err := l.Unseen(nil)
	if err != nil || tokensOf(restored) != tokensOf(rows) {
		t.Fatal(err, tokensOf(restored))
	}
	if _, _, ok, err := l.CorrectionPermit(); err != nil || ok {
		t.Fatal(err, ok)
	}
}

func TestGrokArchiveRequiresCompleteUnambiguousEvidence(t *testing.T) {
	for _, name := range []string{
		"live", "incomplete import", "no root", "missing middle", "missing prefix",
		"no own request", "more than one new", "wrong model", "wrong timestamp",
		"same total", "reasoning", "call evidence", "degraded", "partial order",
		"bad uuid", "split prompt", "two owners", "explicit linkage", "omission",
		"stale hash", "previous revision", "overflow",
	} {
		t.Run(name, func(t *testing.T) {
			l := openTest(t)
			rows := archivedGrokEvents()
			var links map[string]string
			gaps := 0
			switch name {
			case "incomplete import":
				gaps = 1
			case "no root":
				rows = rows[1:]
			case "missing middle":
				rows = append(rows[:1], rows[3:]...)
			case "missing prefix":
				rows = append(rows[:3], rows[4:]...)
			case "no own request":
				rows = rows[:len(rows)-1]
			case "more than one new":
				extra := rows[7]
				extra.RequestID = extra.SessionID + ":" + strings.Replace(strings.Split(extra.RequestID, ":")[1], "7000", "7001", 1)
				extra.Timestamp = extra.Timestamp.Add(time.Second)
				rows = append(rows, extra)
			case "wrong model":
				rows[3].Model = "other"
			case "wrong timestamp":
				rows[3].Timestamp = rows[3].Timestamp.Add(time.Second)
			case "overflow":
				rows[7].Miss = math.MaxInt64
			case "same total":
				rows[3].Miss--
				rows[3].Output++
			case "reasoning":
				rows[3].Reasoning++
			case "call evidence":
				rows[3].GrokCalls = 2
			case "degraded":
				rows[4].Quality = event.QualityDegraded
			case "partial order":
				for _, i := range []int{0, 1, 3, 6} {
					rows[i].Timestamp = at(2).Add(3 * time.Minute)
				}
			case "bad uuid":
				for _, i := range []int{1, 2} {
					rows[i].SessionID = strings.Replace(rows[i].SessionID, "-7000-", "-4000-", 1)
					rows[i].RequestID = strings.Replace(rows[i].RequestID, "-7000-", "-4000-", 1)
				}
			case "split prompt":
				rows[4].RequestID += ":m"
			case "two owners":
				other := rows[0]
				other.SessionID = strings.Replace(other.SessionID, "-7000-", "-7001-", 1)
				other.RequestID = other.SessionID + ":" + strings.Split(other.RequestID, ":")[1]
				rows = append(rows, other)
			case "explicit linkage":
				links = map[string]string{rows[3].SessionID: "unavailable"}
			}
			if name == "live" {
				if err := l.CommitUsage(rows); err != nil {
					t.Fatal(err)
				}
			} else if err := l.Import(rows, gaps); err != nil {
				t.Fatal(err)
			}
			id, _ := Key(rows[4])
			switch name {
			case "omission":
				if _, err := l.db.Exec("INSERT INTO omissions(id,reason) VALUES(?,'reread')", id); err != nil {
					t.Fatal(err)
				}
			case "stale hash":
				if _, err := l.db.Exec("UPDATE facts SET miss=miss+1 WHERE id=?", id); err != nil {
					t.Fatal(err)
				}
			case "previous revision":
				if _, err := l.db.Exec("UPDATE facts SET parser_version=2 WHERE id=?", id); err != nil {
					t.Fatal(err)
				}
			}
			if n, tokens, err := l.ReconcileGrok(links); err != nil || n != 0 || tokens != 0 {
				t.Fatal(n, tokens, err)
			}
		})
	}
}

func TestGrokArchiveAtomicity(t *testing.T) {
	l := openTest(t)
	rows := archivedGrokEvents()
	if err := l.Import(rows, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := l.db.Exec(`CREATE TRIGGER interrupted BEFORE UPDATE ON facts
 WHEN NEW.source='grok' AND (SELECT count(*) FROM revisions)=2
 BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	if n, drop, err := l.ReconcileGrok(nil); err == nil || n != 0 || drop != 0 {
		t.Fatal(n, drop, err)
	}
	got, err := l.Status()
	if err != nil || got.Revisions != 0 || got.Tokens != tokensOf(rows) {
		t.Fatal(got, err)
	}
	if _, _, ok, err := l.CorrectionPermit(); err != nil || ok {
		t.Fatal(ok, err)
	}
}

func TestGrokArchiveAndLinkedReplaysCoexist(t *testing.T) {
	l := openTest(t)
	if err := l.Import(archivedGrokEvents(), 0); err != nil {
		t.Fatal(err)
	}
	if err := l.CommitUsage([]event.UsageEvent{ev("grok", "a", "a:prompt", 12), ev("grok", "b", "b:prompt", 12)}); err != nil {
		t.Fatal(err)
	}
	if n, drop, err := l.ReconcileGrok(map[string]string{"b": "a"}); err != nil || n != 5 || drop != 418 {
		t.Fatal(n, drop, err)
	}
	for reason, want := range map[string]int{"grok_archived_prefix_replay": 4, "grok_resumed_subagent_replay": 1} {
		var n int
		if err := l.db.QueryRow("SELECT COUNT(*) FROM revisions WHERE reason=?", reason).Scan(&n); err != nil || n != want {
			t.Fatal(reason, n, err)
		}
	}
}
