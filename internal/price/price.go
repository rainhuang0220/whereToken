// Package price estimates API-equivalent USD cost from normalized usage.
//
// This is not a provider invoice and not a subscription bill. Missing or
// unknown prices stay unavailable; they are never rewritten as $0.
//
// Reasoning is not charged. Adapters that already folded reasoning into
// Output are priced on Output only.
package price

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

const (
	StatusUnavailable = "unavailable"
	StatusPartial     = "partial"
	StatusComplete    = "complete"
)

// CardVersion identifies the baked-in rate table. Historical events use the
// card whose [From, To) contains the timestamp. Undated events use the latest
// card and are marked partial if any sibling is dated.
const CardVersion = "2026-12-17"

// Rate is USD per 1,000,000 tokens.
type Rate struct {
	Vendor, Model                string
	Miss, CacheRead, CacheCreate float64
	Output                       float64
	From, To                     time.Time // To zero = open
	Source, Version              string
	// CreateFree marks a card whose cache write is listed as free (Z.ai
	// "Cached Input Storage: Limited-time Free") rather than unlisted.
	// A free component bills $0; an unlisted one makes the event unpriced.
	CreateFree                        bool
	LongFrom                          int64 // inclusive prompt-token threshold
	LongInputFactor, LongOutputFactor float64
	ProductOnly                       bool
	URL, Verified                     string // row-level overrides for legacy cards
}

func (r Rate) Contains(t time.Time) bool {
	if !r.From.IsZero() && t.Before(r.From) {
		return false
	}
	if !r.To.IsZero() && !t.Before(r.To) {
		return false
	}
	return true
}

// Fractions carries sub-microdollars independently for input, cache read,
// cache write and output. All published rates have at most four decimals.
type Fractions [4]int64

func (f *Fractions) Add(other Fractions) (carry [4]int64) {
	for i, v := range other {
		f[i] += v
		carry[i] = f[i] / 10000
		f[i] %= 10000
	}
	return
}

type Charge struct {
	StandardFallback, LongTier           bool
	Fractions                            Fractions
	OK                                   bool
	Micro                                int64
	Miss, CacheRead, CacheCreate, Output int64
	Version                              string
}

func splitCost(tokens int64, usdPerM float64) (int64, int64) {
	if tokens <= 0 || usdPerM <= 0 {
		return 0, 0
	}
	rate := int64(math.Round(usdPerM * 10000))
	if rate == 0 {
		return 0, 0
	}
	tail := (tokens % 10000) * rate
	if tokens/10000 > (math.MaxInt64-tail/10000)/rate {
		return math.MaxInt64, 0
	}
	return (tokens/10000)*rate + tail/10000, tail % 10000
}

func Micro(tokens int64, usdPerM float64) int64 {
	micro, _ := splitCost(tokens, usdPerM)
	return micro
}

func FormatUSD(micro int64) string {
	neg := micro < 0
	if neg {
		micro = -micro
	}
	s := fmt.Sprintf("$%.4f", float64(micro)/1e6)
	if s == "$0.0000" {
		return ""
	}
	if neg {
		return "-" + s
	}
	return s
}

// LongRate returns the whole-request rate, including discounted cache reads.
func (r Rate) LongRate() Rate {
	if r.LongFrom > 0 {
		r.Miss *= r.LongInputFactor
		r.CacheRead *= r.LongInputFactor
		r.CacheCreate *= r.LongInputFactor
		r.Output *= r.LongOutputFactor
	}
	return r
}

// Build products are scoped to the reporting tool. An effort suffix does
// not change the speed tier. Keep the original ID for exact CLI filters.
var buildID = regexp.MustCompile(`^(?:cursor-)?grok-(4\.[567])(?:-build)?(?:-(?:minimal|low|medium|high|xhigh))?(-fast)?$`)

func productRate(e event.UsageEvent) (Rate, bool) {
	if e.Source != "cursor" && e.Source != "grok" {
		return Rate{}, false
	}
	id := strings.ToLower(strings.TrimSpace(e.Model))
	switch e.Vendor {
	case "xai":
		// Some Cursor exports put effort after the speed suffix.
		if base, effort, ok := strings.Cut(id, "-fast-"); ok && (effortSuffix[effort] || effort == "xhigh") {
			id = base + "-fast"
		}
		m := buildID.FindStringSubmatch(id)
		if m == nil || (e.Source == "grok" && !strings.Contains(id, "-build")) {
			return Rate{}, false
		}
		id = "grok-" + m[1] + "-build" + m[2]
	case "cursor":
		if e.Source != "cursor" || !strings.HasPrefix(id, "composer-") {
			return Rate{}, false
		}
	default:
		return Rate{}, false
	}
	for _, r := range table {
		if r.ProductOnly && r.Model == id && r.Vendor == e.Vendor && (e.Timestamp.IsZero() || r.Contains(e.Timestamp)) {
			return r, true
		}
	}
	return Rate{}, false
}

// ResolveEvent prices input (including cache) at actual volume. An oversized
// aggregate may contain many short calls. The standard reference is explicit
// whenever the source cannot establish a single request.
func ResolveEvent(e event.UsageEvent) (Rate, string, bool) {
	r, n, ok, _, _ := resolveTier(e)
	return r, n, ok
}

func resolveTier(e event.UsageEvent) (r Rate, norm string, ok, fallback, long bool) {
	if r, ok = productRate(e); ok {
		norm = strings.TrimSpace(e.Model)
	} else {
		r, norm, ok = Resolve(e.Vendor, e.Model, e.Timestamp)
	}
	if !ok || r.LongFrom == 0 || (e.Miss < r.LongFrom && e.CacheRead < r.LongFrom-e.Miss && e.CacheCreate < r.LongFrom-e.Miss-e.CacheRead) {
		return
	}
	first := e.Source == "codex" && (strings.HasSuffix(e.RequestID, ".jsonl:1") || strings.HasSuffix(e.RequestID, "\x1f1") || e.RequestID == "1")
	if e.SkipRequest || (e.Source == "grok" && e.GrokCalls != 1) || first {
		return r, norm, true, true, false
	}
	return r.LongRate(), norm, true, false, true
}

func Event(e event.UsageEvent) Charge {
	r, _, ok, fallback, long := resolveTier(e)
	return chargeFor(e, r, ok, fallback, long)
}

// Quote returns the charge and its matching card together. A card can match
// even if a component has no published rate and the charge is unavailable.
func Quote(e event.UsageEvent) (Charge, Rate, string, bool) {
	r, id, ok, fallback, long := resolveTier(e)
	return chargeFor(e, r, ok, fallback, long), r, id, ok
}

func chargeFor(e event.UsageEvent, r Rate, ok, fallback, long bool) Charge {
	if !ok {
		return Charge{}
	}
	if unpricedComponent(e, r) {
		return Charge{}
	}
	miss, fm := splitCost(e.Miss, r.Miss)
	cr, fr := splitCost(e.CacheRead, r.CacheRead)
	cc, fc := splitCost(e.CacheCreate, r.CacheCreate)
	out, fo := splitCost(e.Output, r.Output)
	return Charge{
		OK:               true,
		StandardFallback: fallback, LongTier: long,
		Fractions:   Fractions{fm, fr, fc, fo},
		Micro:       miss + cr + cc + out,
		Miss:        miss,
		CacheRead:   cr,
		CacheCreate: cc,
		Output:      out,
		Version:     r.Version,
	}
}

func unpricedComponent(e event.UsageEvent, r Rate) bool {
	return (e.Miss > 0 && r.Miss <= 0) ||
		(e.CacheRead > 0 && r.CacheRead <= 0) ||
		(e.CacheCreate > 0 && r.CacheCreate <= 0 && !r.CreateFree) ||
		(e.Output > 0 && r.Output <= 0)
}

func Lookup(vendor, model string, ts time.Time) (Rate, bool) {
	canon := Canonical(model)
	vend := strings.ToLower(strings.TrimSpace(vendor))
	var best Rate
	found := false
	for _, r := range table {
		if r.ProductOnly {
			continue
		}
		if r.Vendor != vend && r.Vendor != "*" {
			continue
		}
		if !matchModel(canon, r.Model) {
			continue
		}
		if !ts.IsZero() && !r.Contains(ts) {
			continue
		}
		if ts.IsZero() && !r.To.IsZero() {
			continue // undated events use the open-ended current card
		}
		if !found || moreSpecific(r, best) {
			best = r
			found = true
		}
	}
	return best, found
}

func moreSpecific(a, b Rate) bool {
	if len(a.Model) != len(b.Model) {
		return len(a.Model) > len(b.Model)
	}
	if a.From.Equal(b.From) {
		return false
	}
	return a.From.After(b.From)
}

func matchModel(canon, pattern string) bool {
	if pattern == "*" {
		return true
	}
	if canon == pattern {
		return true
	}
	for start := 0; start <= len(canon); {
		i := strings.Index(canon[start:], pattern)
		if i < 0 {
			return false
		}
		at := start + i
		if leftBoundaryOK(canon, at, pattern) && rightBoundaryOK(canon, at+len(pattern)) {
			return true
		}
		start = at + 1
	}
	return false
}

func leftBoundaryOK(canon string, at int, pattern string) bool {
	if at == 0 {
		return true
	}
	c := canon[at-1]
	if c == '/' {
		return true
	}
	if c != '-' {
		return false
	}
	// "chatgpt-4o" must not inherit "gpt-4o". A short id like "o3" must not
	// match inside "foo-o3". Multi-part patterns (opus-4.6) may sit after '-'.
	return strings.ContainsAny(pattern, "-.")
}

func rightBoundaryOK(canon string, after int) bool {
	// Never inherit pricing for a longer sibling (e.g. GLM-4.6V).
	return after == len(canon)
}

func Canonical(model string) string {
	s := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	s = strings.ReplaceAll(s, "_", "-")
	if strings.HasPrefix(s, "qwen") {
		return s // Preserve exact dated Model Studio release IDs.
	}
	return foldVersionDots(s)
}

var claudeFamily = map[string]bool{
	"opus": true, "sonnet": true, "haiku": true, "fable": true, "mythos": true,
}

// effortSuffix is the trailing effort/thinking token some APIs append
// (gpt-5-high). It is not part of the list id.
var effortSuffix = map[string]bool{
	"high": true, "low": true, "medium": true, "minimal": true, "thinking": true,
}

var modelVersionRe = regexp.MustCompile(`^\d+(\.\d+)?(\.\d+)?$`)

// Normalize maps a provider model id to the family-first id the rate table
// patterns use. Version-first ids (claude-4.6-opus-high-thinking) become
// claude-opus-4.6; one trailing effort token is dropped when the rest still
// names a version (gpt-5-high → gpt-5). Anything else passes Canonical
// through unchanged. Only the explicitly documented Kimi Code route maps K3.
func Normalize(vendor, model string) string {
	canon := Canonical(model)
	if vendor == "moonshot" && strings.EqualFold(strings.TrimSpace(model), "kimi-code/"+canon) {
		switch canon {
		case "k3", "k3.1-pro", "k3.1-pro-highspeed":
			return "kimi-" + canon
		}
	}
	tokens := strings.Split(canon, "-")
	if tokens[0] == "claude" {
		family, version := "", ""
		for _, tok := range tokens[1:] {
			if !claudeFamily[tok] && versionToken(tok) == "" && !effortSuffix[tok] && tok != "max" && tok != "xhigh" {
				return canon
			}
			if family == "" && claudeFamily[tok] {
				family = tok
			}
			if version == "" {
				version = versionToken(tok)
			}
		}
		if family != "" && version != "" {
			return "claude-" + family + "-" + version
		}
	}
	if i := strings.LastIndex(canon, "-"); i >= 0 && effortSuffix[canon[i+1:]] {
		if rest := canon[:i]; strings.ContainsAny(rest, "0123456789") {
			return rest
		}
	}
	return canon
}

// versionToken reads the version carried by one token: "4.6" as-is, the
// leading "4.5" of a dated "4.5.20250929". Non-version tokens return "".
func versionToken(tok string) string {
	if !modelVersionRe.MatchString(tok) {
		return ""
	}
	if parts := strings.Split(tok, "."); len(parts) == 3 {
		return parts[0] + "." + parts[1]
	}
	return tok
}

// resolveMemo caches Lookup results keyed vendor|normalized|tsDay, where
// tsDay is ts.Unix()/86400 and -1 marks undated events.
var resolveMemo sync.Map

type resolvedRate struct {
	rate Rate
	ok   bool
}

// Resolve looks up the list card for model after Normalize. The second
// return value is the normalized id actually priced. ok=false means no card
// matches: cost stays unavailable, never zero.
func Resolve(vendor, model string, ts time.Time) (Rate, string, bool) {
	vendor = strings.ToLower(strings.TrimSpace(vendor))
	norm := Normalize(vendor, model)
	day := int64(-1)
	if !ts.IsZero() {
		day = ts.Unix() / 86400
		// Sub-day rate changes must not share a day cache entry.
		if vendor == "deepseek" || vendor == "xiaomi" {
			r, ok := Lookup(vendor, norm, ts)
			return r, norm, ok
		}
	}
	key := vendor + "|" + norm + "|" + strconv.FormatInt(day, 10)
	if hit, ok := resolveMemo.Load(key); ok {
		r := hit.(resolvedRate)
		return r.rate, norm, r.ok
	}
	rate, ok := Lookup(vendor, norm, ts)
	resolveMemo.Store(key, resolvedRate{rate, ok})
	return rate, norm, ok
}

func foldVersionDots(s string) string {
	b := []byte(s)
	for i := 1; i < len(b)-1; i++ {
		if b[i] == '-' && b[i-1] >= '0' && b[i-1] <= '9' && b[i+1] >= '0' && b[i+1] <= '9' {
			b[i] = '.'
		}
	}
	return string(b)
}

func Status(pricedTokens, unpricedTokens int64) string {
	if pricedTokens == 0 && unpricedTokens == 0 {
		return StatusUnavailable
	}
	if unpricedTokens == 0 {
		return StatusComplete
	}
	if pricedTokens == 0 {
		return StatusUnavailable
	}
	return StatusPartial
}
