# Reviewing Hosted usage history

## Automatic private checks

**A match covers the records available on this device.** If a provider
stops returning rows, both sides can agree while days are still missing.
A difference can also appear while a device is asleep or disconnected.
The text report reads the last private result from disk. Checking that
result makes no network request. Neither `scan` nor `serve` uploads the
ledger or updates a public page.

### Consent and controls

A default `wheretoken login` explains the uploads before device approval.
The initial sync sends daily aggregates to the paired service, then tries
to update the sanitized public profile snapshot. On a supported service
with a bound ledger, a successful initial sync also authorizes a private
task for this OS user. A scheduler failure leaves the successful pairing
in place and prints a warning. Use `wheretoken login --no-sync` for pairing
alone. It skips both the initial upload and the background grant.

Installing or upgrading never enrolls an existing pairing automatically.
If the older ledger has no binding, follow [Reconnect a ledger safely](#reconnect-a-ledger-safely)
before enabling the task. The grant is scoped to the current credential,
service, ledger and reporting calendar. A different pairing cannot reuse
it. Logout retires its task, and CLI uninstall removes the task before the
binary. Stopping the private task leaves local collection and independently
enabled public refresh alone.

| Command | Effect |
| --- | --- |
| `wheretoken sync auto on` | Authorize this paired device once and register its task. |
| `wheretoken sync auto status --json` | Read the last local result, including the last verification time when available. Works offline. |
| `wheretoken sync auto check --json` | Make a read-only comparison with Hosted now. It does not enroll the device, change measured totals or submit a repair. |
| `wheretoken sync auto off` | Revoke the local grant and unregister the task. Works offline. |
| `wheretoken sync` | Explicitly scan and send a full private batch, then try to update the sanitized public profile. This command alone creates no background grant. |

Omit `--json` for plain text. A local `--offline` invocation leaves
separately scheduled tasks unchanged. Use `sync auto off` to stop future
private checks.

### How the task checks usage

macOS uses a user LaunchAgent, Linux a systemd user timer, and Windows
a limited task for the signed-in user. The nominal interval is 30 minutes
while the user scheduler is available. A busy scan or another private check
can defer a wake. If the files are unchanged after verification, the client
can skip contacting Hosted for up to an hour. On a later wake, unchanged
local file metadata and an unchanged remote inventory let it reuse a
verified comparison. This shortcut cannot authorize writes. The client
recomputes the full comparison when either side changes or the full read is
at least a day old. It retries unresolved results with increasing delays
of up to six hours while local files stay unchanged. A pending, stale or
failed result cannot establish agreement.

1. Read normalized records from the local scan index and durable ledger.
   The task never starts a provider scan or opens a browser session. It uses
   only whereToken's pairing for Hosted. Keep collecting data on the device
   as usual. Optional `collect on` reads local logs independently. Sealed
   Cursor collection still requires the foreground.
2. Ask `POST /api/v1/sync/inventory` for source versions and daily digests.
   The authenticated request identifies the bound device, reporting timezone
   and, when confirmed, a scoped hash of the Cursor account. This comparison
   sends no model rows. It covers all recorded tools, keeping device activity
   separate from shared account usage. Cursor requests and turns belong to
   the device even when its tokens come from the account.
3. Send changed daily model aggregates through `POST /api/v1/sync/advance`
   with the expected source version. A repair may require the full private
   aggregates for that source and de-identified correction evidence. Dates,
   model and vendor names, the four token components, requests and turns
   are private usage data. No prompts, paths, raw databases, provider
   credentials or transcripts are sent. Automatic checks never PUT a
   [public snapshot](architecture/public-profile-control-plane.md).
4. Apply only verified changes. Examples include a lossless model rename,
   a proven Codex correction or measured Cursor history for a confirmed
   account. A disjoint older Cursor prefix may be restored locally only
   after Hosted confirms the transaction. Missing rows alone cannot justify
   a decrease. A changed source version, ambiguous identity or conflicting
   evidence stops the affected write. The client compares again after a
   successful write.

A `verified` result means the compared records matched under the accounting
rules at check time. For example, an audited repair can preserve previously
confirmed historical turns that a rescan cannot reconstruct. Hosted accepts
only the exact approved alternative for that day. The status field
`preserved_history_days` counts source-days matched this way.

A dated turn can exist without a matching usage event. In that case the
device sends a turn count with no model or token measurement. A later model
row can carry the same turns without double counting. Records without a
timestamp stay local and appear under `undated_local_only` in status. The
CLI all-time report includes these records, so request counts can differ
from the daily dashboard even when the dated aggregates agree.

`attention` preserves unresolved differences for review. `binding` calls
for checking the original pairing, ledger and timezone. `empty` means no
source could establish a match. A successful registration alone does not
verify any data.

### Deleting cloud history

Deleting synced usage removes the private accounting history, audit and
guards while preserving device links. Hosted pauses automatic writes for
every linked device. Its local history remains intact. To resume a device
intentionally, complete a manual `wheretoken sync` on it or approve a new
default login. Either path can repopulate Hosted from local history and
attempt to update the public snapshot. Turning scheduling back on alone
does not clear the server pause. Deleting the account also removes the links.

## Manual review

Use the following procedure when `wheretoken sync` requests review or a
source remains unresolved after automatic checks. A standard `sync reconcile`
plan changes only private Hosted daily aggregates. It cannot authorize a
lower verified public total, publish a README or change another device's
local records. The separate Cursor exchange below can restore older local
days.

## Deployment order

1. [Back up the Hosted database](https://github.com/rainhuang0220/whereToken/blob/main/docs/hosted-backup.md)
   and verify the restore procedure. Pause writes during the rollout.
   Upgrade the Hosted service **before** clients. Start one
   updated instance first so its startup migration can finish. MySQL DDL may
   commit independently of data transactions.
2. Verify that `usage_daily_model.writer_device_id`, `usage_reconciliations`,
   `usage_retired_keys`, `usage_source_devices`, `usage_codex_proofs` and
   `usage_history_repairs` exist, along with `devices.sync_paused`.
   Startup can repeat the migration. It preserves
   existing amounts and leaves unknown writers unset. A legacy local row with
   an absent or zero writer still needs its original device ID and the expected
   device source hash. A shared row with an unknown writer cannot be withdrawn.
3. Update all remaining writers before resuming sync. Older v1 clients can
   still submit ordinary batches. They may see HTTP 409 when a change requires
   review. Older servers do not enforce retired keys or
   [reviewed history repairs](https://github.com/rainhuang0220/whereToken/blob/main/docs/hosted-history-recovery.md).
   Keep them out of the write path even after a rollback of the client.
   If the new endpoint is
   unavailable, stop and check the service version and routing.
4. Upgrade the CLI on the **original paired device**. Review before applying
   and check the affected dates before allowing further writes. Keep a
   database backup for recovery outside the undo conditions below.

## Reconnect a ledger safely

The CLI keeps a random source identity in the durable ledger. The value
sent to Hosted is specific to the service and account. It cannot sign in or
revoke a device. Keep the ledger in a private, consistent backup. An index
rebuild preserves the identity. A copy of a ledger represents the **same**
source, so avoid collecting divergent usage into separate writable copies.

* On upgrade, run `wheretoken sync` from the existing pairing first. If the
  original credential is still available, signing in again can also register
  that ledger. Subsequent logins can reuse its history after logout, even
  though the new device bearer and revocation entry are different.
* If Hosted already has usage and cannot match this ledger, login stops
  before uploading. Compare the displayed source ID and date range with
  your device records. Dates alone cannot establish identity. If recovering
  the **same** source, revoke all active credentials for it in the dashboard,
  then use `wheretoken login --resume-source ID --no-sync`. Inspect
  `wheretoken sync reconcile --dry-run` before resuming normal sync. A
  confirmed recovery retires the old source binding. Older backups then
  require confirmation too. A successful recovery keeps the original
  accounting keys, retired keys and approval history.
* Use `wheretoken login --new-source` only for an **independent** ledger.
  Its device-local usage adds to other devices, even for identical dates,
  models and amounts. Never select this option to bypass a conflict.
  Account-global usage keeps its provider account identity.
* If two older device IDs already contain duplicated imports, stop both
  writers and retain the original records for review. Source recovery
  cannot prove which historical events overlap. It will not merge two
  populated histories or remove a device's totals by matching amounts.

An old CLI can continue writing to its own unbound history. Once a ledger
has enrolled, its next write requires the same binding. A new, unrecognized
writer cannot silently start a second copy of existing local history.
If an approval response is lost after credential issuance, sign in again
and revoke any unused device in the dashboard. The same challenge cannot
issue a second credential.

## Preview, apply and undo

Run each command separately. Replace `PLAN_ID` with the 64 lowercase hex
characters from the preview. Never publish a saved batch or a device token.

```sh
wheretoken sync reconcile --dry-run
```

The CLI scans locally and sends sanitized daily aggregates to the paired
service. The preview does not update Hosted history or create a server-side
plan. It can update local scan state and save a review file. Check each
tool, date, scope, vendor, model, token component, request count and turn
count in the before/after rows. A repeated device-day turn count across models
counts once. An omitted day is left untouched unless a verified, fully
duplicated Codex model is explicitly named for withdrawal. The preview only
covers submitted days and named withdrawals. An empty result does not
verify an entire account.

| Status | Next step |
| --- | --- |
| `unchanged` | No migration is needed for these days. Use normal sync to upload new activity. |
| `ready` | Confirm that each attribution is correct. For Cursor, confirm the same provider account was in use on that date. Legacy device rows lack a provider subject. If uncertain, leave the plan unapplied. |
| `blocked` | No plan ID is issued and no changes are applied, including otherwise eligible days. Check the source, original device, account and local ledger. Resolve incomplete evidence before trying again. |

```sh
wheretoken sync reconcile --apply PLAN_ID
```

Apply sends the saved batch. The service checks the paired device again and
recomputes the plan under a per-user transaction lock. Changes to the batch,
affected history or revisions invalidate approval. HTTP 409 requires a new
preview. Review only covers the listed changes. Once satisfied with the
result, run `wheretoken sync` to submit unrelated new usage and source state.

To undo **before further changes to the reviewed rows**, use the same
ledger and plan ID with an active pairing for the original usage source.

```sh
wheretoken sync reconcile --undo PLAN_ID
```

Undo restores the previous aggregate keys, amounts and revisions in one
transaction. It refuses changes if any reviewed day has since gained, lost
or changed an in-scope row, including a change of revision alone. A normal
sync may advance revisions. A revoked credential cannot undo a change. An active pairing
linked to that same user's original ledger can. Deleting usage removes
the audit needed for undo. Lost responses can be retried with the same command and input.
Undo is idempotent and a reverted approval cannot be applied again.

## What the service can establish

The v1 batch endpoint accepts monotonic updates and identical retries. It
rejects stale revisions, conflicting same-version rows, reused idempotency
keys with different data and malformed or duplicate keys. A disappearing
model, a retired key returning, or a smaller component in a represented
day normally returns HTTP 409 with `X-WhereToken-Reconcile: required`.
The review endpoint is `POST /api/v1/sync/reconcile` with the paired device
bearer. The CLI and service independently compute the plan ID from the public
device ID, batch digest and a digest of the exact ordered before/after rows.
The service separately checks the pairing, user and writer under lock.
The CLI rejects mismatched days, unsupported reasons, changed components,
missing keys and receipts for a different batch. An unchanged shared Cursor
row keeps its original revision and derivation. Undo returns the stored batch
digest so a receipt can be checked without a local file. A plan ID grants no
access on its own. If a preview predates these checks, generate it again on
the upgraded service before applying.

* **Model change** (`model_rekey`). The old and new keys must belong to the
  same day, tool, scope and source. Miss, cache read, cache create, output,
  requests and effective turns must each balance. A retained key cannot
  shrink to fund an unrelated rename. A different or unknown writer cannot
  surrender a shared key.
* **Cursor scope change** (`cursor_scope`). A legacy `device_local`
  `retained_api` row can move its token components to a matching
  `account_global` API or retained row. Vendor, model and all four components
  must match. Request and turn counters stay on this device. Ambiguous
  provider accounts, missing source identity or unexplained differences
  block approval.
* **Cursor duplicate** (`cursor_duplicate`). When the same account row is
  already present with the same components, approval removes the matching
  retained local copy. This can reduce the previously double-counted sum.
  The shared row, including its writer and revision, stays unchanged.
* **Insufficient evidence** (`insufficient_evidence`). Missing models without
  a balanced replacement, unexplained reductions, other devices' rows, and
  unproven scope changes cannot be forced through with `--apply`.

## Codex corrections

Run `wheretoken corrections` to check local overlap revisions. Then use the
preview command above. Check the affected model's token components and
request count before applying a `codex_ledger_correction`.

| Sequence in one day and model | Old Hosted amount | Corrected amount | Requests |
| --- | ---: | ---: | ---: |
| Cumulative 100, standalone 20, cumulative 120 | 140 | 120 | 3 → 2 |
| Cumulative 100, standalone 20, cumulative 145 | 165 | 145 | 3 → 3 |
| First sequence plus a new call of 5 after the original upload | 140 | 125 | 3 → 3 |

The initial preview sends the batch, opaque active revision identifiers and
explicitly missing model keys. For a reported conflict the CLI can send a
second preview with the relevant counter evidence. This includes the old and
new contributions, baseline, standalone and closing counters, normalization
versions and an integrity check bound to both aggregate rows. It excludes
session and request IDs, transcripts, paths, event timestamps and local undo
IDs. The CLI checks the active ledger revision and current per-model amounts
again under the scan lock before applying the saved review.

Hosted independently validates the active credential, logical source, local
source hash and original writer. Enrolled devices must supply the matching
ledger binding. Review cannot create or change that binding. The service
checks the cumulative difference and standalone overlap, including the output
convention for a supported earlier inclusive-output or inherited-prefix
revision. A confirmed two-step chain can account for an older output correction
once. Reasoning is never added again to the corrected product total.

The service subtracts the verified contributions from their respective
before and after rows. Every remaining counter must be unchanged or grow.
Additional tokens on that model require new requests. An absent model can
only be withdrawn when complete overlap evidence accounts for every prior
component and request, there are no remaining local facts or omissions for
that group, and the row has no user turns. The CLI explicitly lists the
withdrawal and Hosted removes that key without inserting a zero row.

A higher revision, a correction header or a claimed delta cannot authorize
a reduction. An active mixed correction with missing evidence blocks review.
Restore the original ledger and source data before retrying. The evidence
supports consistency checks on a paired client's report. It cannot establish
provider authenticity against a deliberately dishonest client with the
pairing secrets. No part of this flow authorizes a public profile reduction.

A normal sync carries only active revision identifiers alongside aggregates.
An old client missing the required receipt cannot overwrite the corrected row
with a larger amount. `usage_codex_proofs` records consumed identifiers in the
approval transaction. They remain consumed after Hosted undo, so a new plan
cannot spend the same correction again. Local `corrections undo` and Hosted
`sync reconcile --undo` are separate operations.

## Audit and recovery

Each approved plan records the device, batch digest, idempotency key, before
and after aggregates and application time in `usage_reconciliations`. Undo
records its own time. `usage_retired_keys` prevents an old client from adding
withdrawn keys back, including with a higher revision. The audit and guards
commit with the aggregates. Treat these tables and review files as private
usage data. Deleting usage or the account also removes the corresponding
audit and guards. To roll back the service itself, keep writes paused until
the restored version can enforce the same guards or an operator has reconciled
the backup with all later accepted usage.

## Private Cursor history exchange

For a manual review on the original paired device, use the following
steps after upgrading the server and CLI together. The exchange
uses previously confirmed measurements, even if the provider is unavailable.
It does not open other adapters or upload the public profile.

1. Use `wheretoken cursor status` to check your existing setup. To get new
   coverage, run `wheretoken cursor collect` in a foreground terminal after
   connecting the account. An incomplete window does not erase earlier days.
2. Run `wheretoken cursor sync --dry-run`. This compares private model-day
   aggregates under the local reporting timezone. Review the account history,
   dates, components, models and the two directions separately. A missing
   measurement is never proof of zero. Keep a backup on both sides.
3. Run `wheretoken cursor sync --apply PLAN_ID` with the reviewed ID. The
   current account and local rows must still match the saved plan. Hosted
   rechecks the original writer, rejects ambiguous histories, and commits
   the changes and audit together. Older disjoint days are restored locally
   after the Hosted receipt. They retain the reporting date at local noon
   and do not count as fresh API coverage, requests or turns.
4. Repeat the preview. If the response was lost or the local restore failed,
   inspect a fresh preview before proceeding. A confirmed Hosted transaction
   can leave only the older local prefix to restore. A matching history
   proves convergence of measured data, not continuous provider coverage.

An explicitly confirmed subject and a matching, single Hosted account source
with overlapping dates are required. The exchange stops on account changes,
unresolved local token rows, interior gaps, decreases or ambiguous rekeys.
Older Hosted days without a timezone must be at least three calendar dates
before the first local day. Closer dates can overlap after timezone changes.
A rename requires an exact multiset of all four token
components. Device request and turn rows stay in place. Use the original
paired device. Never start a new usage source to bypass these checks.
A Hosted undo covers only unchanged Hosted rows, not a local prefix restore.
