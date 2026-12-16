# Data Sources

whereToken reads usage that coding agents already store. Adapters discover those
files (and, for Cursor and Trae, that product’s own usage API), parse them, and
emit normalized events. This document is the adapter contract. Sample numbers
from a development machine live in [`data-sources/fixtures.md`](data-sources/fixtures.md).

## Overview

```text
Home (os.UserHomeDir / XDG / Application Support / %APPDATA%)
        ↓
   Adapter.Discover
        ↓
   Adapter.Parse   →  UsageEvent + TurnEvent
        ↓
   durable ledger (confirmed facts; not provider_api rows)
        ↓
   metric.Aggregate (merge by Source+RequestID, max per field)
```

### Fast terminal reports versus full acquisition

On macOS **when Profile auto-refresh is enabled**, a bare usage report
(including a single-day positional query) reads the **latest normalized per-file local index checkpoints** and
retained, explicitly bound Cursor history. The checkpoints are not a globally
atomic whole-scan snapshot and may lag or update incrementally. It
does **not** walk every Codex session or read Cursor's multi-GB SQLite source
on each terminal invocation. Reports label their data as *cached, not live*.

- Normalized usage/turn cache: `~/.cache/wheretoken/index.v1.db`.
- Durable confirmed facts and account-observation history:
  `~/Library/Application Support/whereToken/ledger.v1.db`.
- Raw Cursor source when a **fresh scan** is due:
  `~/Library/Application Support/Cursor/User/globalStorage/state.vscdb`;
  indexed `bubbleId:*` / `composerData:*` reads, not the entire KV table.
- Raw Codex sources: `~/.codex/sessions` and related rollout records;
  the incremental index avoids re-reading unchanged content.

The explicit `wheretoken scan` command and the scheduled Profile refresh
still perform real acquisition. The cached report **does not claim** that a
provider's remote bill was freshly fetched. If the cache is absent or corrupt,
the report falls back to the original scan; no unavailable tokens are set to
zero. Neither the ledger nor the underlying agent data is deleted.

The scan index (`index.v1.db`) is a cache of offsets and parsed blobs.
`wheretoken rebuild` deletes that cache. Confirmed facts live in the ledger
described in [`token-accounting.md`](token-accounting.md). Importing the cache
into the ledger takes a SQLite `VACUUM INTO` snapshot first. A blob that
cannot be decoded is counted as a gap and is not replaced with a zero.

Rules that apply to every adapter:

- Read-only. Extra homes: `WHERETOKEN_EXTRA_ROOTS`.
- Skip `auth.json`, `credentials/`, Keychain, Cookies, and tables whose columns are access tokens.
- Do not write prompt text into whereToken’s own files.
- Tool (coding agent) and vendor (model provider) are different axes. Claude Code serving `MiniMax-M3` is tool=Claude Code, vendor=MiniMax.
- Missing usage is `absent` / `degraded`, never a silent zero.
- Token field meanings: [`token-accounting.md`](token-accounting.md).

---

## Claude Code

### Location

`~/.claude/projects/<workspace-slug>/*.jsonl` (and `~/.config/claude/projects` as a fallback). Includes `*/subagents/*.jsonl`.

Do not read `settings.json` (may contain `ANTHROPIC_AUTH_TOKEN`),
`stats-cache.json`, or `~/.claude/feedback-bundles/` (full transcripts).

### Parser

`internal/adapter/claude`. Walks `*.jsonl`. `type=assistant` rows with `message.usage` become usage events. `type=user` content that is not a `tool_result` becomes a user turn.

Request id is `requestId`, else `message.id`. Per-line `uuid` is ignored.

Malformed JSON lines are skipped; later lines still parse.

### Token mapping

| whereToken | Claude field | Kind |
| ---------- | ------------ | ---- |
| Miss | `input_tokens` | raw |
| Cache Read | `cache_read_input_tokens` | raw |
| Cache Create | `cache_creation_input_tokens` | raw |
| Output | `output_tokens` | raw |

Duplicate `requestId` / `message.id` rows keep the **max of each field**. Quality is `degraded` because stream placeholders are common. Derivation is `deduplicated`.

### Quality

`degraded`. Cache columns are usually trustworthy; miss/output often stay at 0/1 until a later row.

### Limitations

A request that only ever wrote placeholders under-counts. Incremental scan reads appended JSONL bytes; `wheretoken rebuild` if a file was rewritten in place mid-line.

---

## Kimi Code

### Location

`~/.kimi-code/` and `~/.kimi/` (same inode is one root), or `KIMI_CODE_HOME`.
Usage is `sessions/<workDirKey>/<sessionId>/agents/*/wire.jsonl`.

Skip `telemetry/`, `credentials/`, `config.toml`, `state.json`.
`usageScope=session` rows are cumulative and are not summed. `/coding/v1/usages`
is a quota API (needs a key) and is not used.

### Parser

`type=usage.record` → usage. `type=turn.prompt` with `origin.kind=user` → user turn.

### Token mapping

| whereToken | Kimi field | Kind |
| ---------- | ---------- | ---- |
| Miss | `usage.inputOther` | raw |
| Cache Read | `usage.inputCacheRead` | raw |
| Cache Create | `usage.inputCacheCreation` | raw |
| Output | `usage.output` | raw |

Quality `authoritative`. Derivation `raw`. Timestamp is `time` (unix ms).

### Limitations

Only `wire.jsonl`. Same-millisecond records stay distinct requests.

---

## Grok Bot

Grok Bot can appear in measured Cursor account usage. Preserve the original model identifier and an explicit Bot product label where supplied. These rows belong to the Cursor account total. Never add a second synthetic Bot total. No separate local Bot usage adapter is inferred from a desktop profile. Grok CLI is a separate source.

## Grok CLI

### Location

`~/.grok/sessions/<url-encoded workspace>/<sessionId>/updates.jsonl`.

Do not read `auth.json`, `chat_history.jsonl`, `events.jsonl`, `summary.json`, `terminal/`, compaction trees. Never map `costUsdTicks`.

### Parser

For resumed subagents, only the parent, child and predecessor identifiers from sibling `subagents/*/meta.json` files establish lineage. Correction requires a matching prompt ID, timestamp, model and complete measurement in an ancestor. Matching numbers across unrelated sessions are insufficient. Corrections are versioned and applied to cached reports as well as subsequent scans.

`sessionUpdate=turn_completed` with `usage` and `prompt_id`. `modelUsage` with more than one model splits as `prompt_id:model`. `user_message_chunk` that is not a `<system-reminder>` is a user turn.

### Token mapping

| whereToken | Grok field | Kind |
| ---------- | ---------- | ---- |
| Miss | `inputTokens - cachedReadTokens - cacheCreationTokens` (min 0) | derived |
| Cache Read | `cachedReadTokens` | raw |
| Cache Create | `cacheCreationTokens` | raw |
| Output | `outputTokens` | raw |
| Reasoning | `reasoningTokens` | raw (not in Total) |

Quality `authoritative`. Derivation `derived`. Time prefers `_meta.agentTimestampMs`.

---

## MiniMax Agent

### Location

`~/.minimax/v2/sqlite/runtime-state.sqlite`.

Do not read `local-runtime.auth.json`, `sqlite.db` (agent process table),
`context-snapshots/`, `context-replacements/`, Application Support cookies,
or message bodies. Never map `cost_usd`.

### Parser

`internal/adapter/minimax`. Open SQLite read-only. Usage is
`local_runtime_token_usage`. Each row is one model request. Same `turn_id`
stays distinct (an agent turn can contain many requests). Request id is the
table `id`, not a per-line uuid.

User turns: `local_runtime_message_rows` where `role=user`. Workspace comes
from `local_runtime_sessions.record_json.workspaceDir` only.

The file is replay-cached by size/mtime/inode, not byte-offset.

### Token mapping

| whereToken | MiniMax field | Kind |
| ---------- | ------------- | ---- |
| Miss | `input_tokens` | raw |
| Cache Read | `cache_read_tokens` | raw |
| Cache Create | `cache_write_tokens` | raw |
| Output | `output_tokens` | raw |
| Reasoning | `reasoning_tokens` | raw (not in Total) |

Quality `authoritative`. Derivation `raw`. Timestamp is `ts` (unix ms).

Vendor comes from `model` via `vendor.Lookup` (MiniMax / DeepSeek / …), not
from the tool id.

### Limitations

No `token_usage` table (older install) is empty, not an error. Cache-read
values are per-request hits; summing them is the billed-equivalent cache
read, not a single context window.

---

## OpenClaw

### Location

`~/.openclaw/agents/<agent>/sessions/<session>.jsonl` plus the same
transcript after `/reset` or delete (`*.jsonl.reset.<ts>`,
`*.jsonl.deleted.<ts>`). Relocated homes: `OPENCLAW_STATE_DIR` /
`OPENCLAW_HOME`. Compressed delete archives (`*.jsonl.deleted.*.zst`)
are skipped, not parsed as JSONL. The live runtime after 2026.7.2 is
`~/.openclaw/agents/<agent>/agent/openclaw-agent.sqlite` plus
`state/openclaw.sqlite`. Those files mix session JSON with auth and
transcripts; whereToken does **not** open them.

Do not read `skills-prompts/`, `credentials/`, `identity/`,
`openclaw.json`, workspace trees, or the per-agent `agent/` directory.
Never map `usage.cost`. `*.trajectory.jsonl` holds prompts; it is used
only when that session has no transcript, and then only `data.usage`
numbers.

### Parser

`internal/adapter/openclaw`. Walks session JSONL (active and
`.reset` / `.deleted` archives). `type=message` with `role=assistant` and
`message.usage` becomes a usage event. `role=user` is a user turn.
`toolResult` rows are skipped even if they carry usage. `type=session`
supplies `cwd` and session id. Trajectory `type=model.completed` is a
fallback for sessions that have no transcript.

Request id is `message.responseId`. Per-line `id` is ignored.

Malformed JSON lines are skipped; later lines still parse.

### Token mapping

| whereToken | OpenClaw field | Kind |
| ---------- | -------------- | ---- |
| Miss | `message.usage.input` | raw |
| Cache Read | `message.usage.cacheRead` | raw |
| Cache Create | `message.usage.cacheWrite` | raw |
| Output | `message.usage.output` | raw |

Quality `authoritative`. Derivation `raw`. Timestamp is `message.timestamp`
(RFC3339).

Vendor comes from `message.model` / `message.provider` via `vendor.Lookup`.

### Limitations

A `/reset` or delete that only renames the JSONL must not drop historical
tokens: the archive name is still a transcript. Trajectory files also hold
`finalPromptText` / `messagesSnapshot`; those strings are never copied onto
events. Sibling trajectory + JSONL is not added together.

---

## Qoder

Read only `~/.qoder/projects/<project>/*.jsonl` and `<project>/<session>/subagents/*.jsonl`. Assistant records must have a timestamp, session ID and a usage request ID. Deduplicate by the latter. Billable releases may publish positive Credits and all-zero token placeholders. Show those as requests and local Credits with unavailable tokens. Do not convert the credit balance or context ratio to tokens. Ignore prompt content and request anchors. The local source check remains unknown for credit-only records. The public source status array omits Qoder for compatibility with earlier hosted validators. Aggregate requests and measured token breakdowns are preserved.

## OpenCode

### Location

Use `OPENCODE_DB` when explicitly set, resolving relative names inside the tool's data folder. Otherwise check `~/.local/share/opencode/opencode.db` and the stable, beta, dev, nightly, preview and canary channel variants (XDG data). Read committed WAL transactions and reparse while a WAL is active. An isolated whereToken home ignores the environment override. `~/.opencode` and `~/.config/opencode` are not ledgers.

Open SQLite read-only. Do not read `account` / `control_account` / `credential`.

### Parser

`message.data` JSON. Prefer message-level tokens (do not also sum `part.data` `step-finish`).

### Token mapping

| whereToken | OpenCode field | Kind |
| ---------- | -------------- | ---- |
| Miss | `tokens.input` | raw |
| Cache Read | `tokens.cache.read` | raw |
| Cache Create | `tokens.cache.write` | raw |
| Output | `tokens.output + tokens.reasoning` | derived |
| Reasoning | `tokens.reasoning` | raw (also in Output) |

Quality `authoritative`. Derivation `derived`. Rows without `time.created` stay undated.

The file is replay-cached by size/mtime/inode, not byte-offset.

---

## Codex

### Location

`${CODEX_HOME:-~/.codex}/sessions/YYYY/MM/DD/rollout-*.jsonl` and `archived_sessions/`.

Do not read `auth.json` or `logs_2.sqlite`.

### Parser

Stream line by line. Usage is `type=event_msg` / `payload.type=token_count`. Prefer advancing `info.total_token_usage`; otherwise `last_token_usage` with de-duplication. Model comes from the latest `turn_context`. User turns: `response_item` message with `role=user`.

Because totals are cumulative, Codex uses `index.LoadOrReplay` (no mid-file resume). A rollout this machine already parsed, which Codex later deletes, is replayed from that cache. `wheretoken rebuild` forgets it.

### Token mapping

| whereToken | Codex field | Kind |
| ---------- | ----------- | ---- |
| Miss | Δ `input_tokens` − Δ `cached_input_tokens` (min 0) | derived |
| Cache Read | Δ `cached_input_tokens` | derived |
| Cache Create | (none) | — |
| Output | Δ `output_tokens` + Δ `reasoning_output_tokens` | derived |
| Reasoning | Δ `reasoning_output_tokens` | derived (also in Output) |

Quality `authoritative`. Derivation `derived`.

---

## Cursor

### Location

`~/Library/Application Support/Cursor/User/globalStorage/state.vscdb` (Linux `~/.config/Cursor/…`, Windows `%APPDATA%\Cursor\…`). `~/.cursor` is a discover fallback only.

Login, when the stored value is already a JWT: `ItemTable` `cursorAuth/accessToken` (then `storage.json`). A 401 may refresh in memory only when `cursorAuth/refreshToken` is a different JWT whose payload `type` is `refresh_token`, the credential this client sends as `grant_type=refresh_token`. A session JWT (`type` `session`), a JWT with no type, the same JWT, or an unreadable payload is not posted to `/oauth/token`. The payload check is local and does not verify the signature. Never print the token. Hosts: `api2.cursor.sh` / `cursor.com`.

A value that starts with `cursor-safe-storage:` is not a bearer. The default scan does not read it and does not send it. `wheretoken cursor connect` records a choice to allow foreground collection. See [Cursor recovery](reliability.md#cursor-recovery). macOS then copies the Cursor Safe Storage password with `SecItemCopyMatching` inside this process. The dialog names wheretoken. An OS grant is scoped to the executable identity. A restart, upgrade or changed signature can affect access. The scheduled collector leaves sealed sessions unopened and records `AUTH_REQUIRED` for a connected session. Windows can unwrap Cursor's `Local State` key with `CryptUnprotectData` for the current user. That sealed unwrap is experimental: a real Windows DPAPI login has not been accepted, so it is not full support. Linux does not call the desktop secret service; a sealed session stays unavailable there. `cursor disconnect` deletes the choice file and later scans stop reading the session. That delete does not remove an allow the operating system already stored for this binary. On macOS the remaining allow is removed in Keychain Access, on the Cursor Safe Storage item. The password and the JWT are not written to the ledger, the profile, or a log.

### Parser

Local bubbles: `type=2` (not thinking capability 30) → requests; `type=1` non-subagent → user turns. A bubble with no `tokenCount` still counts as a request. Its token total is unavailable, not `0`. An explicit `tokenCount` of zero stays zero on the event and stays degraded.

Token columns, for a readable JWT or a session opened by `cursor connect`: `POST` Cursor `DashboardService/GetFilteredUsageEvents`. The lookback is about 53 weeks, split into UTC calendar months. The first scan can request every month. A later scan requests a month not yet stored as a finished filtered window and always re-reads the open UTC month. The legacy adapter keeps re-reading the previous month; for an explicitly linked verified snapshot, the preceding month can be reused after the first two UTC calendar days if its API window is complete. A verified historical snapshot does not itself mark any intervening month as a finished API window; for a linked account, its last verified day only narrows comparisons against fully audited newer months. A retained snapshot's first and last day does not count as that kind of window. The open day runs through the scan time, so that UTC date is not a closed day. Each successful window stores a desensitized audit: coverage, the API's declared event count, raw page rows, the deduped count, the number of days, and the four token components. The window that ends on the current UTC day is marked open. A window with no audit is missing; its absence is not stored as zero. The 2025 live pull did not keep these per-window counts, so those audits stay missing. Pages are 1000 rows. A window that fills every page is split in half instead of being published short. When the API has totals, local `tokenCount` is ignored so the two are not added together. `--offline` skips the API **and the operating-system Keychain unseal entirely**, even with an explicit prior connect choice. A sealed session is still reported unavailable while offline, but explicitly account-bound verified history is retained and shown separately from local request/turn counts.

Starting in late 2026, the legacy personal filtered endpoint may return HTTP 200 `{}` instead of usage records. The adapter then uses the *private, undocumented* `GET https://cursor.com/api/dashboard/v2/query-billing-items` for the authenticated individual account, sending the sealed-session JWT only in the same-user dashboard cookie. It pages with `pagination.nextCursor` (not the legacy numbered pages), maps `usage.prompt-text-tokens`, `cached-prompt-text-tokens`, `cache-write-text-tokens`, and `completion-text-tokens`, and checks each item's `totalTokens` when present. This newer endpoint does not declare a complete total row count: window audit `declared=-1` means **not provided**, not zero. Each cursor page must be structurally valid and the cursor chain must end before the window can replace historical days. An `availability`-only response is unknown coverage, never zero. Existing verified snapshot days, including the original 166-day Cursor history, remain protected: V2 query dates cover a whole UTC calendar month while rows before the snapshot's last verified day are not added again. For a closed 31-day month, the observed working API request ends at `23:59:59Z`; fractional-second behavior at that boundary remains unverified. A failed partial window is never published as a complete measurement. Cursor may change or discontinue this private endpoint without warning. **As of v0.7.11, live account collection is not guaranteed:** a real logged-in personal account returned `availability: missing_team_id`, and a separately authenticated team-discovery request returned no teams. The adapter does not use `teamId=0` as a guess (that request produced HTTP 400), and only accepts one uniquely resolved positive membership ID; zero or multiple teams remain unavailable. `ENDPOINT_UNAVAILABLE` indicates missing fresh coverage even when previous verified days remain visible. This release restores truthful historical reporting, **not** continuous Cursor account synchronization.

Filtered pagination is atomic per window. The response must include `totalUsageEventsCount`, and the raw row count must equal it. A short page, a missing total, a page that disagrees, a 429, or a schema change discards that window. Earlier finished months are kept. Foreground compatibility scans request aggregate usage only when every filtered window returns HTTP 404. Scheduled collection accepts audited dated windows. An empty aggregated body is not a measured zero. A complete filtered response with total `0` is a measured zero. A 429 with `Retry-After` of at most two seconds is retried once. A longer `Retry-After` does not sleep in the process. That window is not written, its previous verified days stay, and the next scan requests it again. The same request id is not added twice when two windows return it.

### What a normal install can read

| Situation | Account tokens | Local requests / turns | Extra setup |
| --------- | -------------- | ---------------------- | ----------- |
| macOS Cursor 3.x with encryption-at-rest (`cursor-safe-storage:` in `state.vscdb`) | Foreground `wheretoken cursor connect` with system approval | Yes | Do not edit an ACL. Unsigned upgrades can ask again |
| Windows, ciphertext in the same ItemTable key | Experimental after `wheretoken cursor connect`. `CryptUnprotectData` is implemented and has not been accepted on a real Windows login | Not full support | No extra certificate |
| Linux, ciphertext in the same ItemTable key | Unavailable | Yes | Connect records the choice and does not call a desktop secret helper |
| Any OS, older Cursor, plaintext JWT already in ItemTable or `storage.json` | Yes, private DashboardService, about 53 weeks in UTC months | Yes | None. The API is not a public personal-usage contract and can change |
| No session row | Unavailable (not signed in) | Yes, when bubbles exist | None |
| User-exported dashboard CSV | Not imported | — | Not a zero-config source. The columns are not a verified stable contract |
| `api.cursor.com` Admin / Analytics, or a `crsr_` key | Not used for personal usage | — | Team or admin credentials. Not the default install |

DashboardService and the cursor.com dashboard cookie APIs are private. A personal API key cannot read this usage. whereToken does not ship a helper, a private certificate, or a trust entry for a system secret tool. Cookie sessions are not uploaded.

### Token mapping

| whereToken | Source | Kind |
| ---------- | ------ | ---- |
| Miss / Cache / Output | API `inputTokens` / `cacheReadTokens` / `cacheWriteTokens` / `outputTokens` | provider_api |
| Requests / turns | local bubbles | raw |
| Local `tokenCount` | used only if the API has no token totals | raw |

Quality `authoritative` when a complete API response has numbers, including a proven empty list; `degraded` when only local `tokenCount` exists; `absent` when only an empty `~/.cursor` is found. A degraded source whose token total is 0 is shown as unavailable, not `0.00 M`. Request counts stay.

Local requests and turns are activity counts. They become an account token total only when a complete account observation exists. Scan index mode `full` means that file was reread. A retained row keeps the earlier observation on its own window and stays separate from local `tokenCount`. A missing `tokenCount` stays unavailable. An explicit local zero stays zero and degraded.

### Limitations

The API window is about 53 weeks, fetched by UTC month. Request and turn counts are local sessions on this machine. The account API, when it is readable, is one account and must not be added across devices. A different JWT subject does not merge into an observation already bound on this install. An observation stored before this install recorded an account subject is not claimed, overwritten, or merged when the first account connects. A normal scan stops before the account API and leaves that history unchanged. `wheretoken cursor connect`, in a terminal, shows the historical token total, date range, recorded day count, and the current account's non-sensitive id. It says when the saved snapshot is not enough to prove the association. Only the answer `yes` binds that account in one transaction and records the audit source, time, and historical baseline. The same command then continues the filtered collection. A finished window still replaces only its own dates. The answer `no` leaves the old history independent, and later observations for that account are stored apart from it and are not added to it. Repeating the same answer does not rewrite the baseline. A different account cannot take the history or those separated observations. An install with no Cursor observation still records the first subject. A subject that was already recorded still accepts the same account and rejects a different one. A later successful scan of an append-only local log must not drop tokens. A failed or still-sealed account fetch does not delete a retained observation, does not add that observation on top of local `tokenCount`, and does not present the retained row as a fresh measurement. Finished months replace only those days. A retained snapshot does not mark the months between its first and last day as finished. A verified day before a later, shorter lookback stays. A day with no stored components is left unknown and is not written as zero. One failed month does not mark the whole lookback complete. Earlier days stay on the observation chain. Encrypted storage is decrypted only after `cursor connect`.

---

## Trae

### Location

`~/Library/Application Support/{Trae,Trae CN,Trae-CN,TRAE SOLO,TRAE SOLO CN}/User/globalStorage/state.vscdb` (Linux `~/.config/Trae*`, Windows `%APPDATA%\Trae*`). JWT file `~/.trae-cn/trae-jwt-token` or `~/.trae/trae-jwt-token` when Trae writes it. Otherwise `storage.json` key `iCubeAuthInfo://icube.cloudide`: plaintext JSON, a raw JWT, or Trae's `tc` AES blob (same format Trae uses to restore login). The blob is decrypted only to take `token` and region; it is never printed.

Do not read Cookies, Keychain, `ModularData/ai-agent/database.db` (SQLCipher), skill trees, or prompt bodies.

### Parser

Session ids from memento keys only. Usage: `POST {host}/api/v1/commercial/get_session_usage` with `Cloud-IDE-JWT` and `X-User-Region` when known. CN host `trae-api-cn.mchost.guru`; international `coresg-normal.trae.ai`. Trae itself also calls this API and can get `empty_result` on credit accounts — that is empty usage, not a missing login.

### Token mapping

| whereToken | Trae field | Kind |
| ---------- | ---------- | ---- |
| Miss | `input_token - cache_read_token` (min 0) | derived |
| Cache Read | `cache_read_token` | raw |
| Cache Create | `cache_write_token` | raw |
| Output | `output_token` | raw |

Vendor comes from `model_name` via `vendor.Lookup` (DeepSeek / Doubao / …), not “trae”.

Quality `authoritative` when the API returns tokens; `degraded` when sessions exist but login is missing or still encrypted after decrypt.

`usage_time` on the API row is used as the event timestamp when present. Zero `usage_time` still has no date and is dropped by `--today` / `--since` / `--from` / `--to`.

### Limitations

Needs the user **signed in**. whereToken does not accept a pasted JWT.
Consumer Trae CN credit/free accounts often return `empty_result` from
the same session-usage API Trae itself calls. That is **unavailable**,
not measured zero. SQLCipher `ModularData/ai-agent/database.db` is not
read.

---

## Gemini CLI

### Location

`~/.gemini/tmp/<project>/chats/session-*.jsonl` (legacy `session-*.json`).
Windows: `%USERPROFILE%\.gemini\tmp\…`.

Do not read `oauth_creds.json`, `settings.json`, `google_accounts.json`,
or message `content`.

### Parser

`internal/adapter/gemini`. `type=gemini` rows with `tokens` become usage.
`type=user` is a user turn. Malformed lines are skipped.

### Token mapping

| whereToken | Gemini field | Kind |
| ---------- | ------------ | ---- |
| Miss | `tokens.input - tokens.cached` (min 0) | derived |
| Cache Read | `tokens.cached` | raw |
| Output | `tokens.output + tokens.thoughts` | derived (thinking billed as output) |
| Reasoning | `tokens.thoughts` | raw (also in Output; not added again) |

Quality `authoritative`. Official schema: `TokensSummary` in gemini-cli
`chatRecordingTypes.ts`.

---

## Qwen Code

### Location

`~/.qwen/usage/token-usage-*.jsonl` (Qwen Code `tokenUsageService`).

Do not read `settings.json`, `oauth_creds.json`, or chat transcripts under
`tmp/*/chats/` (those hold prompts). The usage ledger has no prompt fields.

### Token mapping

| whereToken | Qwen field | Kind |
| ---------- | ---------- | ---- |
| Miss | `inputTokens - cachedTokens` (min 0) | derived |
| Cache Read | `cachedTokens` | raw |
| Output | `outputTokens` | raw |
| Reasoning | `thoughtsTokens` | raw (not in Total) |

Quality `authoritative`. Incremental JSONL.

---

## Cline

### Location

VS Code-family `User/globalStorage/saoudrizwan.claude-dev/tasks/<id>/ui_messages.json`
(Code, VSCodium, Cursor, Windsurf, Insiders). Linux `~/.config/<product>/…`,
Windows `%APPDATA%\<product>\…`.

Do not read `settings/`, API keys, or conversation bodies except the
`api_req_started` / `deleted_api_reqs` / `subagent_usage` metrics JSON
that Cline itself sums in `getApiMetrics`.

### Token mapping

| whereToken | Cline field | Kind |
| ---------- | ----------- | ---- |
| Miss | `tokensIn` (uncached input) | raw |
| Cache Read | `cacheReads` | raw |
| Cache Create | `cacheWrites` | raw |
| Output | `tokensOut` | raw |

`cost` in those blobs is ignored. Quality `authoritative`.

---

## Roo Code

### Location

VS Code-family `User/globalStorage/RooVeterinaryInc.roo-cline/tasks/<id>/ui_messages.json`
(and `RooVeterinaryInc.roo-code-nightly`). Same product roots as Cline.

Do not read `settings/` or conversation bodies. Official
`consolidateTokenUsage` only sums `say=api_req_started` (not Cline's
`deleted_api_reqs` / `subagent_usage`).

### Token mapping

| whereToken | Roo field | Kind |
| ---------- | --------- | ---- |
| Miss | `tokensIn` | raw |
| Cache Read | `cacheReads` | raw |
| Cache Create | `cacheWrites` | raw |
| Output | `tokensOut` | raw |

`cost` ignored. Quality `authoritative`.

---

## Kilo Code (legacy VS Code)

### Location

VS Code-family `User/globalStorage/kilocode.kilo-code/tasks/<id>/ui_messages.json`
(also `kilocode.Kilo-Code`). Same product roots as Cline.

Do not read `settings/`, `api_conversation_history.json`, or conversation
bodies. Official leftover `consolidateTokenUsage` only sums
`say=api_req_started`.

The rebuilt **Kilo CLI 1.x** ledger is `~/.local/share/kilo/kilo.db`
(`KILO_DB` override). Same `message.data.tokens` shape as OpenCode.
Keep Kilo and OpenCode database paths separate.
Skip `auth.json` and credential tables.

### Token mapping

| whereToken | Kilo field | Kind |
| ---------- | ---------- | ---- |
| Miss | `tokensIn` | raw |
| Cache Read | `cacheReads` | raw |
| Cache Create | `cacheWrites` | raw |
| Output | `tokensOut` | raw |

`cost` ignored. Quality `authoritative`.

---

## ZCode (Z.ai ADE)

### Location

`~/.zcode/cli/db/db.sqlite` (`ZCODE_DB` override), table `model_usage` — one
row per request. Workspace labels join the `session` table. Sign-in state and
settings are never read.

Legacy `~/.zcode/projects/*.jsonl` transcripts are not read: lines without a
usage block would need token estimates, and whereToken does not estimate.

### Token mapping

| whereToken | ZCode field | Kind |
| ---------- | ----------- | ---- |
| Miss | `input_tokens − cache_read − cache_creation` | derived |
| Cache Read | `cache_read_input_tokens` | raw |
| Cache Create | `cache_creation_input_tokens` | raw |
| Output | `output_tokens − reasoning_tokens` | derived |
| Reasoning | `reasoning_tokens` | raw |

ZCode's `input_tokens` absorbs both cache buckets and `output_tokens` absorbs
reasoning. Newer stores carry `computed_total_tokens`: when it equals
`input + output` the row is inclusive and the overlap comes out; when it
equals the fully additive sum the row passes through. Older stores without
that column are always inclusive. Quality `authoritative`.

---

## Incremental index

JSONL adapters (Claude, Kimi, Grok, OpenClaw) cache normalized events by path / size / mtime / inode / offset. Appends parse only the new tail. Truncation or a new inode is a full rescan of that file.

Codex, OpenCode, and MiniMax Agent replay an unchanged file and fully reparse on any change.

`wheretoken rebuild` deletes `~/.cache/wheretoken/index.v1.db` (or `WHERETOKEN_INDEX`). The next scan reads agents again. The index is not a second ledger, except that a deleted Codex rollout stays replayable until that rebuild.

---

## Network

Most adapters never leave the machine. Cursor and Trae, when not `--offline` and a local login exists, call **that product’s** usage API. Community Rank is a separate, optional anonymous-aggregate layer (`docs/community.md`); it is not a dump of this ledger.
