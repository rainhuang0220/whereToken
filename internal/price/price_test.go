package price

import (
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
)

func TestKimiK3UsesOfficialCardButBareK3StaysUnpriced(t *testing.T) {
	k3 := Event(event.UsageEvent{Vendor: "moonshot", Model: "k3", Miss: 1_000_000, Output: 1_000_000})
	if k3.OK {
		t.Fatal("bare k3 must stay unpriced")
	}
	full := Event(event.UsageEvent{Vendor: "moonshot", Model: "kimi-k3", Miss: 1_000_000, Output: 1_000_000})
	if !full.OK || full.Micro != 18_000_000 { // $3+$15
		t.Fatalf("kimi-k3 %+v", full)
	}
	hs := Event(event.UsageEvent{Vendor: "moonshot", Model: "kimi-k2.7-code-highspeed", Miss: 1_000_000, Output: 1_000_000})
	base := Event(event.UsageEvent{Vendor: "moonshot", Model: "kimi-k2.7-code", Miss: 1_000_000, Output: 1_000_000})
	if !hs.OK || hs.Micro != 9_900_000 { // $1.90+$8
		t.Fatalf("highspeed %+v", hs)
	}
	if !base.OK || base.Micro != 4_950_000 { // $0.95+$4
		t.Fatalf("k2.7-code %+v", base)
	}
}

func TestHaiku4StaysUnpriced(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude-haiku-4", Miss: 1_000_000, Output: 1_000_000})
	if c.OK {
		t.Fatal("there is no Haiku 4 list row; do not copy 4.5 rates")
	}
}

func TestGrokBuild01UsesOfficialSlug(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "xai", Model: "grok-build-0.1", Miss: 1_000_000, Output: 1_000_000})
	if !c.OK || c.Micro != 3_000_000 { // $1+$2
		t.Fatalf("grok-build-0.1 %+v", c)
	}
}

func TestGLM53DoesNotInheritGLM5(t *testing.T) {
	v53 := Event(event.UsageEvent{Vendor: "zhipu", Model: "glm-5.3", Miss: 1_000_000, Output: 1_000_000})
	v5 := Event(event.UsageEvent{Vendor: "zhipu", Model: "glm-5", Miss: 1_000_000, Output: 1_000_000})
	if !v53.OK || v53.Micro != 5_800_000 { // $1.4+$4.4
		t.Fatalf("glm-5.3 %+v", v53)
	}
	if !v5.OK || v5.Micro != 4_200_000 { // $1+$3.2
		t.Fatalf("glm-5 %+v", v5)
	}
}

func TestGLMAirAndXRows(t *testing.T) {
	air := Event(event.UsageEvent{Vendor: "zhipu", Model: "glm-4.5-air", Miss: 1_000_000, Output: 1_000_000})
	if !air.OK || air.Micro != 1_300_000 { // $0.2+$1.1
		t.Fatalf("glm-4.5-air %+v", air)
	}
	airx := Event(event.UsageEvent{Vendor: "zhipu", Model: "glm-4.5-airx", Miss: 1_000_000})
	if !airx.OK || airx.Micro != 1_100_000 {
		t.Fatalf("airx must use its own row, not the air prefix %+v", airx)
	}
	x := Event(event.UsageEvent{Vendor: "zhipu", Model: "GLM-4.5-X", Output: 1_000_000})
	if !x.OK || x.Micro != 8_900_000 {
		t.Fatalf("glm-4.5-x %+v", x)
	}
	flashx := Event(event.UsageEvent{Vendor: "zhipu", Model: "glm-4.7-flashx", Miss: 1_000_000, CacheRead: 1_000_000})
	if !flashx.OK || flashx.Micro != 80_000 { // $0.07+$0.01
		t.Fatalf("glm-4.7-flashx %+v", flashx)
	}
}

func TestGLMFreeFlashStaysUnpriced(t *testing.T) {
	flash := Event(event.UsageEvent{Vendor: "zhipu", Model: "glm-4.5-flash", Miss: 1_000_000})
	if flash.OK {
		t.Fatal("list-free Flash rows must not render as $0")
	}
}

func TestZaiCacheWriteIsListedFree(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "zhipu", Model: "glm-4.6", Miss: 1_000_000, CacheCreate: 1_000_000})
	if !c.OK || c.Micro != 600_000 { // $0.6 miss + $0 listed-free write
		t.Fatalf("glm-4.6 with cache write %+v", c)
	}
	// Moonshot lists no cache-write rate at all: stays unpriced, never $0.
	k := Event(event.UsageEvent{Vendor: "moonshot", Model: "kimi-k2.6", Miss: 1_000_000, CacheCreate: 1_000_000})
	if k.OK {
		t.Fatal("moonshot cache write is unlisted, not free")
	}
}

func TestDeepSeekPeakCard(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "deepseek", Model: "deepseek-v4-flash", Miss: 1_000_000, CacheRead: 1_000_000, Output: 1_000_000})
	if !c.OK || c.Micro != 1_506_000 { // $0.30+$0.006+$1.20
		t.Fatalf("deepseek-v4-flash %+v", c)
	}
	pro := Event(event.UsageEvent{Vendor: "deepseek", Model: "DeepSeek-V4-Pro", Output: 1_000_000})
	if !pro.OK || pro.Micro != 3_960_000 {
		t.Fatalf("deepseek-v4-pro %+v", pro)
	}
	vision := Event(event.UsageEvent{Vendor: "deepseek", Model: "deepseek-v4-flash-vision-exp", Miss: 1_000_000})
	if !vision.OK || vision.Micro != 300_000 {
		t.Fatalf("vision-exp must use its own row %+v", vision)
	}
}

func TestGeminiFlashPricedProUnpriced(t *testing.T) {
	flash := Event(event.UsageEvent{Vendor: "google", Model: "gemini-2.5-flash", Miss: 1_000_000, Output: 1_000_000})
	if !flash.OK || flash.Micro != 2_800_000 { // $0.30+$2.50
		t.Fatalf("flash %+v", flash)
	}
	lite := Event(event.UsageEvent{Vendor: "google", Model: "gemini-2.5-flash-lite", Miss: 1_000_000, Output: 1_000_000})
	if !lite.OK || lite.Micro != 500_000 { // $0.10+$0.40
		t.Fatalf("lite must not inherit flash: %+v", lite)
	}
	pro := Event(event.UsageEvent{Vendor: "google", Model: "gemini-2.5-pro", Miss: 1_000_000, Output: 1_000_000})
	if pro.OK {
		t.Fatal("gemini-2.5-pro is context-tiered and must stay unpriced")
	}
}

func TestUnavailableNeverFormatsAsZeroUSD(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "moonshot", Model: "k3", Miss: 1_000_000, Output: 1_000_000})
	if c.OK {
		t.Fatal("moonshot must stay unpriced")
	}
	if FormatUSD(c.Micro) == "$0.0000" {
		t.Fatal("unavailable must not format as $0.0000")
	}
	if FormatUSD(c.Micro) != "" {
		t.Fatalf("unavailable format %q", FormatUSD(c.Micro))
	}
}

func TestHyphenOpus46UsesCurrentCardNotRetiredOpus4(t *testing.T) {
	hyphen := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude-opus-4-6", Miss: 1_000_000, Output: 1_000_000})
	dotted := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude-opus-4.6", Miss: 1_000_000, Output: 1_000_000})
	if !hyphen.OK || hyphen.Micro != dotted.Micro || hyphen.Micro != 30_000_000 {
		t.Fatalf("Cursor/API id claude-opus-4-6 must use $5+$25, not retired opus-4: hyphen=%+v dotted=%+v", hyphen, dotted)
	}
}

func TestGrok4BareAndHyphenSlugsStayUnpriced(t *testing.T) {
	for _, model := range []string{"grok-4", "grok-4-fast", "grok-4-latest"} {
		c := Event(event.UsageEvent{Vendor: "xai", Model: model, Miss: 1_000_000, Output: 1_000_000})
		if c.OK {
			t.Fatalf("%s must stay unpriced (no grok-4 list row): %+v", model, c)
		}
		if FormatUSD(c.Micro) != "" {
			t.Fatalf("%s unknown cost must omit $0.0000, got %q", model, FormatUSD(c.Micro))
		}
	}
}

func TestGrokPublicAPILongTier(t *testing.T) {
	for _, model := range []string{"grok-4.6", "grok-4.7"} {
		c := Event(event.UsageEvent{Vendor: "xai", Model: model, Miss: 1_000_000, Output: 1_000_000})
		if !c.OK || c.Micro != 16_000_000 { // $4+$12
			t.Fatalf("%s long tier must use $4+$12: %+v", model, c)
		}
	}
}

func TestGPT5MiniUsesOwnCardNotGPT5(t *testing.T) {
	mini := Event(event.UsageEvent{Vendor: "openai", Model: "gpt-5-mini", Miss: 1_000_000, Output: 1_000_000})
	full := Event(event.UsageEvent{Vendor: "openai", Model: "gpt-5", Miss: 1_000_000, Output: 1_000_000})
	if !mini.OK || mini.Micro != 2_250_000 { // $0.25+$2
		t.Fatalf("gpt-5-mini must use its own card: %+v", mini)
	}
	if !full.OK || full.Micro != 11_250_000 { // $1.25+$10
		t.Fatalf("gpt-5 %+v", full)
	}
	if mini.Micro == full.Micro {
		t.Fatal("gpt-5-mini must not inherit gpt-5")
	}
}

func TestOpus48DoesNotInheritRetiredOpus4(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude-opus-4-8", Miss: 1_000_000, Output: 1_000_000})
	if !c.OK || c.Micro != 30_000_000 {
		t.Fatalf("opus-4.8 must not inherit opus-4 $15+$75: %+v", c)
	}
}

func TestShippedTableBackdatesOpenCard(t *testing.T) {
	c := Event(event.UsageEvent{
		Vendor: "anthropic", Model: "claude-opus-4.6",
		Miss: 1_000_000, Output: 1_000_000,
		Timestamp: time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if !c.OK || c.Version != CardVersion || c.Micro != 30_000_000 {
		t.Fatalf("2025 timestamp uses the open %s card, not a 2025 invoice: %+v", CardVersion, c)
	}
}

func TestO4MiniUsesStandardListNotBatch(t *testing.T) {
	c := Event(event.UsageEvent{
		Vendor: "openai", Model: "o4-mini",
		Miss: 1_000_000, CacheRead: 1_000_000, Output: 1_000_000,
	})
	// Standard list $1.10 / $0.275 / $4.40 — not Batch/Flex $0.55 / $2.20.
	if !c.OK || c.Micro != 5_775_000 {
		t.Fatalf("o4-mini must use standard list, got %+v", c)
	}
	if c.Miss != 1_100_000 || c.CacheRead != 275_000 || c.Output != 4_400_000 {
		t.Fatalf("components %+v", c)
	}
}

func TestChatGPT4oDoesNotInheritGPT4o(t *testing.T) {
	for _, model := range []string{"chatgpt-4o", "chatgpt-5", "foo-o3"} {
		c := Event(event.UsageEvent{Vendor: "openai", Model: model, Miss: 1_000_000, Output: 1_000_000})
		if c.OK {
			t.Fatalf("%s must not inherit a sibling list id: %+v", model, c)
		}
	}
}

func TestGrokCacheCreateWithoutWriteRateIsUnpriced(t *testing.T) {
	c := Event(event.UsageEvent{
		Vendor: "xai", Model: "grok-4.6",
		CacheCreate: 1_000_000,
	})
	if c.OK {
		t.Fatalf("xAI has no public cache-write rate; must not be complete $0: %+v", c)
	}
	if FormatUSD(c.Micro) != "" {
		t.Fatalf("unpriced cache write formatted %q", FormatUSD(c.Micro))
	}
	priced := Event(event.UsageEvent{
		Vendor: "xai", Model: "grok-4.6",
		Miss: 1_000_000, Output: 1_000_000,
	})
	if !priced.OK || priced.Micro != 16_000_000 {
		t.Fatalf("Grok without cache write still prices input/output: %+v", priced)
	}
}

func TestUnknownModelHasNoCost(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "unknown", Model: "mystery", Miss: 1000, Output: 100})
	if c.OK {
		t.Fatal("unknown model must not invent a price")
	}
}

func TestUnknownVendorHasNoCost(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "acme", Model: "claude-opus-4.6", Miss: 100})
	if c.OK {
		t.Fatal("wrong vendor must not use another vendor's card")
	}
}

func TestOpusMissAndCacheAndOutput(t *testing.T) {
	c := Event(event.UsageEvent{
		Vendor: "anthropic", Model: "claude-opus-4.6",
		Miss: 1_000_000, CacheRead: 1_000_000, CacheCreate: 1_000_000, Output: 1_000_000,
	})
	if !c.OK {
		t.Fatal("expected rate")
	}
	// $5 + $0.50 + $6.25 + $25 = $36.75
	if c.Micro != 36_750_000 {
		t.Fatalf("micro=%d", c.Micro)
	}
	if c.Miss != 5_000_000 || c.CacheRead != 500_000 || c.CacheCreate != 6_250_000 || c.Output != 25_000_000 {
		t.Fatalf("%+v", c)
	}
}

func TestReasoningNotChargedTwice(t *testing.T) {
	c := Event(event.UsageEvent{
		Vendor: "openai", Model: "gpt-5",
		Output: 1_000_000, Reasoning: 1_000_000,
	})
	if !c.OK || c.Micro != 10_000_000 {
		t.Fatalf("output-only $10, got %+v", c)
	}
	grok := Event(event.UsageEvent{
		Source: "grok", Vendor: "xai", Model: "grok-4.6-build",
		Output: 1_000_000, Reasoning: 1_000_000,
	})
	if !grok.OK || grok.Micro != 6_000_000 {
		t.Fatalf("Grok reasoning is not a second output line %+v", grok)
	}
	mm := Event(event.UsageEvent{
		Vendor: "minimax", Model: "MiniMax-M2.5",
		Output: 1_000_000, Reasoning: 1_000_000,
	})
	if !mm.OK || mm.Micro != 1_200_000 {
		t.Fatalf("MiniMax reasoning is not a second output line %+v", mm)
	}
}

func TestCacheHeavyVsOutputHeavy(t *testing.T) {
	cache := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude-haiku-4.5", CacheRead: 10_000_000})
	out := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude-haiku-4.5", Output: 10_000_000})
	if !cache.OK || !out.OK {
		t.Fatal("haiku")
	}
	if cache.Micro >= out.Micro {
		t.Fatalf("cache $%d should be cheaper than output $%d", cache.Micro, out.Micro)
	}
}

func TestAliasPathAndUnderscore(t *testing.T) {
	a := Event(event.UsageEvent{Vendor: "anthropic", Model: "anthropic/claude-sonnet-5", Miss: 1_000_000})
	b := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude_sonnet_5", Miss: 1_000_000})
	if !a.OK || !b.OK || a.Micro != b.Micro || a.Micro != 2_000_000 {
		t.Fatalf("alias a=%+v b=%+v", a, b)
	}
}

func TestZeroTokensKnownModelIsZeroCost(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude-opus-4.6"})
	if !c.OK || c.Micro != 0 {
		t.Fatalf("%+v", c)
	}
}

func TestGrokBuild46FlatProductCard(t *testing.T) {
	c := Event(event.UsageEvent{Source: "grok", Vendor: "xai", Model: "grok-4.6-build", Miss: 1_000_000, CacheRead: 1_000_000, Output: 1_000_000})
	if !c.OK || c.Micro != 8_500_000 { // Build 4.6 has a flat product card.
		t.Fatalf("%+v", c)
	}
}

func TestOpus4RetiredCardNotCurrentOpus(t *testing.T) {
	old := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude-opus-4", Miss: 1_000_000, Output: 1_000_000})
	cur := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude-opus-4.6", Miss: 1_000_000, Output: 1_000_000})
	if !old.OK || old.Micro != 90_000_000 { // $15 + $75
		t.Fatalf("opus-4 retired %+v", old)
	}
	if !cur.OK || cur.Micro != 30_000_000 { // $5 + $25
		t.Fatalf("opus-4.6 must not inherit opus-4 rates %+v", cur)
	}
}

func TestMiniMaxM21ListPrice(t *testing.T) {
	c := Event(event.UsageEvent{
		Vendor: "minimax", Model: "MiniMax-M2.1",
		Miss: 1_000_000, CacheRead: 1_000_000, CacheCreate: 1_000_000, Output: 1_000_000,
	})
	if !c.OK || c.Micro != 1_905_000 { // 0.30+0.03+0.375+1.20
		t.Fatalf("m2.1 %+v", c)
	}
	fast := Event(event.UsageEvent{Vendor: "minimax", Model: "MiniMax-M2.1-highspeed", Miss: 1_000_000})
	if !fast.OK || fast.Micro != 600_000 {
		t.Fatalf("highspeed must not inherit the cheap card %+v", fast)
	}
	m27 := Event(event.UsageEvent{Vendor: "minimax", Model: "MiniMax-M2.7", CacheRead: 1_000_000})
	if !m27.OK || m27.Micro != 60_000 {
		t.Fatalf("m2.7 cache read is $0.06 %+v", m27)
	}
}

func TestMiniMaxM3LongTier(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "minimax", Model: "minimax/MiniMax-M3", Miss: 1_000_000, Output: 1_000_000})
	if !c.OK || c.Micro != 3_000_000 {
		t.Fatal("M3 above 512k uses long rates")
	}
}

func TestGPT56CacheWriteIsPriced(t *testing.T) {
	c := Event(event.UsageEvent{Vendor: "openai", Model: "gpt-5.6-sol", CacheCreate: 100_000})
	if !c.OK || c.Micro != 625_000 {
		t.Fatalf("sol cache write %+v", c)
	}
	terra := Event(event.UsageEvent{Vendor: "openai", Model: "gpt-5.6-terra", CacheCreate: 100_000})
	if !terra.OK || terra.Micro != 250_000 {
		t.Fatalf("terra cache write %+v", terra)
	}
}

func TestHistoricalWindow(t *testing.T) {
	old := Rate{
		Vendor: "anthropic", Model: "hist-only",
		Miss: 9, Output: 9,
		From:    time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Version: "old",
	}
	cur := Rate{
		Vendor: "anthropic", Model: "hist-only",
		Miss: 1, Output: 1,
		From:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Version: "new",
	}
	prev := table
	table = []Rate{old, cur}
	defer func() { table = prev }()

	r, ok := Lookup("anthropic", "hist-only", time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC))
	if !ok || r.Version != "old" || r.Miss != 9 {
		t.Fatalf("old window %+v ok=%v", r, ok)
	}
	r, ok = Lookup("anthropic", "hist-only", time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	if !ok || r.Version != "new" || r.Miss != 1 {
		t.Fatalf("new window %+v ok=%v", r, ok)
	}
	r, ok = Lookup("anthropic", "hist-only", time.Time{})
	if !ok || r.Version != "new" {
		t.Fatalf("undated must use open card %+v ok=%v", r, ok)
	}
}

func TestStatus(t *testing.T) {
	if Status(0, 0) != StatusUnavailable {
		t.Fatal("empty")
	}
	if Status(0, 10) != StatusUnavailable {
		t.Fatal("all unknown")
	}
	if Status(10, 0) != StatusComplete {
		t.Fatal("all priced")
	}
	if Status(10, 5) != StatusPartial {
		t.Fatal("mix")
	}
}

func TestFormatUSD(t *testing.T) {
	if FormatUSD(36_750_000) != "$36.7500" {
		t.Fatalf("%s", FormatUSD(36_750_000))
	}
	if FormatUSD(0) != "" {
		t.Fatalf("zero %q", FormatUSD(0))
	}
	if FormatUSD(1) != "" {
		t.Fatalf("rounds to $0.0000 must omit %q", FormatUSD(1))
	}
}

func TestDuplicateMergeThenPrice(t *testing.T) {
	// caller must merge first; pricing a raw stream twice would be wrong.
	a := event.UsageEvent{Vendor: "anthropic", Model: "claude-opus-4.6", RequestID: "r", Miss: 100, Output: 0}
	b := event.UsageEvent{Vendor: "anthropic", Model: "claude-opus-4.6", RequestID: "r", Miss: 0, Output: 500}
	// if priced separately and summed: miss*5e-6*100 + out*25e-6*500
	// after max merge: miss 100 + out 500, same arithmetic as sum of exclusive fields
	ca, cb := Event(a), Event(b)
	merged := Event(event.UsageEvent{Vendor: "anthropic", Model: "claude-opus-4.6", Miss: 100, Output: 500})
	if merged.Micro != ca.Micro+cb.Micro {
		t.Fatalf("complementary %d vs %d+%d", merged.Micro, ca.Micro, cb.Micro)
	}
}

func TestNormalize(t *testing.T) {
	cases := []struct{ in, want string }{
		{"claude-4.6-opus-high-thinking", "claude-opus-4.6"},
		{"claude-3.7-sonnet", "claude-sonnet-3.7"},
		{"claude-4.5-sonnet", "claude-sonnet-4.5"},
		{"claude-opus-4-6", "claude-opus-4.6"},
		{"claude-sonnet-4.5-20250929", "claude-sonnet-4.5"},
		{"gpt-5-high", "gpt-5"},
		{"gpt-5", "gpt-5"},
		{"gpt-5.3-codex", "gpt-5.3-codex"},
		{"gemini-2.5-pro", "gemini-2.5-pro"},
		{"grok-4.6-build", "grok-4.6-build"},
		{"grok-4-fast", "grok-4-fast"},
		{"o3-deep", "o3-deep"},
		{"auto", "auto"},
		{"", ""},
	}
	for _, c := range cases {
		if got := Normalize("cursor", c.in); got != c.want {
			t.Errorf("Normalize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestResolveVersionFirstIDs(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	r, norm, ok := Resolve("anthropic", "claude-4.6-opus-high-thinking", now)
	if !ok || norm != "claude-opus-4.6" {
		t.Fatalf("resolve opus norm=%q ok=%v", norm, ok)
	}
	if r.Miss != 5 || r.CacheRead != 0.5 || r.CacheCreate != 6.25 || r.Output != 25 {
		t.Fatalf("opus-4.6 card %+v", r)
	}
	r, norm, ok = Resolve("openai", "gpt-5-high", now)
	if !ok || norm != "gpt-5" {
		t.Fatalf("resolve gpt-5 norm=%q ok=%v", norm, ok)
	}
	if r.Miss != 1.25 || r.CacheRead != 0.125 || r.CacheCreate != 0 || r.Output != 10 {
		t.Fatalf("gpt-5 card %+v", r)
	}
}

func TestResolveUnknownStaysUnavailable(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	if r, norm, ok := Resolve("acme", "mystery-9000", now); ok {
		t.Fatalf("unknown must not invent a price: %+v norm=%q", r, norm)
	}
	// version-first id that normalizes to an unlisted model: no haiku-4 row.
	if _, norm, ok := Resolve("anthropic", "claude-4-haiku", now); ok {
		t.Fatalf("%s must stay unpriced (no haiku-4 list row)", norm)
	}
}

func TestResolveMemoConsistent(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	r1, n1, ok1 := Resolve("anthropic", "claude-4.6-opus-high-thinking", now)
	r2, n2, ok2 := Resolve("anthropic", "claude-4.6-opus-high-thinking", now)
	if r1 != r2 || n1 != n2 || ok1 != ok2 {
		t.Fatalf("memo mismatch %+v/%q/%v vs %+v/%q/%v", r1, n1, ok1, r2, n2, ok2)
	}
	if !ok1 {
		t.Fatal("expected priced")
	}
}

func TestResolveMatchesLookupSemantics(t *testing.T) {
	dated := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	for _, ts := range []time.Time{{}, dated} {
		r, norm, ok := Resolve("anthropic", "claude-4.6-opus-high-thinking", ts)
		want, wantOK := Lookup("anthropic", norm, ts)
		if ok != wantOK || r != want {
			t.Fatalf("ts=%v Resolve %+v/%v vs Lookup %+v/%v", ts, r, ok, want, wantOK)
		}
		if !ok {
			t.Fatalf("ts=%v opus-4.6 must price", ts)
		}
	}
}

func TestResolveHistoricalWindow(t *testing.T) {
	old := Rate{
		Vendor: "anthropic", Model: "res-hist",
		Miss: 9, Output: 9,
		From:    time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Version: "old",
	}
	cur := Rate{
		Vendor: "anthropic", Model: "res-hist",
		Miss: 1, Output: 1,
		From:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Version: "new",
	}
	prev := table
	table = []Rate{old, cur}
	defer func() { table = prev }()

	r, _, ok := Resolve("anthropic", "res-hist", time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC))
	if !ok || r.Version != "old" || r.Miss != 9 {
		t.Fatalf("old window %+v ok=%v", r, ok)
	}
	r, _, ok = Resolve("anthropic", "res-hist", time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	if !ok || r.Version != "new" || r.Miss != 1 {
		t.Fatalf("new window %+v ok=%v", r, ok)
	}
	r, _, ok = Resolve("anthropic", "res-hist", time.Time{})
	if !ok || r.Version != "new" {
		t.Fatalf("undated must use open card %+v ok=%v", r, ok)
	}
}

func TestEventPricesVersionFirstID(t *testing.T) {
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	e := event.UsageEvent{
		Vendor: "anthropic", Model: "claude-4.6-opus-high-thinking",
		Miss: 1_000_000, CacheRead: 2_000_000, Output: 100_000,
		Timestamp: now,
	}
	ch := Event(e)
	if !ch.OK {
		t.Fatal("version-first id must price through normalization")
	}
	// opus-4.6 card: 5 / 0.5 / 6.25 / 25 USD per 1M.
	want := int64(1_000_000*5 + 2_000_000*0.5 + 100_000*25)
	if ch.Micro != want {
		t.Fatalf("Micro = %d, want %d", ch.Micro, want)
	}
}

func TestRequestRateBoundaries(t *testing.T) {
	for _, tc := range []struct {
		v, m        string
		threshold   int64
		short, long float64
	}{
		{"openai", "gpt-6.3-astra", 272001, 8, 16},
		{"openai", "gpt-6.1-sol", 272001, 2, 4},
		{"xai", "grok-4.7", 200000, 2, 4},
		{"anthropic", "claude-haiku-5-5", 100001, .1, .5},
		{"minimax", "MiniMax-M3", 512001, .3, .6},
	} {
		e := event.UsageEvent{Vendor: tc.v, Model: tc.m, Miss: 1, CacheRead: tc.threshold - 2, Output: 100000}
		if r, _, ok := ResolveEvent(e); !ok || r.Miss != tc.short {
			t.Errorf("short %s %+v", tc.m, r)
		}
		e.CacheRead++
		if r, _, ok := ResolveEvent(e); !ok || r.Miss != tc.long {
			t.Errorf("long %s %+v", tc.m, r)
		}
		e.SkipRequest = true
		if c := Event(e); !c.OK || !c.StandardFallback || c.LongTier {
			t.Errorf("expected labeled base rate for %s", tc.m)
		}
	}
	if Event(event.UsageEvent{Source: "codex", RequestID: "session\x1f1", Vendor: "openai", Model: "gpt-6.3-astra", Miss: 10000000}).LongTier {
		t.Error("unverified first cumulative observation priced as long")
	}
}

func TestVerifiedAliasesAndHistoricalRates(t *testing.T) {
	for _, model := range []string{"kimi-code/k3", "kimi-code/k3.1-pro", "kimi-code/k3.1-pro-highspeed"} {
		if !Event(event.UsageEvent{Vendor: "moonshot", Model: model, Miss: 100}).OK {
			t.Error(model)
		}
	}
	for _, e := range []event.UsageEvent{
		{Vendor: "xai", Model: "grok-4.7-build-fast"}, {Vendor: "cursor", Model: "composer-2.5"},
		{Vendor: "anthropic", Model: "claude-opus-5-5-fast"}, {Vendor: "openai", Model: "gpt-6.3-astra-max"},
		{Vendor: "zhipu", Model: "glm-4.6v"}, {Vendor: "moonshot", Model: "other/k3"},
	} {
		if Event(e).OK {
			t.Error(e.Model)
		}
	}
	at := time.Date(2026, 9, 10, 4, 0, 0, 0, time.UTC)
	for _, d := range []time.Duration{0, -time.Second, 0} {
		e := event.UsageEvent{Vendor: "deepseek", Model: "deepseek-v4-flash", Miss: 1000000, Timestamp: at.Add(d)}
		r, _, ok := ResolveEvent(e)
		if !ok || (d < 0 && r.Miss != .44) || (d == 0 && r.Miss != .3) {
			t.Error(r)
		}
	}
}

func TestAdditionalInternationalCards(t *testing.T) {
	for _, tt := range []struct {
		vendor, model      string
		input, cache, want int64
	}{
		{"google", "gemini-3.1-pro-preview", 200000, 0, 400012},
		{"google", "gemini-3.1-pro-preview", 200001, 0, 800022},
		{"alibaba", "qwen3.7-max-2026-05-20", 500000, 0, 1250007},
		{"alibaba", "qwen3.8-max", 500000, 0, 1000006},
		{"alibaba", "qwen3.8-max", 500000, 1, 0},
		{"alibaba", "qwen4-max", 500000, 0, 0},
		{"xiaomi", "mimo-v2.6-flash", 1000000, 1000000, 142800},
	} {
		got := Event(event.UsageEvent{Vendor: tt.vendor, Model: tt.model, Miss: tt.input, CacheRead: tt.cache, Output: 1})
		if got.OK != (tt.want > 0) || got.Micro != tt.want {
			t.Errorf("%s got %+v want %d", tt.model, got, tt.want)
		}
	}
}

func TestBuildAndAPIUseDistinctTiers(t *testing.T) {
	for _, tc := range []struct {
		source, model  string
		input, calls   int64
		rate           float64
		fallback, long bool
	}{
		{"grok", "grok-4.7-build", 256000, 1, 2, false, false},
		{"grok", "grok-4.7-build", 256001, 1, 4, false, true},
		{"grok", "grok-4.7-build-fast", 256001, 1, 6, false, true},
		{"grok", "grok-4.7-build-fast", 600000, 3, 4, true, false},
		{"grok", "grok-4.7-build", 600000, 0, 2, true, false},
		{"grok", "grok-4.7-build", 250000, 3, 2, false, false},
		{"cursor", "cursor-grok-4.6-xhigh-fast", 10000, 0, 4, false, false},
		{"cursor", "grok-4.7-high-fast", 240000, 0, 4, false, false},
		{"cursor", "grok-4.5-fast-xhigh", 170000, 0, 4, false, false},
		{"api", "grok-4.7", 200000, 0, 4, false, true},
	} {
		e := event.UsageEvent{Vendor: "xai", Source: tc.source, Model: tc.model, Miss: tc.input - 1, CacheRead: 1, Output: 40000, GrokCalls: tc.calls}
		c := Event(e)
		if !c.OK || c.StandardFallback != tc.fallback || c.LongTier != tc.long || c.Miss != Micro(e.Miss, tc.rate) {
			t.Errorf("case %+v charge %+v", tc, c)
		}
	}
	if Event(event.UsageEvent{Vendor: "xai", Source: "cursor", Model: "grok-bot-automation", Miss: 30000}).OK {
		t.Fatal("bot route received a price")
	}
}
