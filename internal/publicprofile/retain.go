package publicprofile

import "github.com/rainhuang0220/whereToken/internal/event"

// AccountFetchFailed reports that source produced an error and no fresh
// account-API events. A retained observation may then be reused. Local rows
// are not treated as the account measurement.
func AccountFetchFailed(events []event.UsageEvent, errs []string, source string) bool {
	for _, e := range events {
		if e.Source == source && e.Derivation == event.DeriveProviderAPI {
			return false
		}
	}
	return sourceError(source, errs) != ""
}

// ApplyRetainedEvents strips local token counts for sources that have a
// retained observation, then appends that observation. The local request
// rows stay. Token totals are the observation alone.
func ApplyRetainedEvents(events, retained []event.UsageEvent) []event.UsageEvent {
	if len(retained) == 0 {
		return events
	}
	sources := map[string]struct{}{}
	for _, e := range retained {
		if e.Source != "" && e.Derivation == event.DeriveRetained {
			sources[e.Source] = struct{}{}
		}
	}
	if len(sources) == 0 {
		return events
	}
	out := make([]event.UsageEvent, 0, len(events)+len(retained))
	for _, e := range events {
		if _, ok := sources[e.Source]; ok && e.Derivation != event.DeriveRetained {
			e.Miss, e.CacheRead, e.CacheCreate, e.Output = 0, 0, 0, 0
			e.Quality = ""
			e.Derivation = ""
		}
		out = append(out, e)
	}
	return append(out, retained...)
}
