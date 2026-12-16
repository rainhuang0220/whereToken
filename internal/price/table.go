package price

import "time"

// table is the public list-price card. Values are USD per million tokens.
// Each row uses the vendor's public USD page in catalog.go. The default is
// a current-card comparison for all timestamps, except explicit windows.
var table = []Rate{
	// Anthropic — platform.claude.com/docs/en/about-claude/pricing
	// Cache write = 5-minute cache write. 1-hour writes are not in the ledger.
	anth("fable-5.2", 8, .20, 10, 40),
	anth("mythos-5.2", 8, .20, 10, 40),
	anth("fable-5.1", 10, .25, 12.5, 50),
	anth("mythos-5.1", 10, .25, 12.5, 50),
	anth("opus-5.5", 4, .20, 5, 20),
	anth("sonnet-5.5", 2, .10, 2.5, 10),
	tier(anth("haiku-5.5", .1, .01, .125, .5), 100001, 5, 5),
	anth("fable-5", 10, 1.00, 12.50, 50),
	anth("mythos-5", 10, 1.00, 12.50, 50),
	anth("opus-4.8", 5, 0.50, 6.25, 25),
	anth("opus-4.7", 5, 0.50, 6.25, 25),
	anth("opus-4.6", 5, 0.50, 6.25, 25),
	anth("opus-4.5", 5, 0.50, 6.25, 25),
	anth("opus-5", 5, 0.50, 6.25, 25),
	anth("opus-4.1", 15, 1.50, 18.75, 75),
	anth("opus-4", 15, 1.50, 18.75, 75),
	anth("sonnet-4.6", 3, 0.30, 3.75, 15),
	anth("sonnet-4.5", 3, 0.30, 3.75, 15),
	anth("sonnet-5", 2, 0.20, 2.50, 10),
	anth("sonnet-4", 3, 0.30, 3.75, 15),
	anth("haiku-4.5", 1, 0.10, 1.25, 5),

	// Public API and Build product cards have different long thresholds.
	tier(xai("grok-4.7", 2, .5, 0, 6), 200000, 2, 2),
	reference(tier(xai("grok-4.7-build", 2, .5, 0, 6), 256001, 2, 2)),
	reference(tier(xai("grok-4.7-build-fast", 4, 1, 0, 12), 256001, 1.5, 1.5)),
	reference(xai("grok-4.6-build", 2, .5, 0, 6)),
	reference(xai("grok-4.6-build-fast", 4, 1, 0, 12)),
	reference(xai("grok-4.5-build", 2, .5, 0, 6)),
	reference(xai("grok-4.5-build-fast", 4, 1, 0, 18)),
	tier(xai("grok-4.6", 2, 0.50, 0, 6), 200000, 2, 2),
	tier(xai("grok-4.5", 2, 0.30, 0, 6), 200000, 2, 2),
	tier(xai("grok-4.3", 1.25, 0.20, 0, 2.50), 200000, 2, 2),
	xai("grok-build-0.1", 1, 0.20, 0, 2),

	// OpenAI — developers.openai.com/api/docs/pricing short-context + long-standing 4o card
	tier(oai("gpt-6.3-astra", 8, .4, 10, 40), 272001, 2, 1.5),
	tier(oai("gpt-6.2-astra", 8, .4, 10, 40), 272001, 2, 1.5),
	tier(oai("gpt-6-astra", 10, 1, 12.5, 50), 272001, 2, 1.5),
	tier(oai("gpt-6.2-sol", 2, .1, 2.5, 10), 272001, 2, 1.5),
	tier(oai("gpt-6.1-sol", 2, .1, 2.5, 10), 272001, 2, 1.5),
	tier(oai("gpt-6-sol", 2, .2, 2.5, 10), 272001, 2, 1.5),
	tier(oai("gpt-6.1-terra", 1, .05, 1.25, 5), 272001, 2, 1.5),
	tier(oai("gpt-6-luna", .1, .01, .125, .5), 272001, 2, 1.5),
	tier(oai("gpt-5.5", 5, .5, 0, 30), 272001, 2, 1.5),
	tier(oai("gpt-5.5-pro", 30, 0, 0, 180), 272001, 2, 1.5),
	tier(oai("gpt-5.4", 2.5, .25, 0, 15), 272001, 2, 1.5),
	tier(oai("gpt-5.4-pro", 30, 0, 0, 180), 272001, 2, 1.5),
	oai("gpt-5.4-mini", .75, .075, 0, 4.5),
	oai("gpt-5.4-nano", .20, .02, 0, 1.25),
	oai("gpt-5.2", 1.75, .175, 0, 14),
	oai("gpt-5.2-pro", 21, 0, 0, 168),
	oai("gpt-5.1", 1.25, .125, 0, 10),
	oai("gpt-5.1-codex-max", 1.25, .125, 0, 10),
	oai("gpt-5-codex", 1.25, .125, 0, 10),
	oai("gpt-4o-mini", 0.15, 0.075, 0, 0.60),
	oai("gpt-4o", 2.50, 1.25, 0, 10),
	oai("gpt-4.1-mini", 0.40, 0.10, 0, 1.60),
	oai("gpt-4.1", 2.00, 0.50, 0, 8),
	tier(oai("gpt-5.6-sol", 5.00, 0.50, 6.25, 30), 272001, 2, 1.5),
	tier(oai("gpt-5.6-terra", 2.00, 0.20, 2.50, 12), 272001, 2, 1.5),
	tier(oai("gpt-5.6-luna", 0.20, 0.02, 0.25, 1.20), 272001, 2, 1.5),
	oai("gpt-5.3-codex", 1.75, 0.175, 0, 14),
	oai("gpt-5-mini", 0.25, 0.025, 0, 2),
	oai("gpt-5-nano", 0.05, 0.005, 0, 0.40),
	oai("gpt-5", 1.25, 0.125, 0, 10),
	oai("o4-mini", 1.10, 0.275, 0, 4.40),
	oai("o3-mini", 1.10, 0.55, 0, 4.40),
	oai("o3", 2.00, 0.50, 0, 8),

	// Kimi K3 default cache-write TTL. Older K2 models have no write price.
	kimi("kimi-k3.1-pro", 2, .20, 2, 10),
	kimi("kimi-k3.1-pro-highspeed", 4, .20, 4, 20),
	kimi("kimi-k3", 3, .30, 3, 15),
	kimi("kimi-k2.7-code-highspeed", 1.90, 0.38, 0, 8.00),
	kimi("kimi-k2.7-code", 0.95, 0.19, 0, 4.00),
	kimi("kimi-k2.6", 0.95, 0.16, 0, 4.00),
	kimi("kimi-k2.5", 0.60, 0.10, 0, 3.00),

	// Z.ai — docs.z.ai/guides/overview/pricing. Cache write
	// storage is listed as limited-time free, so CacheCreate bills $0
	// (CreateFree). The GLM-*.7/4.5-Flash rows are list-price free and stay
	// unpriced here so they never render as $0.
	zhi("glm-5.4", 1.4, .26, 0, 4.4),
	zhi("glm-5.3-flash", .15, .03, 0, .5),
	zhi("glm-5.3-flashx", .37, .075, 0, 1.25),
	zhi("glm-5.3-flashx-legal", .37, .075, 0, 1.25),
	zhi("glm-5.3", 1.4, 0.26, 0, 4.4),
	zhi("glm-5.2", 1.4, 0.26, 0, 4.4),
	zhi("glm-5.1", 1.4, 0.26, 0, 4.4),
	zhi("glm-5-turbo", 1.2, 0.24, 0, 4.0),
	zhi("glm-5", 1.0, 0.20, 0, 3.2),
	zhi("glm-4.7", 0.6, 0.11, 0, 2.2),
	zhi("glm-4.7-flashx", 0.07, 0.01, 0, 0.4),
	zhi("glm-4.6", 0.6, 0.11, 0, 2.2),
	zhi("glm-4.5", 0.6, 0.11, 0, 2.2),
	zhi("glm-4.5-x", 2.2, 0.45, 0, 8.9),
	zhi("glm-4.5-air", 0.2, 0.03, 0, 1.1),
	zhi("glm-4.5-airx", 1.1, 0.22, 0, 4.5),

	// DeepSeek peak reference. Preserve legacy IDs on the August card
	// before the official September 10 change, at 04:00 UTC.
	ds("deepseek-flash", .30, .006, 0, 1.20),
	legacyFlash("deepseek-v4-flash"),
	legacyFlash("deepseek-v4-flash-vision-exp"),
	flash("deepseek-v4-flash"),
	flash("deepseek-v4-flash-vision-exp"),
	ds("deepseek-v4-pro", 1.32, 0.044, 0, 3.96),

	// Google Standard. Cache storage is billed by the hour.
	tier(ggl("gemini-3.1-pro-preview", 2, .2, 0, 12), 200001, 2, 1.5),
	tier(ggl("gemini-3.1-pro-preview-customtools", 2, .2, 0, 12), 200001, 2, 1.5),
	ggl("gemini-4-carbon", 4, .20, 0, 20),
	ggl("gemini-4-neon", 3, .15, 0, 15),
	ggl("gemini-4-hydrogen", 1.5, .075, 0, 7.5),
	ggl("gemini-2.5-flash-lite", 0.10, 0.01, 0, 0.40),
	ggl("gemini-2.5-flash", 0.30, 0.03, 0, 2.50),
	ggl("gemini-2.0-flash-lite", 0.075, 0, 0, 0.30),
	ggl("gemini-2.0-flash", 0.10, 0.025, 0, 0.40),
	ggl("gemini-3.5-flash-lite", 0.30, 0.03, 0, 2.50),
	ggl("gemini-3.5-flash", 1.50, 0.15, 0, 9.00),

	// MiniMax Standard, permanent discount for M3.
	mm("minimax-m4", .80, .05, 0, 3.10),
	mm("minimax-m4-highspeed", 1.60, .10, 0, 6.20),
	mm("minimax-m3.1-flash", .15, .015, 0, .60),
	tier(mm("minimax-m3", .3, .06, 0, 1.2), 512001, 2, 2),
	mm("minimax-m2.7-highspeed", 0.60, 0.06, 0.375, 2.40),
	mm("minimax-m2.7", 0.30, 0.06, 0.375, 1.20),
	mm("minimax-m2.5-highspeed", 0.60, 0.03, 0.375, 2.40),
	mm("minimax-m2.5", 0.30, 0.03, 0.375, 1.20),
	mm("minimax-m2.1-highspeed", 0.60, 0.03, 0.375, 2.40),
	mm("minimax-m2.1", 0.30, 0.03, 0.375, 1.20),
	// Alibaba Model Studio International. Cache mode is unknown.
	ali("qwen3.8-max", 2, 0, 0, 6),
	ali("qwen3.8-max-0902", 2, 0, 0, 6),
	ali("qwen3.7-max", 2.5, 0, 0, 7.5),
	ali("qwen3.7-max-2026-05-20", 2.5, 0, 0, 7.5),
	ali("qwen3.7-max-2026-06-08", 2.5, 0, 0, 7.5),

	mi("mimo-v2.6-flash", .14, .0028, 0, .28),
	mi("mimo-v2.6-pro-ultraspeed", 4.35, .036, 0, 8.7),
	mi("mimo-v2.6-pro", .435, .0036, 0, .87),
	retiredMi(),
	reference(composer("composer-2.5", .5, .2, 0, 2.5)),
	reference(composer("composer-2.5-fast", 3, .5, 0, 15)),
}

func retiredMi() Rate {
	r := mi("mimo-v2.5-pro", .435, .0036, 0, .87)
	r.To = time.Date(2026, 10, 21, 2, 0, 0, 0, time.UTC)
	r.URL = "https://mimo.mi.com/models/zh-CN/mimo-v2.5-pro"
	return r
}

func legacyFlash(model string) Rate {
	r := ds(model, .44, .014, 0, 1.32)
	r.To = flash(model).From
	r.Verified = "2026-08-25"
	return r
}
func flash(model string) Rate {
	r := ds(model, .30, .006, 0, 1.20)
	r.From = time.Date(2026, 9, 10, 4, 0, 0, 0, time.UTC)
	return r
}

func reference(r Rate) Rate {
	r.ProductOnly = true
	r.URL = "https://docs.grok.com/build/agents-window/models-and-pricing"
	return r
}
func tier(r Rate, from int64, input, output float64) Rate {
	r.LongFrom = from
	r.LongInputFactor = input
	r.LongOutputFactor = output
	return r
}

// card returns a list-price row constructor pinned to one vendor's public
// API list. Rows default to an open validity window.
func card(vendor, source string) func(model string, miss, cacheRead, cacheCreate, output float64) Rate {
	return cardOpt(vendor, source, false)
}

// cardOpt is card with the cache-write-is-free flag some cards declare.
func cardOpt(vendor, source string, createFree bool) func(model string, miss, cacheRead, cacheCreate, output float64) Rate {
	return func(model string, miss, cacheRead, cacheCreate, output float64) Rate {
		r := Rate{
			Vendor: vendor, Model: model,
			Miss: miss, CacheRead: cacheRead, CacheCreate: cacheCreate, Output: output,
			From:   time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			Source: source, Version: CardVersion,
			CreateFree: createFree,
		}
		// Rows no longer reproduced in full on current public pages retain
		// their original verification date rather than inheriting today's.
		switch model {
		case "grok-build-0.1", "minimax-m2.1", "minimax-m2.1-highspeed", "minimax-m2.5", "minimax-m2.5-highspeed", "minimax-m2.7", "minimax-m2.7-highspeed":
			r.Verified = "2026-08-19"
		case "glm-5-turbo":
			r.Verified = "2026-08-25"
		case "kimi-k2.5", "kimi-k2.6", "kimi-k2.7-code", "kimi-k2.7-code-highspeed":
			r.Verified = "2026-08-20"
		case "gemini-2.0-flash", "gemini-2.0-flash-lite", "gemini-2.5-flash", "gemini-3.5-flash":
			r.Verified = "2026-08-13"
		case "gpt-5-codex", "gpt-5.1-codex-max", "gpt-5.3-codex", "gpt-5", "gpt-5-mini", "gpt-5-nano", "o3", "o3-mini", "o4-mini":
			r.URL = "https://developers.openai.com/api/docs/models/" + model
		}
		return r
	}
}

var (
	ali      = card("alibaba", "alibaba_international")
	mi       = card("xiaomi", "mimo_api_list")
	composer = card("cursor", "composer_product")
	anth     = card("anthropic", "anthropic_api_list")
	xai      = card("xai", "xai_api_list")
	oai      = card("openai", "openai_api_list")
	mm       = card("minimax", "minimax_api_list")
	kimi     = card("moonshot", "moonshot_api_list")
	ggl      = card("google", "google_api_list")
	// Z.ai lists cache-write storage as limited-time free: bill it $0.
	zhi = cardOpt("zhipu", "zai_api_list", true)
	ds  = card("deepseek", "deepseek_api_list")
)
