package syncagg

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/metric"
)

type SourceInput struct {
	Tool     string
	Detected bool
	Status   string
	Quality  string
}

type BuildInput struct {
	DeviceID            string
	Timezone            string
	PriceCatalogVersion string
	ClientVersion       string
	GeneratedAt         time.Time
	Loc                 *time.Location
	UserHashKey         []byte
	AccountStableID     map[string]string
	Revision            int64
	IdempotencyKey      string
	Events              []event.UsageEvent
	Turns               []event.TurnEvent
	Sources             []SourceInput
}

type Batch struct {
	CodexReceipts       []string     `json:"codex_receipts,omitempty"`
	SchemaVersion       int          `json:"schema_version"`
	IdempotencyKey      string       `json:"idempotency_key,omitempty"`
	DeviceID            string       `json:"device_id"`
	GeneratedAt         string       `json:"generated_at"`
	Timezone            string       `json:"timezone"`
	PriceCatalogVersion string       `json:"price_catalog_version"`
	ClientVersion       string       `json:"client_version"`
	Sources             []Source     `json:"sources"`
	DailyModelUsage     []DailyModel `json:"daily_model_usage"`
}

type Source struct {
	Tool          string      `json:"tool"`
	Detected      bool        `json:"detected"`
	Status        string      `json:"status"`
	Quality       string      `json:"quality"`
	SourceScope   SourceScope `json:"source_scope"`
	SourceKeyHash string      `json:"source_key_hash"`
}

type DailyModel struct {
	Date          string      `json:"date"`
	Tool          string      `json:"tool"`
	SourceScope   SourceScope `json:"source_scope"`
	SourceKeyHash string      `json:"source_key_hash"`
	Vendor        string      `json:"vendor"`
	Model         string      `json:"model"`
	Miss          int64       `json:"miss"`
	CacheRead     int64       `json:"cache_read"`
	CacheCreate   int64       `json:"cache_create"`
	Output        int64       `json:"output"`
	Requests      int64       `json:"requests"`
	UserTurns     int64       `json:"user_turns"`
	Quality       string      `json:"quality"`
	Derivation    string      `json:"derivation"`
	Revision      int64       `json:"revision"`
}

type rowKey struct {
	scope SourceScope
	tool  string
	hash  string
	date  string
	vend  string
	model string
}

// TurnsOnly identifies a source-day with no usage row to carry its turns.
// It must never contribute a request, a token measurement or a model.
const TurnsOnly = "turns_only"

func (r DailyModel) TurnsOnly() bool {
	return r.SourceScope == ScopeDeviceLocal && r.Derivation == TurnsOnly && r.Quality == string(event.QualityAbsent) && r.Model == "" && r.Vendor == "" && r.UserTurns > 0 &&
		r.Requests == 0 && r.Miss == 0 && r.CacheRead == 0 && r.CacheCreate == 0 && r.Output == 0
}

// Undated is local diagnostic information only. It is kept outside the
// wire envelope because an unknown date cannot be assigned to a day.
type Undated struct {
	Tool     string `json:"tool"`
	Requests int64  `json:"requests,omitempty"`
	Turns    int64  `json:"turns,omitempty"`
	Tokens   int64  `json:"tokens,omitempty"`
}

func BuildWithCoverage(in BuildInput) (Batch, []Undated, error) {
	gaps := map[string]Undated{}
	b, err := build(in, gaps)
	var local []Undated
	for _, gap := range gaps {
		if gap.Requests|gap.Tokens|gap.Turns != 0 {
			local = append(local, gap)
		}
	}
	sort.Slice(local, func(i, j int) bool { return local[i].Tool < local[j].Tool })
	return b, local, err
}
func Build(in BuildInput) (Batch, error) { return build(in, nil) }
func build(in BuildInput, gaps map[string]Undated) (Batch, error) {
	if in.DeviceID == "" {
		return Batch{}, fmt.Errorf("device_id required")
	}
	if in.Loc == nil {
		return Batch{}, fmt.Errorf("timezone location required")
	}
	if in.Revision <= 0 {
		return Batch{}, fmt.Errorf("revision must increase from 1")
	}
	loc := in.Loc
	out := Batch{
		SchemaVersion:       SchemaVersion,
		IdempotencyKey:      in.IdempotencyKey,
		DeviceID:            in.DeviceID,
		GeneratedAt:         in.GeneratedAt.In(loc).Format(time.RFC3339),
		Timezone:            in.Timezone,
		PriceCatalogVersion: in.PriceCatalogVersion,
		ClientVersion:       in.ClientVersion,
		Sources:             []Source{},
		DailyModelUsage:     []DailyModel{},
	}

	// A build uses one user key, device and set of account identities.
	// Keep the cache here so a later pairing cannot inherit a source hash.
	type identity struct {
		tool  string
		scope SourceScope
	}
	hashes := make(map[identity]string)
	sourceHash := func(tool string, scope SourceScope) (string, error) {
		key := identity{tool, scope}
		if hash, ok := hashes[key]; ok {
			return hash, nil
		}
		hash, err := hashFor(in, tool, scope)
		if err == nil {
			hashes[key] = hash
		}
		return hash, err
	}

	merged := metric.CanonicalEvents(in.Events)
	rows := map[rowKey]*DailyModel{}
	turnCount := map[rowKey]int64{}

	for _, e := range merged {
		scope := ScopeOf(e)
		hash, err := sourceHash(e.Source, scope)
		if err != nil {
			if scope == ScopeAccountGlobal {
				continue
			}
			return Batch{}, err
		}
		if e.Timestamp.IsZero() {
			if gaps != nil {
				g := gaps[e.Source]
				g.Tool = e.Source
				if !e.SkipRequest {
					g.Requests++
				}
				for _, n := range [...]int64{e.Miss, e.CacheRead, e.CacheCreate, e.Output} {
					if n < 0 || n > math.MaxInt64-g.Tokens {
						return Batch{}, fmt.Errorf("invalid undated token count")
					}
					g.Tokens += n
				}
				gaps[e.Source] = g
			}
			continue
		}
		date := e.Timestamp.In(loc).Format("2006-01-02")
		k := rowKey{scope, e.Source, hash, date, e.Vendor, e.Model}
		row := rows[k]
		if row == nil {
			row = &DailyModel{
				Date:          date,
				Tool:          e.Source,
				SourceScope:   scope,
				SourceKeyHash: hash,
				Vendor:        e.Vendor,
				Model:         e.Model,
				Quality:       string(e.Quality),
				Derivation:    e.Derivation,
				Revision:      in.Revision,
			}
			rows[k] = row
		}
		if e.Miss > math.MaxInt64-row.Miss || e.CacheRead > math.MaxInt64-row.CacheRead || e.CacheCreate > math.MaxInt64-row.CacheCreate || e.Output > math.MaxInt64-row.Output {
			return Batch{}, fmt.Errorf("daily token counter overflow")
		}
		row.Miss += e.Miss
		row.CacheRead += e.CacheRead
		row.CacheCreate += e.CacheCreate
		row.Output += e.Output
		if !e.SkipRequest {
			row.Requests++
		}
		row.Quality = string(metric.CombinedQuality(event.Quality(row.Quality), e.Quality))
		if e.Derivation == event.DeriveProviderAPI {
			row.Derivation = e.Derivation
		}
	}

	for _, turn := range in.Turns {
		if turn.Source == "" {
			continue
		}
		if turn.Timestamp.IsZero() {
			if gaps != nil {
				g := gaps[turn.Source]
				g.Tool = turn.Source
				g.Turns++
				gaps[turn.Source] = g
			}
			continue
		}
		date := turn.Timestamp.In(loc).Format("2006-01-02")
		hash, err := sourceHash(turn.Source, ScopeDeviceLocal)
		if err != nil {
			return Batch{}, err
		}
		tk := rowKey{scope: ScopeDeviceLocal, tool: turn.Source, hash: hash, date: date}
		turnCount[tk]++
	}
	carried := map[rowKey]bool{}
	for k, row := range rows {
		if k.scope != ScopeDeviceLocal {
			continue
		}
		k.vend, k.model = "", ""
		row.UserTurns = turnCount[k]
		carried[k] = true
	}
	for k, n := range turnCount {
		if !carried[k] {
			rows[k] = &DailyModel{Tool: k.tool, Date: k.date, SourceKeyHash: k.hash, SourceScope: k.scope, UserTurns: n, Quality: string(event.QualityAbsent), Derivation: TurnsOnly, Revision: in.Revision}
		}
	}
	for _, row := range rows {
		out.DailyModelUsage = append(out.DailyModelUsage, *row)
	}
	sort.Slice(out.DailyModelUsage, func(i, j int) bool {
		a, b := out.DailyModelUsage[i], out.DailyModelUsage[j]
		if a.Date != b.Date {
			return a.Date < b.Date
		}
		if a.Tool != b.Tool {
			return a.Tool < b.Tool
		}
		if a.SourceScope != b.SourceScope {
			return a.SourceScope < b.SourceScope
		}
		if a.Vendor != b.Vendor {
			return a.Vendor < b.Vendor
		}
		return a.Model < b.Model
	})

	seen := map[string]struct{}{}
	for _, src := range in.Sources {
		scopes := sourceScopes(out.DailyModelUsage, src.Tool)
		if len(scopes) == 0 {
			scopes = []SourceScope{ScopeDeviceLocal}
		}
		for _, scope := range scopes {
			hash, err := sourceHash(src.Tool, scope)
			if err != nil {
				if scope == ScopeAccountGlobal {
					continue
				}
				return Batch{}, err
			}
			id := src.Tool + "\x00" + string(scope) + "\x00" + hash
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out.Sources = append(out.Sources, Source{
				Tool:          src.Tool,
				Detected:      src.Detected,
				Status:        src.Status,
				Quality:       src.Quality,
				SourceScope:   scope,
				SourceKeyHash: hash,
			})
		}
	}
	return out, nil
}

func hashFor(in BuildInput, tool string, scope SourceScope) (string, error) {
	stable := in.DeviceID
	if scope == ScopeAccountGlobal {
		stable = strings.TrimSpace(in.AccountStableID[tool])
		if stable == "" {
			return "", fmt.Errorf("missing account identity for %s", tool)
		}
	}
	return SourceKeyHash(in.UserHashKey, tool, scope, stable)
}

func sourceScopes(rows []DailyModel, tool string) []SourceScope {
	found := map[SourceScope]struct{}{}
	for _, r := range rows {
		if r.Tool == tool {
			found[r.SourceScope] = struct{}{}
		}
	}
	var out []SourceScope
	if _, ok := found[ScopeAccountGlobal]; ok {
		out = append(out, ScopeAccountGlobal)
	}
	if _, ok := found[ScopeDeviceLocal]; ok {
		out = append(out, ScopeDeviceLocal)
	}
	return out
}

func DecodeBatch(raw []byte) (Batch, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var b Batch
	if err := dec.Decode(&b); err != nil {
		return Batch{}, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return Batch{}, fmt.Errorf("expected one batch")
	}
	return b, b.Validate()
}

// Validate rejects ambiguous keys before a batch can be compared to history.
func (b Batch) Validate() error {
	if b.SchemaVersion != SchemaVersion || b.DeviceID == "" || len(b.IdempotencyKey) > 64 {
		return fmt.Errorf("invalid sync envelope")
	}
	for i, id := range b.CodexReceipts {
		if !ValidReviewID(id) || (i > 0 && b.CodexReceipts[i-1] >= id) {
			return fmt.Errorf("invalid correction receipts")
		}
	}
	seen := map[rowKey]bool{}
	turnDays := map[rowKey]bool{}
	for _, r := range b.DailyModelUsage {
		if r.Derivation == TurnsOnly && !r.TurnsOnly() {
			return fmt.Errorf("invalid standalone turn count")
		}
		if _, err := ParseScope(string(r.SourceScope)); err != nil {
			return err
		}
		if _, err := time.Parse(time.DateOnly, r.Date); err != nil || r.Revision <= 0 || r.Date < "1000-01-01" {
			return fmt.Errorf("invalid sync day or revision")
		}
		if r.SourceScope == ScopeAccountGlobal && r.Tool != "cursor" || r.Tool == "" || r.Tool != strings.ToLower(strings.TrimSpace(r.Tool)) || len([]rune(r.Tool)) > 32 || len([]rune(r.Vendor)) > 32 || len([]rune(r.Model)) > 128 || len([]rune(r.Quality)) > 32 || len([]rune(r.Derivation)) > 64 {
			return fmt.Errorf("invalid sync identity")
		}
		if _, err := hex.DecodeString(r.SourceKeyHash); err != nil || len(r.SourceKeyHash) != 64 || strings.ToLower(r.SourceKeyHash) != r.SourceKeyHash {
			return fmt.Errorf("invalid source key")
		}
		if r.Miss < 0 || r.CacheRead < 0 || r.CacheCreate < 0 || r.Output < 0 || r.Requests < 0 || r.UserTurns < 0 {
			return fmt.Errorf("negative sync count")
		}
		key := rowKey{r.SourceScope, r.Tool, r.SourceKeyHash, r.Date, strings.ToLower(r.Vendor), strings.ToLower(r.Model)}
		if seen[key] {
			return fmt.Errorf("duplicate sync key")
		}
		seen[key] = true
		key.vend, key.model = "", ""
		if only, ok := turnDays[key]; ok && only != r.TurnsOnly() {
			return fmt.Errorf("ambiguous standalone turn count")
		}
		turnDays[key] = r.TurnsOnly()
	}
	for _, s := range b.Sources {
		if _, err := ParseScope(string(s.SourceScope)); err != nil {
			return err
		}
	}
	return nil
}
