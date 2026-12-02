# Activity and collection reliability

Investigation date: 2026-12-02. Branch: `fix/activity-collection-reliability`. This note records what was measured, what the code now does, and what is not yet true in production.

The installed command is still `wheretoken 0.7.20` at `/opt/homebrew/bin/wheretoken`. `origin/main` after fetch was `11bbfaf`. v0.7.21 is not tagged and the hosted process was not replaced.

## Executive summary

December 2 is blank on the published wall because the 10:57 CST publication recorded that day as unknown, and the 16:43 CST check then skipped 1,214,571 new tokens under the 0.01B gate. November 30 has no local usage facts and no Grok CLI session file touched that day. Grok Bot does not keep a local token ledger, so that day cannot be reconstructed. GitHub contribution squares ignore these commits because the author is `wheretoken-profile[bot]`. The background job has no shell proxy, so GitHub and the hosted name fail intermittently, and the installed freshness script from November 10 classified an empty Actions response as `class=ok`.

The branch separates a newly measured active day from the cumulative usage gate, writes the three profile files in one fast-forward commit, and reads a proxy from the environment, a captured URL file, or the macOS system proxy. Production does not show the new behavior until the CLI and the hosted server are both deployed. Commit attribution stays bot-authored until that signed-in account runs `wheretoken profile refresh attribute-on`.

## Release-candidate status

| Item | State |
| --- | --- |
| Activity gate and one-commit publisher | Implemented |
| `verified_lit_days` bootstrap from the verified snapshot only | Implemented. A newer projection is not the baseline. If the projection has moved, the verified preview SVG is the fallback. |
| Upgrade test on MySQL 5.7, including a drifted projection | Tested. `TestVerifiedLitDaysUpgradeUsesTheVerifiedSnapshot` passed with `WHERETOKEN_REQUIRE_MYSQL=1`. |
| Existing hosted publication suite | Tested. `TestPublishedSurfacesShareOneSnapshot` passed against the isolated Docker database. It had been skipped when Docker was down. |
| Per-account author opt-in | Implemented and covered by the account route. Not enabled for rainhuang0220. |
| GitHub signature on a live profile commit | Blocked. No empty commit was created. Docs say the noreply form `ID+login@users.noreply.github.com` is the account address GitHub uses for attribution. The verified badge is a signature, which this design keeps by leaving the GitHub App as committer. A live check waits for a real data publish after opt-in. |
| Freshness installer isolation | Implemented. A plist path outside the profile home is ignored. |
| `go test ./...` and `go vet ./...` on this commit | Recorded after the commands below. |
| Hosted deploy, CLI replacement, tag v0.7.21 | Not deployed. `origin/main` moved to `ce5683a` (Pages mirror) and is merged only when that merge is in the branch history. |
| December 2 on the public SVG | Not production-verified. The cell is still the 02:57Z unknown cell until both binaries are deployed and a publish is read back. |
| November 30 | Blocked. No token ledger. Stays unknown. |
| Cursor from 2026-11-23 | Blocked on foreground `wheretoken cursor connect`. Not run here. |

## Faults

### December 2 activity cell

Observed symptom: `preview-light.svg` paints 2026-12-02 as `#D1D9E0` (unknown). The ledger has 1,214,571 Grok tokens and 1 request that day. The README says updated Dec 2 and 22.66B tokens.

Reproduction: `wheretoken 2026-12-02 --offline --no-community --quiet --json` shows the tokens. The schedule log at 2026-12-02T16:43:21+08:00 is `phase=skipped code=SKIPPED_DELTA`. The verified wall is `2026-12-02T02:57:26Z`.

Evidence: `DecidePublication` required 10,000,000 raw tokens once the total is at least 1B. The SVG fill is the unknown color, not the empty color `#EFF2F5`. The 02:57Z commits `e9f95587`, `290e7960`, and `1a4019bf` are the three-file publish.

Root cause: the usage gate and the activity cell were one decision. A day that was unknown at publish time stayed unknown until the total moved by 0.01B.

Alternative: the 18:03 CST attempt failed with `NETWORK` before a decision. That explains the current `WILL_RETRY`, not the 16:43 skip, which ran and chose `SKIPPED_DELTA`.

Confidence: high.

Fix: `NewlyLit` publishes when the verified lit-day list lacks a day the candidate measures as active. An empty list is unknown and does not bypass the gate. Migration records `verified_lit_days` only from the projection whose id is the verified snapshot id. A newer candidate is not written into that column. When the projection has already moved, the server reads the verified preview SVG instead. The maintenance loop then publishes that stored snapshot if a day is newly lit. Same-day growth of an already lit day still uses 0.01M / 0.01B. The four-hour midnight hold does not apply to a newly lit day.

Regression risk: one extra commit when a real day lights. A preview that cannot be parsed leaves the baseline unknown and the usage gate in place. Rollback to v0.7.20 ignores the nullable column.

### November 30

Observed symptom: the same SVG paints 2026-11-30 as unknown. The ledger query for 2026-11-27 through 2026-12-02 returns no rows on November 30. Grok `updates.jsonl` mtimes in that window are November 29 (2 files) and December 2 (2 files). OpenClaw `agents/*/sessions/*.jsonl` has no mtime in the window. The files were not opened.

Root cause of the gray cell: collection gaps, including Cursor `AUTH_REQUIRED` from 2026-11-23 through 2026-12-02, forbid painting a missing day as measured zero. That part is working. There is no token source to turn the day active.

Grok Bot: Application Support is an Electron profile (caches, Cookies, Local Storage, `sand-secrets.json`). `~/.grokbot` is settings plus `local-exec-daemon.log` and a credential file. No SQLite usage table and no token JSONL. Credential files and chat bodies were not read. Class E. No adapter was added.

Confidence: high that whereToken has no November 30 facts and that the surveyed Grok Bot locations are not a usage ledger. Not a proof that the user made no cloud call that day.

### Contribution graph

Observed symptom: profile commits exist and the SVG date advances. The user's GitHub contribution graph does not gain a square from them.

Evidence for `1a4019bf`: author `wheretoken-profile[bot]` / `332889907+wheretoken-profile[bot]@users.noreply.github.com`, committer `GitHub` / `noreply@github.com` (`web-flow`), verification `valid`. The same bot author appears on November 12 commits, so this is not a v0.7.20 regression.

GitHub counts a commit on the contribution graph only when the author email belongs to the account, the repository is not only a fork, and the commit is on the default branch or `gh-pages`. `Co-authored-by` can count on the profile graph when the trailer email is verified, and it does not count in `GET /repos/{owner}/{repo}/contributors`. Contents API commits default the author to the authenticated GitHub App.

Chosen design: one Git Data API commit for `README.md`, `wheretoken/preview-light.svg`, and `wheretoken/preview-dark.svg`. The ref is read, the file SHAs are checked, the ref is read again, and the update is not forced. Identical contents do not create another commit. The author email is `{github_id}+{login}@users.noreply.github.com` only after that account calls `POST /api/v1/account/commit-author`. A process environment variable does not opt in every account. The committer is the app bot from `GET /app` and `GET /users/{slug}[bot]`. If that lookup fails, the publish fails instead of dropping the committer onto the user. GitHub's email reference says accounts created after 18 July 2017 use that ID form, and the contribution graph counts a commit when that email belongs to the account, the repository is not only a fork, and the commit is on the default branch. The verified badge is the signature, not the email. No personal email is hard-coded. Older commits are not rewritten.

Not done: turning attribution on for rainhuang0220, and a live check that GitHub then draws the square. The command, after this CLI is installed and the hosted server is deployed, is `wheretoken profile refresh attribute-on` while logged in. GitHub can also delay the graph. The profile repository `rainhuang0220/rainhuang0220` is not a fork; its default branch is the branch the publisher already writes.

### Network and the false ok

Observed symptom: `profile-freshness.log` shows `i/o timeout` and `connection reset by peer` to `api.github.com`, then `JSONDecodeError`, then `class=ok`. Later, `Could not resolve host: wheretoken.plainlist.space` is `class=check_failed`. Refresh state at 18:04 CST is `WILL_RETRY` / `NETWORK`. `publication_verified_at` remains 02:57Z.

Evidence: the interactive shell has `http_proxy`, `https_proxy`, and `all_proxy` on loopback with no userinfo. `scutil --proxy` has `HTTPEnable` and `HTTPSEnable` at 0. The refresh LaunchAgent inherits only `SSH_AUTH_SOCK` and the default PATH. `/etc/resolver/wheretoken.plainlist.space` points at a nameserver. The plist that launchd runs is `~/.local/lib/wheretoken/freshness-alert.sh` from November 10. Its `json.load` is not guarded. The repo script already mapped that failure to `lookup_failed`, but launchd was not running the repo script.

Root cause: two separate faults. The agent does not see the shell proxy, so direct connects time out while a shell succeeds. The installed classifier treated a crashed JSON parse as success.

Fix: the refresh transport uses `ProxyFromEnvironment`, then `~/.config/wheretoken/profile-proxy-url` (mode 0600, written by `profile refresh on` from the current environment), then a parsed `scutil --proxy` result when that proxy is enabled. Connection errors retry after 1s and 3s. A client timeout does not retry. The watchdog script also exports that file when its own environment has no proxy. `profile refresh on` and `repair` copy the shipped watchdog over an existing install. They do not create the LaunchAgent.

During `go test ./internal/cli`, an early copy of the installer used `os.UserHomeDir` and replaced the November 10 scripts with the shipped scripts. The replacement matches `scripts/freshness-alert.sh`. The installer now uses the profile config home, so a test home does not write there again. The old script was not restored.

Confidence: high for the proxy gap and the classifier bug. The nameserver outage is environmental and is not fixed by pinning an address.

### Cursor, Trae, Gemini

Cursor `coverage_through_utc=2026-11-22`, gaps include 2026-11-23 through 2026-12-02, status `AUTH_REQUIRED`. The scheduled watcher does not open a sealed macOS session. Recovery remains foreground `wheretoken cursor connect`. That boundary was not changed.

Trae `SOURCE_UNAVAILABLE` / `LOCAL_READ` and Gemini `UNKNOWN` / `SOURCE_UNAVAILABLE` keep collection unhealthy and show up as `retry_reason=LOCAL_READ` even on a delta skip. They were not reclassified in this change. `scheduler=running` remains separate from `collection_healthy` and from publication verification.

## Tests

| Command | Result |
| --- | --- |
| `go test ./internal/publicprofile/ ./internal/cli/ -count=1` | passed after the baseline and installer fixes |
| `WHERETOKEN_REQUIRE_MYSQL=1 go test ./internal/hosted/ -count=1` | passed. The suite used the repo's ephemeral `mysql:5.7` container, not the production database. |
| `TestVerifiedLitDaysUpgradeUsesTheVerifiedSnapshot` | passed in 13s. A v0.7.20-shaped table gained the column, the matching snapshot became `v1:2026-12-01`, and the drifted candidate was not stored as the baseline. December 2 then decided `activity`. |
| `TestPublishedSurfacesShareOneSnapshot` | passed against that MySQL. |
| `bash scripts/freshness_alert_test.sh` | passed on the previous commit, including an empty Actions response |
| `go test ./... -count=1` and `go vet ./...` | passed after merging `origin/main` at `ce5683a` |

No Playwright run: this change does not alter the web bundle.

New cases cover a 22.66B total plus 1 token and plus 1.21M lighting a day, a historical day, an already lit day staying under the gate, an unknown baseline staying under the gate, regression and weaker coverage still blocking, a new day inside the midnight window, one Git commit with the app as committer, and a failed multi-file commit that writes nothing.

## Reconciliation

| Stage | 2026-11-30 | 2026-12-02 |
| --- | --- | --- |
| Ledger | no facts | Grok 1,214,571 tokens, 1 request |
| Published SVG | unknown `#D1D9E0` | unknown `#D1D9E0` |
| Verified wall | as-of date December 2, verified 02:57Z | same snapshot |
| After this branch, before deploy | unchanged | still unknown until a new CLI and hosted server publish |

November 28 and 29 and December 1 are active in the SVG and match non-zero ledger totals.

## Performance

Publication policy is a compare of date lists already on the snapshot. The Git publish does extra reads so one commit can replace three, and it runs only when a publish is decided. Proxy lookup reads one short file. System proxy text is cached for 30 seconds. Refresh still uses the cached ledger. No full scan was added to ordinary queries.

## Security and privacy

The proxy file is mode 0600 and is not written into the LaunchAgent plist. The author email is only the noreply form of the stored GitHub id and login. Bot lookup failure does not publish the user as committer. Grok Bot secrets and chat text were not copied into the repo or this note. Cursor Keychain behavior is unchanged.

## Release and rollback

Deploy the hosted server first, then the CLI. An old CLI keeps the 0.01B gate and will not upload December 2's 1.21M tokens. A new CLI against an old hosted server can upload the snapshot, and the old server will still skip the GitHub write. After the hosted upgrade, the maintenance loop reads the verified baseline and publishes a stored snapshot that lights a day, including one the old server already accepted and did not write. Run `wheretoken profile refresh on` from a shell that already has the working proxy. Attribution is a separate step: `wheretoken profile refresh attribute-on` after both sides are deployed and the device is logged in.

Rollback is the previous hosted binary and CLI. `verified_lit_days` is nullable and ignored by v0.7.20. The usage gate behavior returns with that binary. Do not delete the ledger. `profile_commit_authors` can stay; v0.7.20 does not read it.

Tag v0.7.21 only after `go test ./...` and `go vet ./...` pass on the merged branch. This round does not tag, push, or replace `/opt/homebrew/bin/wheretoken`. The Homebrew formula and npm package stay on the published v0.7.20 tag until that release exists.

## Remaining blockers

- v0.7.20 is still the running CLI. The hosted publisher was not upgraded. December 2 stays unknown until both are deployed and a publish is read back from the SVG.
- Attribution is off for every account, including rainhuang0220. The contribution graph does not change until `attribute-on` and a later real publish. GitHub may delay the square after that.
- November 30 has no token ledger. It stays unknown.
- Cursor collection from 2026-11-23 still needs foreground `wheretoken cursor connect`. That command was not run.
- Trae and Gemini remain unavailable on this machine, so collection health stays degraded after a successful Grok read.
- Playwright was not run. The web bundle was not changed. Newsprint files in the original checkout were not touched.
