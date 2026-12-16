package cursor

import (
	"context"
	"time"
)

// scheduledWindows starts with the most recent UTC span and, when needed,
// the preceding month. Up to two older uncovered windows rotate through the
// remaining dates across watch slots. The caller still reports the complete
// lookback so the skipped dates remain visible as gaps.
func scheduledWindows(windows, all []usageSpan, now time.Time) []usageSpan {
	if len(all) == 0 || len(windows) < 2 {
		return windows
	}
	selected := []usageSpan{windows[len(windows)-1]}
	older := windows[:len(windows)-1]
	// The newest unfinished span is collected on every slot. A clipped tail
	// of the previous month does not share that month's original start, so
	// matching the start would leave 2026-11-24..30 waiting on the rotation.
	utc := now.UTC()
	recent := time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	if len(older) > 0 && !older[len(older)-1].end.Before(recent) {
		selected = append(selected, older[len(older)-1])
		older = older[:len(older)-1]
	}
	if len(older) > 0 {
		// Splitting month tails can produce exactly 17 gaps. Advance one
		// step per UTC date so no batch size can trap a fixed daily slot.
		slot := utc.Unix()/86400 + int64(utc.Hour()/8)*2
		index := (slot%int64(len(older)) + int64(len(older))) % int64(len(older))
		const olderBatch = 2
		for n := 0; n < olderBatch && n < len(older); n++ {
			selected = append(selected, older[(int(index)+n)%len(older)])
		}
	}
	return selected
}

func (a Adapter) requestContext() context.Context {
	if a.collectionContext != nil {
		return a.collectionContext
	}
	return context.Background()
}
