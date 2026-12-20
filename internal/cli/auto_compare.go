package cli

import (
	"cmp"
	"slices"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

type privateDelta struct {
	autoDifference
	version    string
	rows, full []syncagg.DailyModel
}

func (p autoProjection) compare(inv syncagg.Inventory, key []byte, s *autoStatus) ([]privateDelta, error) {
	known := map[string]bool{}
	for _, t := range adapter.Catalog() {
		known[t.ID] = true
	}
	remote := map[autoKey]syncagg.SourceDigest{}
	local := map[autoKey][]syncagg.DailyModel{}
	if inv.Sources == nil {
		return nil, errAutoSync
	}
	for _, src := range inv.Sources {
		k := autoKey{src.Tool, src.Scope}
		expected, err := syncagg.SourceKeyHash(key, k.tool, k.scope, p.request.DeviceID)
		if k.scope == syncagg.ScopeAccountGlobal && k.tool == "cursor" {
			expected = p.request.CursorSource
		} else if k.scope != syncagg.ScopeDeviceLocal {
			return nil, errAutoSync
		}
		if _, dupe := remote[k]; dupe || !known[k.tool] || err != nil || expected == "" || expected != src.SourceKeyHash || !syncagg.ValidReviewID(src.Version) || src.Days == nil && !src.Blocked {
			return nil, errAutoSync
		}
		remote[k] = src
		local[k] = nil
	}
	for k := range p.blocked {
		local[k] = nil
	}
	for _, row := range p.batch.DailyModelUsage {
		if !known[row.Tool] {
			return nil, errAutoSync
		}
		k := autoKey{row.Tool, row.SourceScope}
		local[k] = append(local[k], row)
	}
	var work []privateDelta
	preserved := 0
	for k, rows := range local {
		src, ok := remote[k]
		if !ok {
			src.Version = syncagg.EmptyVersion
		}
		d := privateDelta{autoDifference: autoDifference{Tool: k.tool, Scope: k.scope, Blocked: p.blocked[k] || src.Blocked}, full: rows, version: src.Version}
		dates := map[string]syncagg.DayDigest{}
		for _, day := range src.Days {
			_, err := time.Parse(time.DateOnly, day.Date)
			if _, dup := dates[day.Date]; dup || err != nil || !syncagg.ValidReviewID(day.Hash) || day.Alternative != "" && !syncagg.ValidReviewID(day.Alternative) {
				return nil, errAutoSync
			}
			dates[day.Date] = day
		}
		if !d.Blocked {
			grouped := map[string][]syncagg.DailyModel{}
			for _, row := range rows {
				grouped[row.Date] = append(grouped[row.Date], row)
			}
			for date, day := range grouped {
				old, found := dates[date]
				if found {
					delete(dates, date)
					hash := syncagg.DayHash(day)
					if hash == old.Hash {
						continue
					}
					if hash == old.Alternative {
						preserved++
						continue
					}
					d.Changed++
				} else {
					d.LocalOnly++
				}
				d.rows = append(d.rows, day...)
			}
			d.CloudOnly = len(dates)
			if len(d.rows) == 0 && d.CloudOnly == 0 {
				continue
			}
			// The ordinary delta protocol cannot infer a deletion.
			if d.CloudOnly > 0 && (len(rows) == 0 || k.scope != syncagg.ScopeAccountGlobal && k.tool != "codex") {
				d.Blocked = true
			}
		}
		slices.SortStableFunc(d.rows, func(x, y syncagg.DailyModel) int { return cmp.Compare(x.Date, y.Date) })
		work = append(work, d)
	}
	slices.SortFunc(work, func(x, y privateDelta) int { return cmp.Or(cmp.Compare(x.Tool, y.Tool), cmp.Compare(x.Scope, y.Scope)) })
	for _, g := range p.undated {
		if !known[g.Tool] {
			return nil, errAutoSync
		}
	}
	s.Undated = p.undated
	s.Preserved = preserved
	s.Compared = len(local)
	s.Differences = nil
	for _, d := range work {
		s.Differences = append(s.Differences, d.autoDifference)
	}
	return work, nil
}
