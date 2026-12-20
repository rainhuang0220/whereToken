package hosted

import (
	"cmp"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/price"
	"github.com/rainhuang0220/whereToken/internal/profile"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func (s *server) getDashboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, _, err := s.currentUser(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	has, err := s.opts.Store.HasUsage(r.Context(), user.ID)
	if err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	devs, _ := s.opts.Store.ListDevices(r.Context(), user.ID)
	tzName := s.opts.Store.UserTimezone(r.Context(), user.ID)
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		loc = time.UTC
	}
	now := s.opts.Now().In(loc)
	win, err := metric.ParseSinceQuery(r.URL.Query().Get("since"), now, loc)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	from, to := "0001-01-01", now.Format("2006-01-02")
	if !win.IsAll() {
		from = win.From.In(loc).Format("2006-01-02")
		to = win.To.Add(-time.Nanosecond).In(loc).Format("2006-01-02")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if !has {
		_ = json.NewEncoder(w).Encode(emptyHostedSummary(user, devs, now))
		return
	}
	rows, err := s.opts.Store.ListUsage(r.Context(), user.ID, from, to)
	if err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	sum := aggregateRows(rows, now, loc)
	portrait := profile.Evaluate(sum, user.ProfileSeed)
	payload := map[string]any{
		"scanned_at": now.Format(time.RFC3339),
		"all":        metric.View(sum.All),
		"by_source":  viewSlices(sum.BySource),
		"by_vendor":  viewSlices(sum.ByVendor),
		"by_model":   viewModels(sum.ByModel),
		"calendar":   sum.Calendar,
		"errors":     []string{},
		"portrait":   portrait,
		"hosted":     hostedMeta(devs, false),
	}
	_ = json.NewEncoder(w).Encode(payload)
}

func emptyHostedSummary(user User, devs []Device, now time.Time) map[string]any {
	sum := metric.Requests(nil).ProjectionAt(nil, now, now.Location())
	return map[string]any{
		"scanned_at": now.Format(time.RFC3339),
		"all":        metric.View(sum.All),
		"by_source":  []metric.SliceView{},
		"by_vendor":  []metric.SliceView{},
		"calendar":   sum.Calendar,
		"errors":     []string{},
		"portrait":   profile.Evaluate(sum, user.ProfileSeed),
		"hosted":     hostedMeta(devs, true),
	}
}

func hostedMeta(devs []Device, never bool) map[string]any {
	list := []map[string]any{}
	var last time.Time
	for _, d := range devs {
		if d.Revoked {
			continue
		}
		if d.LastSyncAt.After(last) {
			last = d.LastSyncAt
		}
		list = append(list, map[string]any{
			"id":             d.PublicID,
			"label":          d.Label,
			"os":             d.OS,
			"arch":           d.Arch,
			"client_version": d.ClientVersion,
			"last_seen":      d.LastSeenAt.UTC().Format(time.RFC3339),
			"last_sync":      d.LastSyncAt.UTC().Format(time.RFC3339),
			"revoked":        d.Revoked,
		})
	}
	out := map[string]any{"never_synced": never, "devices": list}
	if !last.IsZero() {
		out["last_sync_at"] = last.UTC().Format(time.RFC3339)
	}
	return out
}

func aggregateRows(rows []syncagg.DailyModel, now time.Time, loc *time.Location) metric.Summary {
	type sourceDay struct {
		tool, date, key string
		scope           syncagg.SourceScope
	}
	type turnCount struct{ revision, count, retained int64 }
	turns := map[sourceDay]turnCount{}
	bySource, byVendor := map[string]int64{}, map[string]int64{}
	byCross, byModel := map[[2]string]int64{}, map[[2]string]int64{}
	evs := make([]event.UsageEvent, 0, len(rows))
	for _, row := range rows {
		day, err := time.ParseInLocation("2006-01-02", row.Date, loc)
		if err != nil || row.Miss < 0 || row.CacheRead < 0 || row.CacheCreate < 0 || row.Output < 0 {
			continue
		}
		// Models repeat the source-day turn count. A retained turn-only
		// row is a floor, never a token measurement or another request.
		key := sourceDay{row.Tool, row.Date, row.SourceKeyHash, row.SourceScope}
		count, ok := turns[key]
		if row.TurnsOnly() {
			count.retained = max(count.retained, row.UserTurns)
			turns[key] = count
			continue
		}
		if !ok || row.Revision > count.revision || row.Revision == count.revision && row.UserTurns > count.count {
			count.revision, count.count = row.Revision, row.UserTurns
			turns[key] = count
		}
		ts := day.Add(12 * time.Hour)
		e := event.UsageEvent{
			Source:      row.Tool,
			Vendor:      row.Vendor,
			Model:       row.Model,
			Timestamp:   ts,
			Miss:        row.Miss,
			CacheRead:   row.CacheRead,
			CacheCreate: row.CacheCreate,
			Output:      row.Output,
			Quality:     event.Quality(row.Quality),
			Derivation:  row.Derivation,
			SkipRequest: true,
		}
		evs = append(evs, e)
		// Match metric.ModelSlice's priced identity and unpriced fallback.
		_, id, priced := price.ResolveEvent(e)
		if !priced {
			id = strings.TrimSpace(e.Model)
		}
		model := [2]string{row.Vendor, id}
		cross := [2]string{row.Tool, row.Vendor}
		byModel[model] = addCount(byModel[model], row.Requests)
		byCross[cross] = addCount(byCross[cross], row.Requests)
		byVendor[row.Vendor] = addCount(byVendor[row.Vendor], row.Requests)
		bySource[row.Tool] = addCount(bySource[row.Tool], row.Requests)
	}
	sum := metric.CanonicalEvents(evs).ProjectionAt(nil, now, loc)
	sourceTurns := map[string]int64{}
	for key, t := range turns {
		sourceTurns[key.tool] = addCount(sourceTurns[key.tool], max(t.count, t.retained))
	}
	for i := range sum.BySource {
		s := &sum.BySource[i]
		s.Requests, s.UserTurns = bySource[s.ID], sourceTurns[s.ID]
		sum.All.Requests = addCount(sum.All.Requests, s.Requests)
		sum.All.UserTurns = addCount(sum.All.UserTurns, s.UserTurns)
		delete(sourceTurns, s.ID)
	}
	// A tool may have recorded only turns in this window. Do not create
	// dummy events, vendor/model buckets, priced rows or calendar activity.
	if len(sourceTurns) > 0 {
		for id, count := range sourceTurns {
			sum.BySource = append(sum.BySource, metric.Slice{ID: id, Label: metric.SourceLabel(id), UserTurns: count, Quality: event.QualityAbsent, Derivation: syncagg.TurnsOnly, CostStatus: price.StatusUnavailable})
			sum.All.UserTurns = addCount(sum.All.UserTurns, count)
		}
		if len(evs) == 0 {
			sum.All.Quality = event.QualityAbsent
			sum.All.Derivation = syncagg.TurnsOnly
		}
		slices.SortFunc(sum.BySource, func(a, b metric.Slice) int { return cmp.Or(cmp.Compare(b.Total(), a.Total()), cmp.Compare(a.ID, b.ID)) })
	}
	for i := range sum.ByVendor {
		s := &sum.ByVendor[i]
		s.Requests = byVendor[s.ID]
	}
	for i := range sum.BySourceVendor {
		s := &sum.BySourceVendor[i]
		s.Requests = byCross[[2]string{s.Source, s.Vendor}]
	}
	for i := range sum.ByModel {
		s := &sum.ByModel[i]
		s.Requests = byModel[[2]string{s.Vendor, s.Model}]
	}
	return sum
}

func addCount(total, count int64) int64 {
	return total + min(max(count, 0), math.MaxInt64-total)
}

func viewSlices(in []metric.Slice) []metric.SliceView {
	out := make([]metric.SliceView, 0, len(in))
	for _, s := range in {
		out = append(out, metric.View(s))
	}
	return out
}

func viewModels(in []metric.ModelSlice) []metric.ModelView {
	out := make([]metric.ModelView, 0, len(in))
	for _, s := range in {
		out = append(out, metric.ViewModel(s))
	}
	return out
}
