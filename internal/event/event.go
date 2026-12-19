package event

import "time"

type Quality string

const (
	QualityAuthoritative Quality = "authoritative"
	QualityDegraded      Quality = "degraded"
	QualityEstimated     Quality = "estimated"
	QualityAbsent        Quality = "absent"
)

const (
	DeriveRaw          = "raw"
	DeriveProviderAPI  = "provider_api"
	DeriveDerived      = "derived"
	DeriveDeduplicated = "deduplicated"
	DeriveEstimated    = "estimated"
	// DeriveRetained is a previously confirmed account-API observation reused
	// after a later fetch failed or returned a narrower window. It is not a
	// new measurement and it is not a local transcript row.
	DeriveRetained = "retained_api"
)

type UsageEvent struct {
	// Positive values come from per-model usage. -1 means absent in a
	// parsed Grok record, 0 means no evidence (including legacy indexes).
	GrokCalls                                       int64       `json:"-"`
	QoderCredits                                    *float64    `json:",omitempty"` // native units, excluded from tokens and pricing
	Codex                                           *CodexProof `json:"-"`
	Source, Vendor, SourceRoot                      string
	SessionID, RequestID                            string
	Model, Provider, Workspace                      string
	Timestamp                                       time.Time
	Miss, CacheRead, CacheCreate, Output, Reasoning int64
	Quality                                         Quality
	Derivation                                      string // raw, provider_api, derived, deduplicated, estimated
	Provenance                                      string // allowlisted provider endpoint; never response bodies or credentials
	SkipRequest                                     bool   // token-only rows (Cursor account API) must not inflate request counts
}

type TurnEvent struct {
	Source, SessionID, Workspace string
	Timestamp                    time.Time
}

// CodexCounts contains only usage counters. The declared total distinguishes
// inclusive output from older formats with a separate reasoning component.
type CodexCounts struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

// CodexReplay is a superseded cumulative delta. Keep its identity for
// reversibility, but never count it as a request or a zero measurement.
const CodexReplay = "codex_mixed_replay_v4"
const CodexFormat = 4

// CodexProof is local scan-index metadata, never part of report JSON.
type CodexProof struct {
	Total, Last, Delta          CodexCounts
	First, Inclusive, Inherited bool
	Format                      int
	Standalone, Unresolved      bool
	// Mixed is the number of immediately preceding standalone calls covered
	// by this cumulative delta. Delta itself retains the pre-correction count.
	Mixed int
}
