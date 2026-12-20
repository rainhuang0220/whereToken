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
date has one row in `usage_history_repairs`. Keep the original rows including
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
