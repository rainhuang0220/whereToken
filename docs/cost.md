# Cost (public list estimates)

whereToken can attach a **USD estimate** to priced models. This is **not** a
provider invoice and **not** what a subscription or bundled credit actually
billed.

```text
priced event
    ↓
list price card (vendor + canonical model + timestamp window)
    ↓
miss_cost + cache_read_cost + cache_create_cost + output_cost
```

Reasoning is never charged as its own line. If an adapter already folded
reasoning into `Output` (Codex, OpenCode, Kilo CLI, ZCode), only `Output`
is priced. Grok and MiniMax store reasoning beside output and do **not** add
it to `Total`; that reasoning is also not priced (it is not treated as a
second output line).

## Per-model estimate

Since v0.6.0 the estimate is aggregated per **(vendor, normalized model)**:
each event's model id is normalized to the pricing card's canonical id,
priced against that card row, and summed per token category:

```text
model_cost = miss × miss_rate / 1M
           + cache_read × cache_read_rate / 1M
           + cache_create × cache_create_rate / 1M
           + output × output_rate / 1M
```

Unit prices are always displayed as **USD per 1M tokens**. A component with
no list rate stays unavailable (`—` / `null`), never `$0`; a card-listed
free component bills `$0` and is marked 限免. The dashboard 估价 cell shows
the two-decimal total and opens a per-vendor, per-model breakdown with a
TOTAL row; `wheretoken pricing --usage` prints the same rows in the
terminal; `/api/summary` exposes them as `by_model`.

Model ids that arrive **version-first** are normalized to the card's
family-first ids before matching: Cursor's API sends
`claude-4.6-opus-high-thinking` / `claude-4.5-sonnet` / `gpt-5-high`, which
price against the `opus-4.6` / `sonnet-4.5` / `gpt-5` rows. Trailing
effort/thinking suffixes (`-high`, `-low`, `-medium`, `-thinking`) are
stripped. The raw id stays on the event for drill-down display; only pricing
sees the normalized form, and resolution is memoized per
vendor/model/day except for cards with sub-day cutovers.

## Inspect the card

`wheretoken pricing` prints the same table the calculator reads — there is
no second copy to drift. Each vendor block shows the official source page
and the date a maintainer last verified the rates against it (a verification
date, not the program's run date).

```bash
wheretoken pricing                      # full card
wheretoken pricing --vendor anthropic   # one vendor
wheretoken pricing --model opus         # fuzzy / canonicalized match
wheretoken pricing --json               # stable schema for scripts
wheretoken pricing --usage              # your ledger, priced per model
wheretoken pricing --usage --since 7d   # report window flags apply
```

`--usage` runs a scan and prices each (vendor, model) against the same card:
per-category tokens (M), per-category unit rates (`—` when unlisted), model
cost, and a TOTAL row that matches the dashboard 估价. Unpriced models keep
their tokens visible with an unavailable cost, never a fake total. `--usage`
takes the report's window flags (`--today` / `--since` / `--from` / `--to`)
and `--offline`; `--usage --json` adds a `usage` block to the card payload.

An unlisted component renders as `—` (unknown, never `$0`); a card-listed
free component renders as `$0.00 限免`. In JSON those are `null` and
`0` + `"cache_create_free": true`. `--model` uses the calculator's own
normalization: `claude-opus-4-1` finds the `opus-4.1` row, while a dated
suffix like `claude-opus-4-1-20250805` intentionally matches nothing.

## Coverage and status

Coverage is `100 × priced_tokens / total` for the selected window, vendor or model. The denominator includes unknown models and tokens whose price tier cannot be determined. A zero denominator gives no percentage. A positive total with no priced tokens gives 0% and no dollar amount. The dashboard, terminal report and `pricing --usage` show coverage. JSON exposes `priced_tokens`, `unpriced_tokens` and `cost_coverage_pct`.

| `cost_status` | Meaning | Amount |
| --- | --- | --- |
| `complete` | All measured tokens priced | Public list equivalent |
| `partial` | Some tokens priced | Subtotal of priced events only |
| `unavailable` | No priced tokens | Omitted |

Each nonempty component must have an applicable rate for the event to count. A listed free cache write is allowed. The estimator carries fractional microdollars across requests for each component. Amounts rounding to $0.0000 are omitted. Coverage describes price availability and cannot establish how complete collection was.

## Card and scope

The 2026-12-17 card compares usage against standard public USD prices. A row with a specific validity window applies in `[from, to)`. Undated events use an open-ended row. Earlier verification dates and alternate source URLs on individual rows override vendor defaults. Most historical events use the current reference price. Reconstructing past invoices requires provider billing records.

Input length for tier selection is the sum of miss, cached read and cache write for one request. The entire request uses the selected rate. Aggregates under the threshold fit the short tier. When the input reaches a higher tier but the record may combine calls, use the model's published base rate on its measured volumes. This includes Cursor account aggregates, ambiguous first Codex observations and Grok turns without single-call evidence. The estimate can understate long-context usage. A window size is never a minimum token charge.

The terminal and dashboard mark this fallback separately. JSON includes `standard_fallback_tokens` for those records and `long_tier_tokens` for confirmed long requests. Both fields count all components of priced records, including output. Both are subsets of `priced_tokens`. A mixed-tier or partial model row omits a single unit price. Raw unpriced model names remain distinct. An exact raw `--model` filter runs before alias grouping.

| Official source | Scope |
| --- | --- |
| [OpenAI](https://developers.openai.com/api/docs/pricing.md) | Standard text prices. Eligible models switch above 272,000 input tokens. Listed cache writes use the 30-minute rate. |
| [Anthropic](https://platform.claude.com/docs/en/about-claude/pricing) | Five-minute cache write reference. Haiku 5.5 switches above 100,000. |
| [xAI](https://docs.grok.com/developers/pricing) | Eligible models switch at 200,000. Bot, default and unknown Fast variants have no assumed API rate. |
| [Google](https://aistudio.google.com/docs/pricing) | Standard paid text tier. Gemini 3.1 Pro Preview switches above 200,000. Hourly cache storage has no write-token rate. |
| [Moonshot](https://platform.kimi.ai/docs/pricing/chat) | Default write TTL for K3. [Kimi Code](https://www.kimi.com/code/docs/en/kimi-code/models.html) IDs map only for documented routes. Bare k3 stays unpriced. |
| [MiniMax](https://platform.minimax.io/docs/pricing/overview) | Standard M3 switches above 512,000. Older M2 rows retain earlier verification dates. |
| [Z.ai](https://docs.z.ai/guides/overview/pricing) | Cache write storage listed as temporarily free. |
| [DeepSeek](https://api-docs.deepseek.com/quick_start/pricing) | Peak reference, no time-of-day discounts. Legacy Flash IDs switch at the [September 10 change](https://api-docs.deepseek.com/news/news260910/) at 04:00 UTC. |
| [Xiaomi](https://mimo.mi.com/platform/docs/zh-CN/price/pay-as-you-go) | MiMo 2.6 USD prices and a dated [2.5 Pro](https://mimo.mi.com/models/zh-CN/mimo-v2.5-pro) row. |
| [Alibaba](https://www.alibabacloud.com/help/en/model-studio/model-pricing) | Model Studio International for listed Qwen Max IDs. Ambiguous regions and cache modes stay unpriced. |
| [Cursor and Grok Build](https://docs.grok.com/build/agents-window/models-and-pricing) | Use the published add-on price for recognized product IDs from their matching tool. Build 4.5 and 4.6 have flat rows. [Build 4.7](https://docs.grok.com/build/agents-window/models/grok-4-7) switches above 256,000 input tokens for both regular and Fast. Composer 2.5 and Fast have separate rows. |

Cursor account usage is valued by the recognized underlying API model where supported. A subscription fee, a toolkit bill, non-USD pricing such as Doubao, and unknown rates never supply missing USD components. The estimator does not infer discounts, special service tiers, tool calls, or cache lifetime from a token count.


Grok CLI reports a turn by model. Use `modelCalls` for that model or an agreeing single-model turn. A count of one allows long pricing. Never multiply a whole turn by the long rate based on average or summed input. The local index stores call counts, and the ledger associates them with the exact usage payload. No provider cost counters, quota balances, or transcripts enter the price calculation.
