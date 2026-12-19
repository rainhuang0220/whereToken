package report

import (
	"strconv"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

// Keep the public Build surface and fixture identical across versions.
func BenchmarkWeeklyReport(b *testing.B) {
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	rows := make([]event.UsageEvent, 4000)
	for i := range rows {
		rows[i] = event.UsageEvent{Source: "claude", Vendor: "anthropic", Model: "claude-sonnet-4-6", RequestID: strconv.Itoa(i), SessionID: strconv.Itoa(i / 4), Workspace: strconv.Itoa(i % 10), Timestamp: now.AddDate(0, 0, -(i % 7)), Miss: 101, CacheRead: 91, Output: 7, Quality: event.QualityAuthoritative}
	}
	f := Filter{From: now.AddDate(0, 0, -6), To: now.AddDate(0, 0, 1), Days: 7}
	b.ReportAllocs()
	for b.Loop() {
		got, err := Build(rows, nil, nil, f, now, time.UTC)
		if err != nil || got.Total != 796000 || got.Requests != 4000 || len(got.Models) != 1 {
			b.Fatalf("report mismatch: %d/%d %v", got.Total, got.Requests, err)
		}
	}
}
