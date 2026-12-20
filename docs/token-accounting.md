# Token accounting

whereToken normalizes each adapter into the same six figures. This file is the
product definition. The math follows the code in `internal/metric` and the
adapters; it is not adjusted to make the document prettier.

## Normalized fields

| Field | Meaning |
| ----- | ------- |
| **Miss** | Tokens billed as a fresh input read: prompt text the model had to ingest that was not served from cache. |
| **Cache Read** | Input tokens served from a prompt cache (Anthropic-style cache hits, Grok cached reads, Codex cached input, …). |
| **Cache Create** | Input tokens written into a prompt cache on this request (cache writes / cache creation). |
| **Output** | Completion tokens produced by the model. Some adapters fold reasoning tokens into this column; see the mapping table. |
| **Reasoning** | Hidden / reasoning tokens when the source exposes them as a separate number. Stored on the event for explanation. **Not added again** in `Total`. |
| **Total** | `Miss + Cache Read + Cache Create + Output`. |

```text
Total =
    Miss
  + Cache Read
  + Cache Create
  + Output
```

Reasoning is **not** a sixth addend. If an adapter already included reasoning
inside `Output` (Codex, OpenCode, Kilo CLI, ZCode), adding `Reasoning` again
would double-count.

## Durable ledger

Confirmed per-request facts are stored in `ledger.v1.db`, outside the scan
cache. On macOS that file is under Application Support. On Windows it is under
`%APPDATA%`. Elsewhere it is under `$XDG_DATA_HOME`. `wheretoken rebuild`
deletes the scan index only.

A deleted source log does not delete a fact. A repeated scan inserts a new
identity or raises a component the new observation already covers. It does
not lower a stored count. A lower figure is a versioned correction: a newer
parser version, a reason, and the replacement event. Applying that same
correction again does not write a second revision. The revisions keep the
before and after payloads. Their net drop is one local publication permit.
An ordinary scan does not grant that permit. Revert removes the drop that
revision undid. The public wall does not accept that permit from a device
request, and client correction headers are not authorization to publish
the lower total. A per-field maximum on ordinary facts is not applied across two
API observation versions; the newest positive observation is kept whole.

Account API rows (`provider_api`) are not facts. When a scan emits that API
for a source, stored local facts for the source are not added on top.
Each confirmed API response is one observation, identified by its payload.
The same payload twice is one row. A later payload is a second row. Reuse
picks the newest positive observation. It does not max-merge components
from two versions, and a missing observation is not stored or published
as zero.

When a later fetch fails, that newest observation is reused as retained
partial coverage. Its token window is the observation's own dates. Local
token rows for that source are cleared first, so the observation is not
added on top of them. A newer response whose window starts later keeps
the previous observation's earlier days and uses the new response inside
the new window. A successful empty response is not a license to delete
the previous positive observation during an outage.

A scheduled account window records its pagination audit with the observation.
A window that would lower a confirmed UTC day leaves the previous version in
place for reconciliation. A validated explicit zero can confirm coverage. An
availability-only or ambiguous response leaves the window unverified. See
[Profile refresh reliability](profile-refresh-reliability.md).

API observations now retain model-level accounting rows alongside the compatible
daily component table. Recovery preserves original request timestamps, model,
vendor, hashed request identity when provided, and a fixed endpoint provenance.
Observations written by older versions remain readable without a migration;
their missing model attribution is historical unallocated usage.

`wheretoken cursor backfill --from YYYY-MM-DD --to YYYY-MM-DD` revisits inclusive
UTC dates using the already linked account. Only complete API windows enter the
backfill. Each day's four measured components must fit within that day's stored
components. The remainder stays unallocated. A larger component or missing
baseline day is rejected, not estimated. The overlay is bound to the exact
baseline payload and checksum, repeated imports replace it, and new measured
observations take precedence. Backfill does not change token totals, mark old
windows newly complete, or grant a correction permit.

Codex skips the top-level `worktrees/` directory in its home during live scans, deleted-file recovery and cache reads. Project checkouts can contain test copies of session logs. Real `sessions/` and `archived_sessions/` remain eligible.

The ledger stores counts, time, model, vendor, quality, derivation, and the
stable identity. It does not store prompts, transcripts, paths, or credentials.
A path-scoped request id is reduced to the source session id plus the suffix
after the filename, so the same Codex session under `archived_sessions` is
the same fact. Two different request ids with the same token counts stay two
facts. Events with no source-stable id are not given one.

Cache hit rate (when defined):

```text
hit_rate = Cache Read / (Miss + Cache Read + Cache Create)
```

Output is excluded from the hit-rate denominator.

## Quality

Quality is independent of the arithmetic. It answers “how much should you trust
this number?”, not “how was it computed?”.

| Quality | Meaning |
| ------- | ------- |
| `authoritative` | The source exposed these token fields directly and they are treated as complete. |
| `degraded` | A source exists but the numbers are incomplete (Claude stream placeholders after max-merge; Cursor/Trae without a usable account total). A degraded total of 0 is shown as unavailable, not `0.00 M`. |
| `estimated` | whereToken invented a figure. No adapter currently emits this. |
| `absent` | The agent was found (or expected) but there is no usage to show. **Not displayed as zero.** |

Missing usage is never rewritten as `0`.

## Derivation

Derivation answers “how did this value get onto the event?”.

| Derivation | Meaning |
| ---------- | ------- |
| `raw` | Copied from a source field with that meaning. |
| `provider_api` | Copied from that product’s own usage API. |
| `derived` | Computed from other source fields (subtract cache from inclusive input, convert cumulative totals to deltas, fold reasoning into output). |
| `deduplicated` | Several source rows share a request id; whereToken keeps the max of each field. |
| `estimated` | Reserved. Not used. |

## Provider → normalized field map

`Quality` in this table is the usual quality of a successful parse, not a
guarantee for every row.

| Provider | Raw field | whereToken field | Kind | Quality | Notes |
| -------- | --------- | ---------------- | ---- | ------- | ----- |
| Claude Code | `message.usage.input_tokens` | Miss | raw | degraded | Stream rows often start at 0; merge takes max per `requestId` / `message.id`. |
| Claude Code | `message.usage.cache_read_input_tokens` | Cache Read | raw | degraded | More reliable than miss/output on stream rows. |
| Claude Code | `message.usage.cache_creation_input_tokens` | Cache Create | raw | degraded | |
| Claude Code | `message.usage.output_tokens` | Output | raw | degraded | Known to stay at 0/1 on some stream placeholders. |
| Claude Code | `requestId` or `message.id` | Request id | raw | — | Per-line `uuid` is **not** a request id. |
| Kimi Code | `usage.inputOther` | Miss | raw | authoritative | `usage.record` only. |
| Kimi Code | `usage.inputCacheRead` | Cache Read | raw | authoritative | |
| Kimi Code | `usage.inputCacheCreation` | Cache Create | raw | authoritative | |
| Kimi Code | `usage.output` | Output | raw | authoritative | |
| Grok CLI | `inputTokens - cachedReadTokens - cacheCreationTokens` | Miss | derived | authoritative | `inputTokens` is inclusive of cache. Negative clamped to 0. |
| Grok CLI | `cachedReadTokens` | Cache Read | raw | authoritative | |
| Grok CLI | `cacheCreationTokens` | Cache Create | raw | authoritative | |
| Grok CLI | `outputTokens` | Output | raw | authoritative | |
| Grok CLI | `modelCalls` | Pricing evidence | raw | optional | Only for tier selection. Does not change token or turn counts. |
| Grok CLI | `reasoningTokens` | Reasoning | raw | authoritative | Not added into Total. |
| MiniMax Agent | `input_tokens` | Miss | raw | authoritative | `local_runtime_token_usage` only. Each row is one request; same `turn_id` stays distinct. |
| MiniMax Agent | `cache_read_tokens` | Cache Read | raw | authoritative | Per-request cache hit, not a running total. |
| MiniMax Agent | `cache_write_tokens` | Cache Create | raw | authoritative | |
| MiniMax Agent | `output_tokens` | Output | raw | authoritative | Reasoning is not folded in. |
| MiniMax Agent | `reasoning_tokens` | Reasoning | raw | authoritative | Not added into Total. |
| OpenClaw | `message.usage.input` | Miss | raw | authoritative | Session JSONL, including `.jsonl.reset.*` / `.jsonl.deleted.*`. |
| OpenClaw | `message.usage.cacheRead` | Cache Read | raw | authoritative | |
| OpenClaw | `message.usage.cacheWrite` | Cache Create | raw | authoritative | |
| OpenClaw | `message.usage.output` | Output | raw | authoritative | `usage.cost` is ignored. |
| OpenClaw | `data.usage.input` (trajectory) | Miss | raw | authoritative | Only when that session has no transcript. Prompts are discarded. |
| OpenClaw | `message.responseId` | Request id | raw | — | Per-line `id` is **not** a request id. Trajectory uses `runId`. |
| Codex | Δ `input_tokens` − Δ `cached_input_tokens` | Miss | derived | authoritative | Deltas of `total_token_usage` (or `last_token_usage` if no running total). A rollout this machine already parsed, which Codex later deletes, stays in the normalized scan cache so a published total is not forgotten. |
| Codex | Δ `cached_input_tokens` | Cache Read | derived | authoritative | |
| Codex | Δ `cache_write_input_tokens` | Cache Create | derived | authoritative | CLI 0.145+; often 0 on older logs. |
| Codex | Δ `output_tokens` when inclusive | Output | derived | authoritative | Count reasoning once when declared totals prove inclusion. Retain the legacy sum where evidence is missing or ambiguous. |
| Codex | Δ `reasoning_output_tokens` | Reasoning | derived | authoritative | Also included in Output; not added again. |
| Qoder | `message.usage.input_tokens`, `output_tokens`, `cache_read_input_tokens`, `cache_creation_input_tokens` | Miss, Output, Cache Read, Cache Create | raw | authoritative when populated | Require all four nonnegative meters and a positive sum. Redacted rows remain degraded. Credits are separate. |
| OpenCode | `tokens.input` | Miss | raw | authoritative | From `message.data`. |
| OpenCode | `tokens.cache.read` | Cache Read | raw | authoritative | |
| OpenCode | `tokens.cache.write` | Cache Create | raw | authoritative | |
| OpenCode | `tokens.output + tokens.reasoning` | Output | derived | authoritative | |
| OpenCode | `tokens.reasoning` | Reasoning | raw | authoritative | Also included in Output. |
| Cursor | API `inputTokens` | Miss | provider_api | authoritative | DashboardService `GetFilteredUsageEvents`, when the local session is a JWT or `wheretoken cursor connect` has unsealed it. A sealed session without that choice does not call the API. Local bubbles supply requests/turns, not this column, when a complete API response has totals. |
| Cursor | API `cacheReadTokens` | Cache Read | provider_api | authoritative | |
| Cursor | API `cacheWriteTokens` | Cache Create | provider_api | authoritative | |
| Cursor | API `outputTokens` | Output | provider_api | authoritative | Reasoning is not a second output charge. |
| Cursor | local `tokenCount.*` | Miss/Output | raw | degraded | Used only when the account API has no token totals. Missing `tokenCount` is not a measured 0. |
| Trae | `input_token - cache_read_token` | Miss | derived | authoritative | `input_token` includes cache read. |
| Trae | `cache_read_token` | Cache Read | raw | authoritative | |
| Trae | `cache_write_token` | Cache Create | raw | authoritative | |
| Trae | `output_token` | Output | raw | authoritative | |
| Gemini CLI | `tokens.input - tokens.cached` | Miss | derived | authoritative | Session `type=gemini`. |
| Gemini CLI | `tokens.cached` | Cache Read | raw | authoritative | |
| Gemini CLI | `tokens.output + tokens.thoughts` | Output | derived | authoritative | Thinking is billed as output (Codex fold). |
| Gemini CLI | `tokens.thoughts` | Reasoning | raw | authoritative | Also in Output; not added again. |
| Qwen Code | `inputTokens - cachedTokens` | Miss | derived | authoritative | `usage/token-usage-*.jsonl` only. |
| Qwen Code | `cachedTokens` | Cache Read | raw | authoritative | |
| Qwen Code | `outputTokens` | Output | raw | authoritative | |
| Qwen Code | `thoughtsTokens` | Reasoning | raw | authoritative | Not added into Total. |
| Cline | `tokensIn` | Miss | raw | authoritative | `ui_messages.json` metrics only. |
| Cline | `cacheReads` | Cache Read | raw | authoritative | |
| Cline | `cacheWrites` | Cache Create | raw | authoritative | |
| Cline | `tokensOut` | Output | raw | authoritative | `cost` ignored. |
| Roo Code | `tokensIn` | Miss | raw | authoritative | `api_req_started` only. |
| Roo Code | `cacheReads` | Cache Read | raw | authoritative | |
| Roo Code | `cacheWrites` | Cache Create | raw | authoritative | |
| Roo Code | `tokensOut` | Output | raw | authoritative | `cost` ignored. |
| Kilo Code | `tokensIn` | Miss | raw | authoritative | Legacy `api_req_started` only. |
| Kilo Code | `cacheReads` | Cache Read | raw | authoritative | |
| Kilo Code | `cacheWrites` | Cache Create | raw | authoritative | |
| Kilo Code | `tokensOut` | Output | raw | authoritative | `cost` ignored. |
| Kilo CLI | `tokens.input` | Miss | raw | authoritative | `kilo.db` `message.data`, same as OpenCode. |
| Kilo CLI | `tokens.cache.read` | Cache Read | raw | authoritative | |
| Kilo CLI | `tokens.cache.write` | Cache Create | raw | authoritative | |
| Kilo CLI | `tokens.output + tokens.reasoning` | Output | derived | authoritative | |
| Kilo CLI | `tokens.reasoning` | Reasoning | raw | authoritative | Also in Output. |
| ZCode | `input_tokens − cache_read − cache_creation` | Miss | derived | authoritative | `model_usage` input absorbs both cache buckets. |
| ZCode | `cache_read_input_tokens` | Cache Read | raw | authoritative | |
| ZCode | `cache_creation_input_tokens` | Cache Create | raw | authoritative | |
| ZCode | `output_tokens − reasoning_tokens` | Output | derived | authoritative | Output absorbs reasoning. |
| ZCode | `reasoning_tokens` | Reasoning | raw | authoritative | Also removed from Output; never in Total. |

## Request merge

`metric.Aggregate` merges events that share `Source + RequestID` by taking the
**maximum of each token field independently**. A row that only has output cannot
overwrite a sibling row’s miss.

Adapters must not invent a request id from a per-line uuid. That would defeat
the merge and double-count stream placeholders.

Claude Code can copy one streamed response into several sessions. Its
request ID (or message ID fallback) identifies the same request during a
live scan, a partial reread and a ledger-only restore. Each component takes
its maximum across the copies, on the latest observed date. The physical
ledger retains per-session facts for recovery and omission tracking.
Its raw backup checksum can therefore differ from the report total.

## What “总用量” is

With no window flags, CLI / `--json` / dashboard 全部 is **this scan’s
currently visible local data**: every adapter event from files still on
disk (and Cursor/Trae’s product API window when online). It is not “bytes
in `index.v1.db`” and not a provider invoice.

`--today` / `--since` / `--from` / `--to` filter that set in the local
timezone. A source that has history but nothing in the window is omitted
or shows 0 for the window; it is not marked “数据不可用”.

Missing usage (detected tool, no ledger) is **unavailable**, never `0.00 M`.

If source files only append, a later successful scan must not drop tokens.
A `/reset` that renames `session.jsonl` to `session.jsonl.reset.<ts>` is
still visible data. The scan cache can replay deleted Codex rollouts.
Stable facts survive an index rebuild in the durable ledger. Truncation,
unkeyed records, coverage changes and unavailable provider observations
must be diagnosed separately. A missing window must not be converted into
an invented daily breakdown from a public snapshot.

## Checking a total

Use `wheretoken --offline --explain` with the same date and model filters as
the original report. Review the four components, contributions and unpriced
token count. [Accounting design](accounting-design.md) describes the
reconciliation order, coverage flags, upgrade boundaries and test fixtures.

## Local scan index

The SQLite file under `~/.cache/wheretoken/` is a performance cache. File
identity is path + size + mtime + inode, not a content hash. `wheretoken rebuild`
deletes it. Incremental JSONL stores the last **consumed** byte offset, which
stays behind EOF while the last line is still being written. A parse error
on the new tail keeps the cached events for that file. A first-run rebuild
preserves an unimported index before deleting it. Existing confirmed facts
remain available even if the original rollout has since disappeared.

## Cost

Token totals never become USD by a single global price. See [`cost.md`](cost.md).
Estimated API-equivalent cost is optional, never a bill, and never `$0` when
the price is unknown.

## User portrait

The 用户画像 cell (`internal/profile`) — bottom-right of the web dashboard and
of the CLI 2×5 report alike — summarizes the selected
window as a short Chinese phrase plus up to two tags. It is a deterministic
function of the summary metrics — no LLM, no embeddings, no network.

Eight dimensions of the window are each bucketed low / mid / high against
documented thresholds: intensity (tokens per active day), API-equivalent cost
per active day, model diversity, vendor diversity, cache reuse (hit rate),
consistency (active days over the window span), burstiness (peak day over
mean day), and concentration (top model's share of tokens). A fixed priority
chain picks the primary trait and up to two supporting traits; unmeasurable
dimensions (unpriced cost, no cache traffic, no labeled model) are skipped,
never treated as zero.

Wording comes from a ~200-phrase Chinese bank grouped by trait. The pick is
seeded by a local anonymous install identity — the community participant id
when present, otherwise a random UUIDv4 in
`~/.config/wheretoken/install-id` (0600) created on first use. The id is a
random UUID, contains no PII, and never leaves the device; username, HOME,
hostname, and IP are never read into the seed. Selection is bucket-based:
same data + same seed gives the same portrait, and small metric fluctuations
inside a bucket never change the wording — only crossing a bucket boundary
can.

With no records in the window the cell is `—`; below 100k window tokens it
is `数据不足`. Neither state invents a phrase.

## Vibe Coding Wall (`wheretoken card`)

`wheretoken card path.svg` is a presentation of the same canonical summary as
the rest of the product. It does not re-bucket dates, recompute intensity, or
re-estimate cost.

- Source of truth: `metric.AggregateAt(events, turns, now, loc)`.
- Calendar: `Summary.Calendar.All` (merged events). The default CLI report,
  dashboard `/api/summary`, `wheretoken scan --json`, cards, and public
  profiles all use this same request calendar. Repeated stream rows merge by
  per-component maxima and the complete request belongs to its latest row's
  local date.
- `WindowFrom` is this week's Monday minus 52
  weeks; `WindowTo` is today. The SVG wall is a Monday-first 53×7 = 371 cell
  projection of that window, extending through this week's Sunday. Future
  dates are `future`, not empty zeros. `Calendar.All.Days` stays a sparse
  all-history series of positive-usage days.
- Intensity, current/longest streak, and peak use the full historical series.
  Only the 53-week token total and 53-week active-day count clip to
  `[WindowFrom, WindowTo]`.
- All-time tokens are `Summary.All.Total()` — this scan's currently visible
  local data, not a provider invoice.
- Cost is `metric.View(Summary.All)`: complete / partial / unavailable. Partial
  amounts are the priced subset. Unavailable or formatter-suppressed amounts
  render as `—`, never `$0`.
- Agent rows are `Summary.BySource` by token total, mapped through the
  adapter catalog (`metric.LookupSource`). Unknown source ids coalesce to
  `Other`. Then `Total DESC, ID ASC`, top 3 plus `Rest`. Share denominator
  is `Summary.All.Total()`.
- The public card is an allowlisted DTO. Paths, request/session ids, prompts,
  and scan errors do not enter the SVG.

## What Total is not

Total is not USD, not a provider invoice, and not “context window used”.
Optional API-equivalent USD is a separate field (`docs/cost.md`), never folded
into Total, and never written as `$0` when the price is unknown.

## Codex cumulative counters and corrections

For inclusive output the declared total equals input plus output, cache read fits within input, cache write is zero, and reasoning fits within output. Check the cumulative counters and delta, including the previous observation when present. Only publish reasoning as a separate diagnostic. Keep the legacy output plus reasoning when the evidence is incomplete.

For a first cumulative observation, subtract the last call only to test for inheritance. The resulting prefix must match a unique earlier cumulative observation in another session with the same model, including nonzero input, cache read, output and reasoning. Record just the last call on a proven match. Subsequent deltas still start at the full cumulative count. Size alone never proves inheritance.

The scan index retains numerical evidence. The ledger checks the old payload hash before applying a downward change. Version 2 records inclusive output and version 3 removes a proven inherited prefix. Historical corrections, before/after values and the correction permit commit together. Exact checkpoint replays cannot restore a corrected prefix. Reverted records and conflicting payloads are protected. Missing rollouts retain previously confirmed facts.

### Mixed Codex counters (parser version 4)

Within a rollout, keep each distinct standalone `last_token_usage` at its
original timestamp. A trailing call counts immediately. A later cumulative
snapshot can account for the same call. Subtract the intervening calls from
its delta only when the observation order, timestamps, identities and every
counter agree. For example, a cumulative 100, standalone 20 and cumulative
120 yield 120 across two requests. A closing 145 contributes the remaining
25 at its own timestamp. A fully covered snapshot keeps its ledger identity
and contributes neither tokens nor a request.

Distinct request IDs or turn boundaries preserve equal-sized calls. IDs are
used in memory only. An identical unkeyed repeat at a different timestamp
needs a confirming counter. An explicit zero establishes a new origin.
A smaller nonzero snapshot alone cannot prove a reset. Conflicting evidence,
including incompatible component counts or historical payloads, leaves the
unproven reduction unapplied. The local report carries
`codex: MIXED_COUNTERS_UNRESOLVED` and publication pauses. A missing file
does not clear this flag. Restore the complete rollout and run
`wheretoken scan` to verify it again. If the evidence is gone, the ledger
alone cannot reconstruct hidden calls or determine where a counter reset.

On the first normal scan with version 4, live pre-upgrade index entries
are reparsed even when the file is unchanged. Deleted legacy checkpoints
with a recognizable mixed transition retain their prior counts pending
verification. Legacy numeric request keys retain their old sequence.
Newly recognized calls that had no old key use a separate `v4-` suffix.
The ledger compares the closing fact, baseline and retained calls with
the replay before recording a `codex-mixed-overlap` revision. The revision,
replacement and local correction allowance commit together. A fresh import
of already corrected data and a repeated scan grant no extra allowance.

### Reviewing and undoing a local Codex correction

Run `wheretoken corrections` to list recorded mixed-counter corrections.
Compare the event time and the old and new token counts for each affected
request. The 64-character ID identifies one revision locally and hides
the session and request identifiers. An initial scan that already counted
the overlap correctly has no correction to undo.

To restore a prior count, copy the full ID of an active correction and run
`wheretoken corrections undo ID`. This increases local usage by the amount
previously removed. The command checks the recorded payloads, parser versions
and latest revision in the same transaction as the undo. The ID expires
after any later revision of that fact, even when the count returns to the
same value. A retry cannot undo a different correction.

The internal Go API `Ledger.Revert(factID, reason)` can restore the prior
payload of the latest correction while its version and hash still match.
It writes a compensating revision, adjusts the local allowance and prevents
automatic reapplication. Repeating the same revert makes no further change.
The API acts on one local ledger fact. It cannot restore source files,
undo an initial insertion with no revision or change an already published
remote snapshot. Rebuilding the index keeps this local revision history.

### Local evidence for a historical Codex adjustment

A successful scan records the numerical basis for each automatic revision
in the same ledger transaction. An older revision can gain this evidence
when a later scan replays the complete source or a compatible checkpoint.
The previous and replacement amounts alone cannot establish an overlap.
A fresh, correctly counted event with no historical revision supplies no
reduction. The old aggregate correction allowance supplies no evidence.

The local review checks both recorded payload hashes, the current fact and
its version, the latest revision and all supporting facts. A reverted or
superseded revision expires, including when a later edit restores the same
numbers. A missing, omitted or changed supporting fact prevents export.
Outstanding mixed-counter warnings prevent export until resolved.

The three supported corrections use the following checks.

- Inclusive output (version 1 to 2) removes a second copy of reasoning
  where the source confirms that output already includes it.
- Inherited prefix (version 1 or 2 to 3) requires a unique earlier cumulative
  vector in another session. Only the child’s own final call remains.
- Mixed counters (version 1 or 2 to 4) keep the standalone calls and assign
  the residual delta to the closing entry. A full overlap removes one
  request. A partial overlap keeps the request and its residual components.

Only the closing fact's date in the selected time zone, model and vendor
receive the change. Earlier counters and standalone calls can belong to a
different day or model. For example, 100, 20 and 120 previously contributed
140 and now contribute 120. A closing 145 previously gave 165 and now gives
145. Adding an independent 5 later increases the second result to 150 and
leaves the correction ID and the 20-token overlap unchanged.

The local API supplies the current totals for the same date, model and
vendor so the client can compare them with the proposed batch. A fully
covered last entry can leave this group empty. An omitted fact in the same
group prevents export of that group's evidence. Missing data elsewhere
cannot justify a zero. The review uses an opaque ID, parser versions,
reason, numeric counters and request counts. The references to local
facts, exact timestamps, session identifiers and paths stay off the wire.
Device ownership, the remote baseline and prior consumption of a correction
must be checked by Hosted. A local checksum cannot establish any of them.

When one fact passes through versions 1, 2 and then 3 or 4, the final
revision can carry the ID and original amount of the earlier inclusive
correction. Both records must have intact hashes, the first replacement
must equal the second input, and the final counters must independently
confirm the reasoning convention. These two revisions describe one request.
For example, a day corrected from 148 to 146 and then to 123 can explain
a drop of 25 from version 1 or 23 from version 2. The earlier 2 cannot be
deducted again when it has already been applied. A broken link, manual
intervention or a revert prevents use of that chain.

## Archived Grok prefixes

A fully imported Grok history can contain an entire earlier session before
its first new request. When resume metadata has expired, the ledger checks
the UUIDv7 timestamps on both the session and prompt, verifies that every
copied completion predates the new session and matches its original payload,
and requires a unique, complete chain to a one-request root. An identical
token count alone has no effect. Missing ancestors, conflicting identities,
incomplete imports, omissions and prior human reversals prevent inference.
A proven replay becomes a reversible ledger revision. Cached scans and
rebuilds use the same exclusion. Raw source logs stay intact.

The local correction does not change an existing Hosted approval. Operators
must review both images and the exact request and token delta before making
a separate, audited amendment. Never compensate by enrolling a second device.
