package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
)

func mixedLine(minute int, kind string, tokens int, id string) string {
	return fmt.Sprintf(`{"timestamp":"2026-11-01T20:0%d:00Z","type":"event_msg","payload":{"type":"token_count","request_id":"%s","info":{"%s_token_usage":{"input_tokens":%d}}}}`+"\n", minute, id, kind, tokens)
}
func parseMixed(t *testing.T, body string) []event.UsageEvent {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "sessions", "rollout-test.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	var events []event.UsageEvent
	if err := (Adapter{}).Parse(adapter.SourceRoot{ID: "codex", Path: dir}, func(e event.UsageEvent) { events = append(events, e) }, func(event.TurnEvent) {}); err != nil {
		t.Fatal(err)
	}
	return events
}

func TestMixedCounters(t *testing.T) {
	total := func(i, n int) string { return mixedLine(i, "total", n, "") }
	last := func(i, n int) string { return mixedLine(i, "last", n, "") }
	start := total(0, 100) + last(1, 20)
	for _, tc := range []struct {
		name, body       string
		tokens, requests int64
	}{
		{"review", start + total(2, 120), 120, 2},
		{"partial", start + total(2, 145), 145, 3},
		{"independent calls", total(0, 100) + mixedLine(1, "last", 20, "a") + mixedLine(2, "last", 20, "b") + total(3, 140), 140, 3},
		{"repeated snapshot", start + last(1, 20) + total(2, 120) + total(3, 120), 120, 2},
		{"open tail", start, 120, 2},
		{"resume", start + total(2, 120) + last(3, 20) + total(4, 140), 140, 3},
		{"first last", last(0, 20) + total(1, 20), 20, 1},
		{"interrupted", start + `{"timestamp":"2026-11-01T20:02`, 120, 2},
		{"separate turns", last(0, 20) + `{"type":"response_item","payload":{"type":"message","role":"user"}}` + "\n" + last(2, 20), 40, 2},
		{"reset", total(0, 100) + total(1, 0) + total(2, 15), 115, 2},
		{"initial zero", total(0, 0) + last(1, 20) + total(2, 20), 20, 1},
		{"reset with last", total(0, 100) + total(1, 0) + last(2, 20) + total(3, 20), 120, 2},
		{"reset with last and residual", total(0, 100) + total(1, 0) + last(2, 20) + total(3, 45), 145, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := parseMixed(t, tc.body)
			got := metric.Aggregate(rows, nil).All
			if got.Total() != tc.tokens || got.Requests != tc.requests {
				t.Fatalf("tokens=%d requests=%d want %d/%d", got.Total(), got.Requests, tc.tokens, tc.requests)
			}
		})
	}
	rows := parseMixed(t, start+total(2, 120)+total(3, 145))
	lastRow := rows[len(rows)-1]
	if !strings.HasSuffix(lastRow.RequestID, "\x1f4") || lastRow.Miss != 25 {
		t.Fatalf("legacy sequence moved: %+v", lastRow)
	}
}

func TestMixedEvidenceBoundaries(t *testing.T) {
	total := func(i, n int) string { return mixedLine(i, "total", n, "") }
	last := func(i, n int) string { return mixedLine(i, "last", n, "") }
	for _, tc := range []struct {
		name, body string
		want       int64
		held       bool
	}{
		{"duplicate closed by total", total(0, 100) + last(1, 20) + last(2, 20) + total(3, 120), 120, false},
		{"tail without closing counter", total(0, 100) + last(1, 20), 120, false},
		{"incomplete snapshot", total(0, 100) + strings.Replace(total(1, 0), `"input_tokens":0`, "", 1) + total(2, 120), 120, false},
		{"same amount across turns", total(0, 100) + `{"type":"turn_context","payload":{"turn_id":"first"}}` + "\n" + last(1, 20) + `{"type":"turn_context","payload":{"turn_id":"second"}}` + "\n" + last(2, 20), 140, false},
		{"replayed call ID", total(0, 100) + mixedLine(1, "last", 20, "r") + total(2, 120) + mixedLine(3, "last", 20, "r"), 120, false},
		{"contradictory IDs", total(0, 100) + mixedLine(1, "last", 20, "r1") + mixedLine(2, "total", 120, "r2"), 140, true},
		{"missing timestamp", total(0, 100) + strings.Replace(last(1, 20), "2026-11-01T20:01:00Z", "", 1) + total(2, 120), 140, true},
		{"unordered", total(0, 100) + last(3, 20) + total(2, 120), 140, true},
		{"smaller unanchored total", last(0, 20) + total(1, 10), 20, true},
		{"nonzero decrease", total(0, 100) + total(1, 5), 100, true},
		{"insufficient delta", total(0, 100) + last(1, 20) + total(2, 110), 130, true},
		{"missing anchor", last(0, 20) + last(1, 20), 20, true},
		{"post-reset old high water", total(0, 100) + total(1, 0) + total(2, 10) + total(3, 120), 220, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, pending := Visible(parseMixed(t, tc.body))
			got := metric.Aggregate(rows, nil).All.Total()
			if got != tc.want || (pending > 0) != tc.held {
				t.Fatalf("got=%d held=%d want=%d held=%v", got, pending, tc.want, tc.held)
			}
		})
	}
}

func TestMixedComponentsAndDate(t *testing.T) {
	body := `{"timestamp":"2026-11-01T22:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":100,"cached_input_tokens":50,"output_tokens":20,"reasoning_output_tokens":10,"total_tokens":120}}}}
{"timestamp":"2026-11-01T23:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":20,"cached_input_tokens":4,"output_tokens":5,"reasoning_output_tokens":2,"total_tokens":25}}}}
{"timestamp":"2026-11-02T01:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":130,"cached_input_tokens":60,"output_tokens":30,"reasoning_output_tokens":13,"total_tokens":160},"last_token_usage":{"input_tokens":10,"cached_input_tokens":6,"output_tokens":5,"reasoning_output_tokens":1,"total_tokens":15}}}}
`
	rows, held := Visible(parseMixed(t, body))
	if held != 0 || len(rows) != 3 {
		t.Fatalf("got %d pending %d", len(rows), held)
	}
	last := rows[2]
	if last.Miss != 4 || last.CacheRead != 6 || last.Output != 5 || last.Reasoning != 1 || last.Timestamp.Day() != 2 || metric.Aggregate(rows, nil).All.Total() != 160 {
		t.Fatal(last)
	}
	bad := strings.Replace(body, `"cached_input_tokens":4`, `"cached_input_tokens":14`, 1)
	if _, held := Visible(parseMixed(t, bad)); held == 0 {
		t.Fatal("contradictory cache subcomponent accepted")
	}
}

func TestMixedKeepsLegacySuffixWithoutStoringPathsOrIDs(t *testing.T) {
	rows := parseMixed(t, mixedLine(0, "total", 100, "")+mixedLine(1, "last", 20, "private-a")+mixedLine(2, "last", 20, "private-b")+mixedLine(3, "total", 140, ""))
	want := []string{"1", "2", "v4-3", "3"}
	if len(rows) != len(want) {
		t.Fatal(len(rows))
	}
	for i, e := range rows {
		if e.RequestID != "rollout-test\x1f"+want[i] || e.SourceRoot != "" {
			t.Fatalf("row %d has unstable or non-local identity", i)
		}
	}
}

func TestMixedRequiresCompatibleDeclaredTotals(t *testing.T) {
	body := mixedLine(0, "total", 100, "") + strings.Replace(mixedLine(1, "last", 20, ""), `"input_tokens":20`, `"input_tokens":20,"total_tokens":4`, 1) + mixedLine(2, "total", 120, "")
	if _, held := Visible(parseMixed(t, body)); held == 0 {
		t.Fatal("contradictory total was reconciled")
	}
}
