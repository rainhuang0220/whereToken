package syncagg

import (
	"cmp"
	"slices"
)

// InventoryRequest identifies the paired device and, optionally, a single
// account it can prove locally. CursorSource is the HMAC, never the subject.
type InventoryRequest struct {
	DeviceID     string `json:"device_id"`
	Timezone     string `json:"timezone"`
	CursorSource string `json:"cursor_source,omitempty"`
}

type Inventory struct {
	Sources []SourceDigest `json:"sources"`
}

type SourceDigest struct {
	Tool          string      `json:"tool"`
	Scope         SourceScope `json:"scope"`
	SourceKeyHash string      `json:"source_key_hash"`
	Version       string      `json:"version"`
	Days          []DayDigest `json:"days"`
	Blocked       bool        `json:"blocked,omitempty"`
}

type DayDigest struct {
	Date        string `json:"date"`
	Hash        string `json:"hash"`
	Alternative string `json:"alternative,omitempty"`
}

type AdvanceRequest struct {
	InventoryRequest
	Version string `json:"version"`
	Batch   Batch  `json:"batch"`
}

// EmptyVersion is the compare-and-swap precondition for an absent source.
var EmptyVersion = reviewHash("usage-inventory-empty-v1")

// DayHash compares accounting facts across independently built batches. Scan
// revisions and annotations can change without changing any of these facts.
func DayHash(rows []DailyModel) string {
	type fact struct {
		Tool, Date                                                string
		Scope                                                     SourceScope
		SourceKeyHash, Vendor, Model                              string
		Miss, CacheRead, CacheCreate, Output, Requests, UserTurns int64
	}
	facts := make([]fact, 0, len(rows))
	for _, r := range rows {
		if r.Miss == 0 && r.CacheRead == 0 && r.CacheCreate == 0 && r.Output == 0 && r.Requests == 0 && r.UserTurns == 0 {
			continue
		}
		facts = append(facts, fact{r.Tool, r.Date, r.SourceScope, r.SourceKeyHash, r.Vendor, r.Model, r.Miss, r.CacheRead, r.CacheCreate, r.Output, r.Requests, r.UserTurns})
	}
	slices.SortFunc(facts, func(a, b fact) int {
		return cmp.Or(cmp.Compare(a.Tool, b.Tool), cmp.Compare(a.Date, b.Date), cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.SourceKeyHash, b.SourceKeyHash), cmp.Compare(a.Vendor, b.Vendor), cmp.Compare(a.Model, b.Model))
	})
	return reviewHash(facts)
}
