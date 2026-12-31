# Reliability

whereToken stays useful when a network, a provider, or a publisher fails.
A failure must stay visible, a retry must be bounded, and a success on one
step must not erase a failure on another.

## Separate results

| Checkpoint | Meaning |
| --- | --- |
| Scheduler process | The macOS watch is running |
| `last_attempt_at` / refresh `code` | The last collection attempt and why it stopped |
| Ledger commit | Confirmed facts and audited account windows |
| `hosted_accepted_at` | The hosted API stored a sanitized snapshot |
| `publication_verified_at` | README and both SVGs matched after publish |
| Pages repair | The deployed Pages bundle matched the verified mirror |
| Browser snapshot | The tab kept a newer verified profile |

`healthy=yes` requires the data checkpoint, not a live PID. `profile refresh repair` prints `scheduler_healthy`, `data_healthy`, and `healthy` separately. The hourly agent writes `~/Library/Logs/wheretoken/profile-refresh-health.log`.

## Incidents

One open GitHub issue per surface. Titles are exact:

- `profile-freshness alert (actions)` — public wall and public source status
- `profile-freshness alert (local)` — this Mac's checkpoint and the Actions heartbeat
- `profile-freshness alert (pages)` — Pages repair

Recovery closes only that title. A class change edits the body. A failed issue lookup prints `class=check_failed lookup-failed` and does not print `class=ok`. Legacy dated titles are left alone.

The Mac agent may dispatch `profile-freshness.yml` at most once every three hours when it sees `workflow_silent`. Actions does not dispatch itself.

## What watches what

| Failure | Who notices |
| --- | --- |
| Mac offline, wall older than 36h | GitHub Actions `wall_stale` |
| Refresh failing while the Mac is up | Local issue, from `WILL_RETRY` or a blocked code, without waiting for the wall |
| Hosted API down | Actions and the Mac, as `check_failed` |
| Actions not running | The Mac, as `workflow_silent`, including when the wall is already stale |
| Pages behind the verified mirror | The Pages issue. A fresh wall does not close it |
| Only Cursor needs authorization | `collection_stale` / `AUTH_REQUIRED`. Other sources still collect |
| A real zero-usage day | `CONFIRMED_ZERO` is healthy. Missing evidence is not zero |

A second job in the same Actions workflow is not an independent watchdog. `scripts/hosted_freshness_watchdog.py` is the third path, for a cron on the hosted machine. It is not installed. Until that cron exists, Actions-down detection depends on the Mac being awake.

## Data rules

A proven wall is not replaced by an earlier `as_of_date` or a lower total.
`publishPalette` checks `VerifiedWallRegression` before any GitHub write, including theme retry and job retry. A lower total is published only when the request context carries an audited correction whose delta matches that drop. A stored `corr:` tag is not a permit.

A source with no install is omitted. A directory that is not there is `ABSENT`. A read error is `LOCAL_READ` and `SOURCE_UNAVAILABLE`. A directory that reads and yields no events is `NO_EVENTS` and `UNKNOWN`. Only a read that returned events is `FRESH`, and that still does not prove a quiet day was zero.

A token or request cell is `empty` only when every relevant source is `CONFIRMED_ZERO` through that date. Every other quiet cell is `unknown`. A period whose events sum to zero and is not an audited zero is unavailable, not `0`.

## Independent public endpoint diagnostic

Use the manually dispatched `.github/workflows/hosted-readonly-check.yml` to
check `/api/health` and the public Profile from a GitHub runner when the Mac
DNS/TUN route fails. This workflow makes public GET requests only, carries no
credentials, and does not deploy or publish. A successful health GET confirms
reachability from that runner, not full host schema compatibility or freshness.

## Watchdog

`scripts/hosted_freshness_watchdog.py` fetches the public profile and the profile-freshness Actions runs, writes a state file, and delivers one alert per surface through `--alert-command`. The command runs for a failure and for `ok`. `ok` closes only that surface's issue. A repeated class does not open a second issue. A changed class edits the open issue. If the command exits non-zero or exceeds `--alert-timeout` (30 seconds), the alert record is `delivered: false` and the process prints `delivery_failed` and exits 3.

An Actions list has four results. `lookup_failed` means the query failed and the class is `check_failed`, which is not `workflow_silent` and is not `ok`. `silent` means the list was readable and has no schedule or dispatch in the last 6 hours. `failed` means the newest run in that window finished with a failure conclusion. That is `workflow_failed` unless the only failed step is the old recorded-alert exit, `Fail when the public wall check is not ok`. `ok` or `running` is a recent success or a run still in progress. A recorded business class, a Pages deploy that is still pending, and an unreadable Pages fetch exit 0 after the issue state is left correct. Pending lasts until the first Pages run created after the snapshot that is still deployed is older than 90 minutes. A newer fallback commit does not restart that wait. An unreadable fetch does not close the pages issue. A checker crash, a Pages result with no class, or an alert write failure still fails the job.

`profile refresh repair` prints `data_healthy=yes` only when `checked_at` is within 24 hours and the saved collection is still `FRESH` or `CONFIRMED_ZERO`. `OFFLINE`, a missing collection, a state file with no `checked_at`, and an expired `checked_at` stay `unknown` or `no`. `SKIPPED_DELTA` and `SKIPPED_COOLDOWN` are healthy only with that same evidence.

On this Mac at `2026-11-18T11:12:31Z` the public profile fetch failed. System resolution of `wheretoken.plainlist.space` was `198.18.0.48` and `2001:2::2f`, and TLS ended with `SSL_ERROR_SYSCALL`. Actions list succeeded. The last schedule run was `2026-11-18T04:19:59Z`. The alert file recorded `check_failed` and `check_failed workflow_silent`. No GitHub issue was opened.

A cron on the hosted machine, plus `--alert-command` pointed at the alert script, is not installed. Until that cron runs, this Mac cannot confirm the origin is up, because its default resolver does not reach it.

## Retry

The candidate watch keeps a deadline across sleep, restart, and the next calendar slot: one hour after each retryable failure, with no retry scan during the idle wait. It does not stop after three attempts. The installed 0.7.19 binary does stop, which is why a slot can sit at `WILL_RETRY` until the next clock time while repair still logs healthy.

Auth and other definitive client errors are not retried. A refresh PUT that cannot be confirmed is retried later; a confirm GET that already shows the snapshot id does not PUT again.

Cursor billing treats a full page with no next cursor as an incomplete window. It does not store that page as covered days.

## Cursor on macOS

Gate B is NO-GO. The background watch does not unseal a Keychain session. The recovery path is `wheretoken cursor connect` in a foreground terminal, then an idempotent backfill that will not attach history to the wrong account. Do not add a keychain helper or widen an ACL.

## Tests that must keep passing

- `scripts/freshness_classify_test.py` — a fresh wall does not hide `WILL_RETRY` or an Actions gap
- `scripts/freshness_alert_test.sh` — surfaces do not close each other; a bad issue list is not `class=ok`
- `scripts/freshness_lifecycle_test.py` — 7, 14, and 30 virtual days
- `scripts/freshness_watchdog_test.py` — wall down, Actions query failure versus silence versus a failed run, the alert lifecycle, a delivery timeout, and a state path the script cannot write
- `go test ./internal/cli/ -run 'TestProfileRefreshOutageRetriesAcrossHorizons|TestProfileRefreshRepairDoesNotCallAFailedSlotHealthy|TestDoHTTPRefusesProductionFromATest|TestScheduleDowngradeKeepsEvidenceAndStaysRunnable|TestRefreshDataHealthRequiresTrustedEvidence'`
- `go test ./internal/hosted/ -run 'TestThemeRetryDoesNotReplaceANewerVerifiedSnapshot|TestAuditedCorrectionMayLowerTheVerifiedTotal'`
- `go test ./internal/publicprofile/ -run 'TestQuietDayWithoutCoverageIsUnknown|TestConfirmedZeroDayStaysZero'`
- `go test ./internal/scan/ -run 'TestMinimaxDirectoryWithoutLedgerIsNotFresh'`

These are not a production soak. They do not prove the hosted machine, Pages, or a sealed Cursor session.

## Next read-only acceptance

These steps are not done. None of them is a production write, a CLI replacement, or a v0.7.20 tag.

1. Read `GET /api/health` and `GET /api/v1/public-profile/rainhuang0220` from a network that does not use this Mac's resolver, and again from inside the hosted machine. Record the status, the body, and the resolved address. This Mac's `198.18.0.48` TLS EOF stays a local-path observation until one of those two reads returns a body. Do not edit DNS, Clash, or Keychain.
2. Keep the isolated hosted PUT of one legacy snapshot and one candidate snapshot, with both read back from the test database, as a separate record from any production GET. A production GET that fails is not a schema pass. An isolated PUT is not a production write.
3. Read the production Pages `manifest.json`, `profile.json`, `preview-light.svg`, and `preview-dark.svg` at `https://rainhuang0220.github.io/whereToken/profile/`. Compare each snapshot id with the verified README snapshot. Do not dispatch a Pages repair from this check.
4. The host cron below is a draft. It is not installed. The token is a fine-grained personal access token with Issues read and write on `rainhuang0220/whereToken` only, stored in a root-only file on the host, not in this repo. Do not open a production issue and do not run `--drill` until that install is approved.

```cron
# Draft only. Do not install.
*/15 * * * * wheretoken cd /opt/wheretoken && /usr/bin/python3 scripts/hosted_freshness_watchdog.py --state /var/lib/wheretoken/watchdog-state.json --alerts /var/lib/wheretoken/watchdog-alerts.json --timeout 8 --alert-timeout 30 --alert-command /opt/wheretoken/scripts/freshness-alert.sh
```

5. The natural-slot check uses the candidate binary by absolute path and a separate `WHERETOKEN_HOME`. It does not replace `/opt/homebrew/bin/wheretoken` and it does not `kickstart` `io.github.rainhuang0220.wheretoken.profile-refresh`. A second launchd plist, or a second GUI account, waits for the next 00:00, 10:30, or 17:00 local slot. Record `scheduler_healthy`, `data_healthy`, and the checkpoint `checked_at`. The production 0.7.19 agent stays the one installed now.

## Rollout and rollback

Do not merge, deploy, or replace `/opt/homebrew/bin/wheretoken` without a separate approval.

1. Deploy a schema-aware hosted build. On an isolated database, PUT one legacy snapshot and one candidate snapshot and read both back. A production check is a separate read-only GET. A failed GET is not a schema check, and an isolated PUT is not a production write.
2. Repair Pages from the verified mirror and read back manifest, JSON, and both SVGs.
3. Install the candidate CLI only after those two checks. The watch then uses the longer retry. The schedule file keeps `attempts` at 3 or less. The outage count lives in `failures` and in `profile-refresh-evidence.json`.
4. Copy `scripts/freshness-alert.sh` and `scripts/freshness_classify.py` into the Mac agent directory only as part of that install. The running copies are not the git tree.

Downgrade to v0.7.19 while the candidate binary is still the one you run:

```sh
wheretoken profile refresh prepare-downgrade
```

That copies the schedule to `profile-refresh-schedule.json.pre-downgrade`, refreshes the evidence file, and rewrites `attempts` to at most 3. Then install the 0.7.19 bottle. v0.7.19 can load that file, so KeepAlive does not restart a rejected schedule every minute. Its next save drops fields it does not know. The evidence file and the pre-downgrade copy stay. The ledger is not opened. Do not delete the schedule file to roll back. If `attempts` is already above 3 and the 0.7.19 binary is installed first, stop the watch, run the candidate `prepare-downgrade` against the same home, then start 0.7.19.

Rollback of the host is the previous release directory. Do not delete ledger rows or projection rows to undo a bad publish.

## Local collection

`wheretoken collect status` reads local evidence without starting a scan. Add `--json` for machine-readable output. The local task runs independently from public profiles, community submissions and the browser extension.

- `wheretoken collect once` runs the local log adapters once. It skips the Cursor and Trae adapters. It uses the same scan lock, index and durable ledger as a normal scan. A busy scan will be retried at the next scheduled run. A failed run preserves the last successful time.
- `wheretoken collect on` opts the current user into hourly local collection. It uses a LaunchAgent on macOS, a user systemd timer on Linux and an interactive, limited Task Scheduler job on Windows. The scheduler must be available in that user's session. A sleeping or powered-off computer cannot collect. Source logs must still exist when it wakes. The scheduled environment may differ from an interactive shell.
- `wheretoken collect off` revokes permission for future runs and removes this task. Run it before removing the program through an external package manager. If the binary moves, run off and on again from the new path. On platforms without a supported scheduler, use `collect once`.
- Scheduler enabled means the local switch is on. The separate heartbeat reports whether a scheduled process has run recently. More than two hours without a tick is stale. A manual scan never resets that timer. A successful run describes the scan itself. Check individual sources for missing files, no events or Qoder Credits without token evidence.
- For linked accounts, the report groups the last 31 UTC dates by completed account audits, partial measurements and unknown dates. Reported times for Cursor, Grok Bot and Grok CLI refer to events, not collector heartbeats. Grok Bot is included in Cursor. Use `wheretoken doctor --date YYYY-MM-DD` for a local calendar day.

## Cursor recovery

For optional browser sync run `wheretoken cursor browser`. The command registers a per-user native host for Chrome, Chromium and Edge (Chrome and Edge on Windows) and prints a directory. In the browser extensions manager, enable developer mode and load that directory as an unpacked extension. Check the Cursor account in the browser and click the whereToken extension. A signed-out browser opens the login page. Click again after signing in. No browser store package or publisher secret is required.

The extension requests host access on cursor.com, alarms, local settings and native messaging. It requests the personal dashboard CSV and the plan usage summary. The native host accepts the measured CSV, optional total plan percentage and fixed failure categories. Foreground account collection also checks optional plan and Grok Bot percentages. Dated diagnostics label these as the latest observed values with timestamps, separate from historical tokens. It has no cookie API, content scripts, local HTTP listener or persistent usage storage. The browser manages its own sign-in. The extension checks for consent before each fetch, syncs hourly and catches up on browser startup over a rolling 31 UTC dates. If the third most recent distinct reading is older, it extends a single request to include it, up to 366 UTC dates. Provider retention and size limits still apply. A missing overlap, changed reading or oversized export leaves prior evidence intact. Check the account and supply a matching export if recovery is blocked. A closed browser cannot run alarms. A badge indicates login or reconciliation problems. A provider change can break this private endpoint. It does not refresh expired desktop credentials.

An explicit first click can start an independent CSV history on an empty ledger. For an isolated browser ledger with only one or two distinct timestamps, one export must reproduce the entire history exactly. This also repairs small 0.7.22 ledgers. Larger histories and linked accounts require at least three matching measurements. No inferred ownership, public submission or automatic account switching. To stop, run `wheretoken cursor disconnect` and remove the extension. After moving the executable or upgrading, run `wheretoken cursor browser` again and reload the unpacked extension in the browser. Standard tools work without this optional integration.


Use `wheretoken doctor --date YYYY-MM-DD` to read the ledger without fetching credentials or scanning. Compare the local date with both overlapping UTC days. An open end, an absent window and a verified quiet day have different meanings. The latest fetch reason describes the last recorded attempt, independently of the date requested. FOREGROUND_REQUIRED means local policy prevented opening a sealed session. HTTP_AUTH_REJECTED means an authentication error response. Neither proves expiry.

Run `wheretoken cursor connect` in the foreground to opt in. On an empty ledger this associates the new measurements with the account. Legacy unbound history requires a separate answer. With macOS cached reports enabled, a normal interactive report can attempt a bounded foreground account refresh when today's UTC audit is over an hour old or missing. Failures have a 15-minute cooldown. Redirected input, offline mode and JSON output disable that shortcut. The scheduled watcher still cannot open a sealed session.

`wheretoken cursor collect` fetches only account data. `wheretoken cursor watch` keeps the foreground collector open, retries failures after 1 to 30 minutes and runs hourly after success. It stops before the next collection after disconnect. The first unfinished day is checked separately from the new tail. Older uncovered spans rotate through a bounded batch. These commands do not update the public profile.

An official, unmodified personal CSV can supplement a linked ledger offline. Include overlapping history. Preview with `wheretoken cursor check < usage.csv` and apply with `wheretoken cursor import < usage.csv`. Import requires three matching rows including timestamp, model and every component, with no conflicting or omitted prior rows on the supplied UTC days. This is a consistency check, not cryptographic identity. Never concatenate exports from different accounts. A CSV lacks coverage and request identifiers. It adds only measured usage and cannot certify a zero, prove freshness, or create request counts.

See [the source comparison](cursor-usage-research.md) for authorization limits and alternatives.
