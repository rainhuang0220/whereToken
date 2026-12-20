package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

func TestReportSeparatesCursorAccountHistoryAndBrowser(t *testing.T) {
	a, out, stderr := testApp([]string{"--no-community", "--json"})
	h := testhome.New(t.TempDir())
	a.Home = h
	now := a.Now()
	if err := installBrowser(h, "linux", "/example", nil); err != nil {
		t.Fatal(err)
	}
	writeBrowserAttempt(h, "mismatch", now.Add(-24*time.Hour))
	events := []event.UsageEvent{
		{Source: "cursor", RequestID: "older", Timestamp: now.AddDate(-1, 0, 0), Miss: 100, SkipRequest: true, Quality: event.QualityDegraded, Derivation: event.DeriveRetained},
		{Source: "cursor", RequestID: "covered:new", Timestamp: now.Add(-16 * time.Hour), Miss: 250, SkipRequest: true, Quality: event.QualityAuthoritative, Derivation: event.DeriveProviderAPI},
		{Source: "cursor", RequestID: "cursor-api:measured-zero", Timestamp: now, SkipRequest: true, Quality: event.QualityAuthoritative, Derivation: event.DeriveProviderAPI},
		{Source: "cursor", RequestID: "local", Timestamp: now, Quality: event.QualityDegraded, Derivation: event.DeriveRaw},
	}
	a.Scan = func(adapter.Home) scan.Result {
		return scan.Result{Events: events, Summary: metric.Aggregate(events, nil)}
	}
	if a.Run() != ExitOK {
		t.Fatal(stderr)
	}
	var r struct {
		Total, Requests int
		Notes           []string
		Coverage        string
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	notes := strings.Join(r.Notes, "\n")
	if r.Total != 350 || r.Requests != 1 || r.Coverage != "partial" {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(notes, "最近有用量的账号记录日 2026-08-15") || !strings.Contains(notes, "缺失日期") || strings.Contains(notes, "需要已登录") || strings.Contains(notes, "2025-08-16") {
		t.Fatalf("misleading chronology or login status: %s", notes)
	}
	if !strings.Contains(notes, "Cursor 浏览器导入") || !strings.Contains(notes, "2026-08-15 07:00 UTC") || !strings.Contains(notes, "历史重叠不足") {
		t.Fatalf("missing browser attempt: %s", notes)
	}
}
