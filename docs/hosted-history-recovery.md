# Retaining reviewed historical usage

An old device can retain token facts after the original turn log is gone.
A missing turn count does not authorize a reduction. Run the
[normal review](hosted-reconciliation.md) before considering operator recovery.

## Scope

Only an operator with independent evidence and the account owner's approval
can record a repair. There is no network API for issuing exceptions. The
operator must verify a complete, closed local-source day against the owner's
authenticated preview and original records. A matching total alone cannot
establish ownership, a duplicate, or a reason to correct a model.

Keep a tested, encrypted backup. Verify the user, logical device, source
hash, original writer and exact per-model values again under the same user
row lock as normal sync. Keep both images of the day and the evidence
digest. Roll back the transaction on a changed row, a missing row, a shared
source, a retired key or an ambiguous day. Rehearse the operation and its
reversal on a restored copy first. Do not change public projections.

## Storage contract

A repair and its audit record must commit together. Each affected tool and
date has one active row in `usage_history_repairs`. Keep the original rows including
revisions in `before_json`. The stored and reported counter vectors use the
same ordering as `historyCounters`. Sort by vendor then model and preserve
the eight fields in each row. Only operator-verified counter images are
eligible. Bind the batch to a unique repair ID and retain the review and
rollback materials privately with the database backup.

When the client submits the exact approved report, Hosted preserves the
stored rows and revisions. Requests and turns may be unavailable locally.
All token components must match, and only rows with no tokens can be absent.
The same checks run in preview and in normal sync. Unexpected changes,
including an old client replaying a high value or new late activity, stop
the batch for further review. A successful replay never spends a second
correction. Other dates and devices still use the ordinary sync rules.

For rollback, lock the user again and verify the stored state and revisions
against the post-repair image. Restore only those rows from the original
image and mark the repair reverted in the same transaction. Keep subsequent
activity intact. Account and usage deletion also remove these private audits.

## Operator command

Build the operator command separately with
`go build -o wheretoken-history ./cmd/wheretoken-history`. It is not part
of the downloaded CLI. Use the same service database setting
`WHERETOKEN_MYSQL_DSN` through the operator's private environment. Never
put a database password or the plan on the command line. First deploy all
Hosted writers with the repair migration. Older writers lack this guard.

Provide a private JSON file on stdin. The example is synthetic. Use numeric
internal owner and logical device IDs. Each day must use the exact
device-local source hash independently matched to the authenticated report.
`Evidence` is the SHA-256 digest of the retained, independently reviewed
evidence bundle. The digest identifies the bundle. It does not verify
ownership or replace human approval. The tool checks the original database
image and source at execution time. Keep the evidence and input file private.

```json
{
  "User": 123,
  "Device": 456,
  "Evidence": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "Days": [{
    "Date": "2023-01-10",
    "Tool": "grok",
    "Source": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    "Reason": "remove_replay",
    "Before": [{"Vendor":"example","Model":"v1","Miss":200,"Read":0,"Create":0,"Output":10,"Requests":2,"Turns":1}],
    "Reported": [{"Vendor":"example","Model":"v1","Miss":100,"Read":0,"Create":0,"Output":5,"Requests":1,"Turns":1}]
  }]
}
```

Supply every field exactly once. Sort each array by vendor and model.
The date must have started over 48 hours ago in UTC. This tool excludes
Cursor and all account-global usage. Use the ordinary CLI for supported
Codex and account migrations.

- `retain_metadata` keeps the complete existing row set. Only request or
  turn counters can be smaller. An omitted model must have no tokens.
- `remove_replay` requires actual replay evidence. Each reduced row must lose
  requests, keep turns and have no component increase.
- `replace_fixture` replaces known test data with independently measured
  positive usage for exactly the same keys.
- `withdraw_fixture` archives a day consisting entirely of identified test
  data. It requires an empty `Reported` array. An absent source is never
  sufficient evidence.

A withdrawal can leave a device with no usage rows. The active audit keeps
its original source available for explicit recovery. Check the repair and
resume that source when pairing again. Creating a new source for the same
ledger can reintroduce withdrawn usage.

Run each stage separately. Review every input counter before approving.
On an isolated restore, rehearse the following sequence including undo
and compare the original usage tables byte for byte.

```sh
./wheretoken-history < private-review.json
./wheretoken-history --apply DIGEST < private-review.json
./wheretoken-history --check DIGEST < private-review.json
./wheretoken-history --undo DIGEST < private-review.json
```

The first command returns the digest over the selected database rows and
plan without changing data. Use the digest returned by that environment.
In production stop after the check unless reverting. Check again after a
normal CLI sync. If a connection fails at commit, run the read-only check
before considering any retry. Never reuse a reverted digest. Preserve the
original JSON, digest and backup for reversal. Changes to the day require
new review. An old writer must not be put back into service after a repair.
