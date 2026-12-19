# One request, one day

## Product decision

A local report should let a developer answer three questions without sharing a transcript. Which day owns a streamed request? How many tokens came from local records, account observations or retained history? How much usage has a public price? Keep a compact default report and offer the same breakdown in text and machine-readable form.

The comparison below covers documented features. It is not a head-to-head performance test or a claim about features missing from another product.

| Reference | Useful baseline | Decision for whereToken |
| --- | --- | --- |
| [ccusage](https://ccusage.com/guide/) | Multi-source local CLI, time and session views, machine-readable results | Keep fast date selection. Reconcile the entire request before selecting a period. Expose exact components for the selected scope. |
| [Tokscale](https://github.com/junhoyeo/tokscale) | Account-specific caches, retained artifacts and separate regenerable caches | Separate confirmation from file discovery. Never infer account ownership just from a local cache or infer daily components from a chart. |
| [CodexBar](https://github.com/steipete/CodexBar) | Provider-specific meters and reset information | Give the reader source and time context. Preserve explicit foreground consent. Quota, API-equivalent cost and observed token counts are different measures. |

## Alternatives

| Option | Accuracy across surfaces | Migration and operating cost | Decision |
| --- | --- | --- | --- |
| Patch each view separately | Another caller can still filter stream rows first | Low first cost, repeated validation at every new consumer | Reserve for isolated presentation bugs |
| Rebuild a single server-side warehouse | Requires online access and extra sensitive mappings to recompute historical views | New service, historical reimport, account migration | Reject for a local-first CLI |
| Shared in-process request set, separate durable facts and account observations | Common identity, date and counting rules. Format-specific allowlists stay local to each consumer | Existing Go and SQLite, compatible wrappers and opt-in JSON | Adopt |

## Delivery plan and gates

1. Compare the previous audit fixtures against main. Retain corrections for inherited Codex counters, tiered pricing, Qoder, foreground Cursor recovery and read-only dated diagnostics. Treat the dirty checkout as user work.
2. Fail closed on ambiguous commands, conflicting storage paths, unattended account operations and unverifiable publication plans. Use fake transports, disposable Git repositories and temporary storage. Confirm that failure leaves pre-existing files untouched.
3. Reconcile complete inputs into metric.Requests, then select periods. Implement current/previous periods with a shared clock and location. Fold charges and drill rows together. Keep calendar dates distinct from timestamp durations. Test permutations, duplicates, missing identifiers, DST and the four-component sum.
4. Stabilize incremental reads. Split complete and interrupted parsing, test WAL visibility, file movement, account provenance and stale observations. Rebuild only disposable state while holding the scan lock.
5. Ship an optional explanation with exact per-origin amounts. Test the same fixture in text and JSON. Preserve existing schema numbers and privacy boundaries. No private identifier, raw error or prompt belongs in an explanation.
6. Keep publication decisions separate from visible rankings. Bind approval to the checked plan and make simultaneous writers compare the persisted version. Exercise rollback and retry with isolated integrations.
7. Run Go tests, targeted race tests, vet, browser tests, CLI fixtures and the frontend compiler. Compare timed synthetic runs against the same base and toolchain. Keep measured outcomes separate from optional platform gates.

## Extension and migration rules

Adapters own source semantics, including cumulative-to-delta conversion and stable request keys. A counter without a stable request identity remains independent. The shared metric layer owns max-per-component reconciliation and calendar assignment. Turns retain their original dates. A new view may group, price or redact a subset of canonical rows. It must not reimplement identity resolution. Add a fixture to the cross-surface test whenever an adapter introduces a new interpretation.

Preserve local keys across upgrades. Never turn a parser fix into a silent historical subtraction. A lower stored figure requires the existing versioned correction mechanism with evidence and a revert path. Keep unproven ambiguities visible for investigation. Retained account usage needs an account scope even when today's API fails. Unknown account ownership must not become a new device-local copy. A future replacement protocol requires explicit covered ranges and compatible peers before any old key can be retired.

Deploy the CLI, hosted service and installer independently. A previous binary remains a rollback option only for storage formats it can read. Keep pre-change backups and test recovery on copies before deploying a schema change. No automatic history rewrite, production rollout, remote publication or change to the user's scheduler is part of this development pass.

## Reading a receipt

Run `wheretoken --offline --since 7d --explain` or add `--json` to inspect the same numbers in schema 1. The default output format remains compact. This flag selects a view. Use `--offline` to also disable network activity.

For the synthetic stream in `TestExplainFilteredAccounting`, a repeated local record contributes 24 tokens once, a previously confirmed account row contributes 20, and the separate reasoning field contributes no additional tokens. The explanation reads as follows.

```text
未命中输入 + 缓存读取 + 缓存写入 + 输出（推理不重复计入）
31 + 3 + 2 + 8 = 44
  Claude Code · 本机账本  24
  Cursor · 保留历史  20
缺少完整单价的 44 Token 已计入用量，未计入估价。
```

Both sums equal the report total. Contributions partition positive tokens by tool and origin. An account observation can be a provider export and does not imply a network request during this report. A retained observation reflects confirmed history with potentially incomplete current coverage. A token-only observation can increase the total without adding a request or a user turn. Published projections, community uploads and hosted sync do not include this explanation.

Consumers must check `tokens_known` and `coverage` first. An empty machine, an unreadable source with no usable measurements or an unavailable account has no trustworthy zero. A readable ledger with a quiet window can have a measured zero. For backwards compatibility, the integer placeholder stays 0 for unavailable totals. The opt-in object is omitted for unavailable or saturated totals. The [CLI schema](cli-json.schema.json) and the end-to-end fixture check both shapes.

## Operational boundaries

- Only an identified disposable index can be rebuilt. A first-run rebuild backs up the old index and imports recoverable stable facts into the ledger before removal. An error leaves the index in place. Inspect a blocked path or unexpected SQLite sidecar on a copy before considering recovery.
- Adapters share a process-wide SQLite binding. Reject concurrent scan owners before binding a second store. The existing cross-process lock covers invalidation and live reading. A later move to per-adapter store injection would allow concurrent independent homes without changing the ledger model.
- Profile approval includes the checked target, revision and planned changes. An old approval cannot authorize a different plan. Historical tool membership is checked before display truncation. A public chart cannot supply missing daily components.
- The hosted write transaction checks the existing revision. A replay with the same key and contents is safe. A different payload at the same revision is a conflict. A client still using second-based revisions can retry with a later timestamp. A model-key replacement protocol and removal of old keys require a separate data migration.
- Pairing uses verified single-key writes and publishes the device token last. Failures attempt to restore the earlier pairing. The underlying store has no cross-process transaction. An account change observed during a scan stops upload.
- For tracked code and generated assets, roll back the code and its corresponding bundle together. Keep the durable ledger and backups in place. The binary, hosted service, static pages and installer are separate release surfaces.

## Measured baseline

`BenchmarkWeeklyReport` in [the report tests](../internal/report/benchmark_test.go) builds a seven-day report from 4,000 synthetic requests in 1,000 sessions across 10 workspaces. It checks the same 796,000 tokens, 4,000 requests and single model on both versions. The report only needs raw model totals. It can omit the per-session and per-workspace tables used in the local dashboard.

| Median of three runs on Apple M4, Go 1.26.12, one Go CPU | Base effbcbe | This change |
| --- | ---: | ---: |
| Bytes allocated per report | 22,070,252 | 2,563,047 |
| Allocations per report | 128,210 | 36,873 |

To reproduce, copy only the benchmark test into a disposable checkout of the base revision and run the same command in both trees.

```sh
go test ./internal/report -run '^$' -bench '^BenchmarkWeeklyReport$' -cpu 1 -benchtime=8x -benchmem -count=3
```

These counts measure allocated bytes and objects inside report construction. They exclude file discovery, ledger IO, rendering and the network. Host contention made elapsed timings noisy. This comparison does not measure other products.

## Deliberate limits

A Codex log can mix cumulative totals and stand-alone last-call counters. The sequence 100 cumulative, 20 last-call, 120 cumulative still yields 140 in a synthetic trace without a shared request identity. Inferring overlap from equal amounts alone can delete genuine calls and shift persisted keys. Preserve evidence until the format supplies a stable linkage and a versioned correction can be tested on a copy.

Account-global and local keys sent to an older hosted service can coexist. This change prevents new retained Cursor observations from becoming device-local copies. It does not delete old rows. Removing a stale account or model mapping needs an explicit set of covered keys, a peer capability check, a reversible migration and a before/after comparison by day and component.

## Upgrade checks and recovery

* [Mixed Codex counters](token-accounting.md#mixed-codex-counters-parser-version-4) describes the local evidence, the versioned correction, and its limits. Use `wheretoken corrections` to inspect the before and after amounts. The command does not scan, contact a service or reveal a session ID. An explicit undo can reintroduce an overcount. Unresolved observations block batch sync, automatic publication and community uploads.
* [Hosted migration and rollback](hosted-reconciliation.md) covers service deployment, authenticated previews, user confirmation, concurrent writes and audit records. A local correction does not authorize a server-side reduction. Legacy account rows without ownership evidence stay protected.
* [Browser validation](browser-regression.md) records which waits actually timed out, native WebKit failures and repeat runs. The Windows installer job builds the candidate and checks the installed executable against it in both shells. Its release archive is served by a disposable loopback fixture.

## Pairing lifecycle

The device token, user login, device ID, source key and service binding form a single authorization. A cross-process lock serializes replacement and sign-out. Approval happens outside the lock. A stale approval cannot overwrite a newer pairing. Readers verify the full snapshot again before each authenticated write. A scan running during an account change cannot switch its destination. Optional sync yields to an occupied pairing lock at scan startup. An account-scoped Cursor row uses only the identity accepted by that scan. That identity stays out of events and serialized scan results.

Replacement saves an undo record in the protected backend before hiding the old token, writing metadata and publishing the new token. The commit point is removal of the undo record. An interrupted replacement rolls back on the next access. If the record is unreadable or the backend refuses access, restore backend availability before retrying. Do not delete a journal or copy individual credential files. Revocation clears local data only after a successful server response or confirmation that the token is already invalid. Retry an interrupted sign-out with `wheretoken logout`.

On macOS the credential backend requires the system security tool. A failed lookup cannot silently select an old file. A legacy file tuple is considered only when the primary tuple is empty. The [Apple command reader](https://github.com/apple-oss-distributions/Security/blob/main/SecurityTool/macOS/security.c) accepts commands on standard input in interactive mode. Credential writes use this mode with a restricted character set and read-back verification. No value is passed on the command line. Other platforms use private temporary files and replacement in the configured user directory.

The default service remains compatible with earlier pairings. For a custom service, verify `WHERETOKEN_HOSTED_URL` and use `wheretoken login --no-sync` to establish the endpoint binding after upgrading. Use HTTPS or a loopback address. Redirects are refused. Retain access to the original device when reviewing hosted history. A new pairing can have a different device ID and cannot migrate another device's rows. Avoid running older clients during pairing changes as those clients do not participate in the new lock.
