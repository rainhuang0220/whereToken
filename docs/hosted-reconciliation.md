# Reviewing Hosted usage history

Use this procedure when `wheretoken sync` reports that history needs review, or
after a model attribution or Cursor scope upgrade. It changes private Hosted
daily aggregates only. It does not edit the local ledger, authorize a lower
verified public total, publish a README, or change another device's local rows.

## Deployment order

1. Back up the Hosted database and verify the restore procedure. Pause writes
   during the rollout. Upgrade the Hosted service **before** clients. Start one
   updated instance first so its startup migration can finish. MySQL DDL may
   commit independently of data transactions.
2. Verify that `usage_daily_model.writer_device_id`, `usage_reconciliations`
   and `usage_retired_keys` exist. Startup can repeat the migration. It preserves
   existing amounts and leaves unknown writers unset. A legacy local row with
   an absent or zero writer still needs its original device ID and the expected
   device source hash. A shared row with an unknown writer cannot be withdrawn.
3. Update all remaining writers before resuming sync. Older v1 clients can
   still submit ordinary batches. They may see HTTP 409 when a change requires
   review. Older servers do not enforce retired keys. Keep them out of the
   write path even after a rollback of the client. If the new endpoint is
   unavailable, stop and check the service version and routing.
4. Upgrade the CLI on the **original paired device**. Review before applying
   and check the affected dates before allowing further writes. Keep a
   database backup for recovery outside the undo conditions below.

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
counts once. An omitted day is left untouched. The preview only covers submitted
days, so an empty result does not verify an entire account.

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

To undo **before further changes to the reviewed rows**, use the original
pairing and the same plan ID.

```sh
wheretoken sync reconcile --undo PLAN_ID
```

Undo restores the previous aggregate keys, amounts and revisions in one
transaction. It refuses changes if any reviewed day has since gained, lost
or changed an in-scope row, including a change of revision alone. A normal
sync may advance revisions. Revoking the pairing or deleting usage also
prevents undo. Lost responses can be retried with the same command and input.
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

A local Codex correction illustrates the boundary. If cumulative input 100
is followed by standalone 20 and cumulative 120, an older parser may have
reported 140. Local request evidence can establish 120 and record a versioned
ledger correction. Hosted receives daily aggregates without that evidence.
It retains 140 and blocks the reduction. An asserted correction header,
higher revision, or a larger amount on another retained model cannot authorize
this drop. Keep the local correction and the Hosted discrepancy visible
until an independently verifiable correction is available. Deleting usage
or rebuilding the scan index is not a reconciliation procedure.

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
