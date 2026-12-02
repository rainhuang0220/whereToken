# Activity and collection reliability

Investigation date: 2026-12-02. The fix landed on `main` as merge `d396b27020d849c5594f3238b61bdacbff16336d`, tagged `v0.7.21`. The sections below keep the pre-deploy measurements. The production result is in [Production verification](#production-verification).

## Executive summary

December 2 is blank on the published wall because the 10:57 CST publication recorded that day as unknown, and the 16:43 CST check then skipped 1,214,571 new tokens under the 0.01B gate. November 30 has no local usage facts and no Grok CLI session file touched that day. Grok Bot does not keep a local token ledger, so that day cannot be reconstructed. GitHub contribution squares ignore these commits because the author is `wheretoken-profile[bot]`. The background job has no shell proxy, so GitHub and the hosted name fail intermittently, and the installed freshness script from November 10 classified an empty Actions response as `class=ok`.

The branch separates a newly measured active day from the cumulative usage gate, writes the three profile files in one fast-forward commit, and reads a proxy from the environment, a captured URL file, or the macOS system proxy. That build is what production is running. See [Production verification](#production-verification).

## Status

| Item | State |
| --- | --- |
| Activity gate, one-commit publisher, verified-snapshot baseline, per-account author opt-in, proxy file, freshness installer jail | Implemented |
| `go test ./... -count=1`, `go vet ./...`, MySQL upgrade test, freshness script test, `scripts/verify-cli.sh` | Tested before the tag. Ubuntu browser CI failed once on an unchanged Newsprint cache assertion and passed on rerun. |
| Tag `v0.7.21` on `d396b27020d849c5594f3238b61bdacbff16336d`, GitHub Release, checksums, Homebrew formula and tap | Released |
| Hosted process and this machine's Homebrew CLI | Deployed |
| December 2 cell, hosted baseline, and the profile-repo commit | Production verified |
| GitHub signature badge on that commit | Read from the API. `verified: false`, `reason: unsigned`. Not claimed as verified. |
| Contribution graph square | Not production verified. Attribution is separate from graph delay. |
| Pages mirror `https://rainhuang0220.github.io/whereToken/profile/` | Still snapshot `sha256:99dd79a0…`, 22.66B. Doctor reports `pages_mirror=MISMATCH`. |
| November 30, Grok Bot, Cursor, Trae, Gemini | Blocked. See the end of this note. |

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

`wheretoken profile refresh attribute-on` was run for the signed-in rainhuang0220 device after both binaries were deployed. The live commit is recorded below. The contribution graph itself was not re-read.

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
| After deploy, before the 12:54Z publish | unknown `#D1D9E0` | unknown `#D1D9E0`; verified total 22,663,176,069; lit days included 2026-12-01 and not 2026-12-02 |
| After `9aa26113` | unknown `#D1D9E0` | light `#75A8FC`, dark `#4C71AF`; headline 22.72B |

November 28 and 29 and December 1 are active in the SVG and match non-zero ledger totals.

## Performance

Publication policy is a compare of date lists already on the snapshot. The Git publish does extra reads so one commit can replace three, and it runs only when a publish is decided. Proxy lookup reads one short file. System proxy text is cached for 30 seconds. Refresh still uses the cached ledger. No full scan was added to ordinary queries.

## Security and privacy

The proxy file is mode 0600 and is not written into the LaunchAgent plist. The author email is only the noreply form of the stored GitHub id and login. Bot lookup failure does not publish the user as committer. Grok Bot secrets and chat text were not copied into the repo or this note. Cursor Keychain behavior is unchanged.

## Production verification

Hosted was upgraded before the CLI. The release tag was not moved when the formula and this note landed on `main`.

| Fact | Value |
| --- | --- |
| Tag | `v0.7.21` → `d396b27020d849c5594f3238b61bdacbff16336d` |
| Release | https://github.com/rainhuang0220/whereToken/releases/tag/v0.7.21 — not draft, not prerelease |
| Release workflow | https://github.com/rainhuang0220/whereToken/actions/runs/46884101276 — goreleaser success |
| PR CI | https://github.com/rainhuang0220/whereToken/actions/runs/46881526318 and upgrade-candidate https://github.com/rainhuang0220/whereToken/actions/runs/46881525900 |
| Artifacts | All 10 names in `checksums.txt` matched `shasum -a 256 -c`. Darwin arm64 binary sha256 `117393eaa00a15e7d56cfdc8183b685ea46c62b709ce28af427fc42d2fe9da39`, identical to `/opt/homebrew/Cellar/wheretoken/0.7.21/bin/wheretoken`. `wheretoken --version` prints `wheretoken 0.7.21`. macOS signature is adhoc linker-signed, not notarized. |
| Source formula | `81da45e`, tarball sha256 `59287bcc3a9b9231341192c67f3b30a661e256f4bf2b41e8dac4808e1fbe517f` |
| Tap | `rainhuang0220/homebrew-wheretoken` `6b442c8` |
| Hosted | `GET /api/health` returns `{"status":"ok","version":"v0.7.21"}`. PM2 6 process `wheretoken-hosted-v0721-d396b27`, binary `/home/ubuntu/wheretoken/releases/v0.7.21-d396b27/wheretoken-hosted` sha256 `22a76d70d5dbedaac9c7dc8edf7082b1f2e267891531cdb2d32ab38bb6c54163`. nginx root `/www/wwwroot/wheretoken-releases/v0721-d396b27`. SPA `index-Dd3lA7i8.js`. A second `pm2 restart` stayed on v0.7.21 and did not change the baseline. |
| Database | Backup `/home/ubuntu/wheretoken/shared/backups/pre-v0721-20261202T124836Z.sql.gz`, 92227 bytes, sha256 `0fdc85ad55009f9fe9ded6a17be0d242aa91a8effbdc57b50d24caa9f9913ed9`, dump completed, tables present. `verified_lit_days` was absent before startup and present after. The backfill came from verified snapshot `sha256:99dd79a0…` at 22,663,176,069 tokens. 2026-12-02 was not in that list. 2026-12-01 was. The ledger was not deleted or rebuilt. |
| This machine | `/opt/homebrew/bin/wheretoken` → Cellar 0.7.21. LaunchAgent `io.github.rainhuang0220.wheretoken.profile-refresh` runs that path with parent pid 1. Schedule remains 00:00, 10:30, 17:00. `profile-proxy-url` is mode 0600. Freshness script and plist were updated by `profile refresh on` at 20:53 CST. |
| Network | A refresh with `http_proxy`, `https_proxy`, and `all_proxy` removed published successfully, so the proxy file was enough for that call. TLS verification was not disabled. A later no-proxy check returned `WILL_RETRY` / `NETWORK` and did not move the git ref. The next check, with the shell proxy, returned `SKIPPED_DELTA`. |
| December 2 SVG | Before, at 2026-12-02T12:40:44Z, light fill `#D1D9E0`, headline 22.66B, commit `1a4019bf`. After, light `#75A8FC`, dark `#4C71AF` (dark unknown is `#444C56`), headline `22.72B tokens`, label `partial coverage · updated Dec 2`. November 30 stayed `#D1D9E0` / `#444C56`. |
| Publish | Normal `wheretoken profile refresh`, not a forced publish. Result `phase=published` / `VERIFIED`. Hosted total moved from 22,663,176,069 to 22,716,859,875. The difference is 53,683,806, the same sum as the local Grok rows for 2026-12-02 (7 requests). Verified lit days now end `2026-11-29,2026-12-01,2026-12-02`. Snapshot `sha256:b39b2f2f15a6c5f85c1eec15aead2a86b1d72d52d2a6d0966f02a9e3470b8bde` matches the projection. The day was absent from the pre-publish baseline, and `DecidePublication` returns `activity` before the usage gate. The live delta is also above 10,000,000 tokens, because usage grew past the earlier 1,214,571. The below-gate case remains the MySQL test, not this live delta. |
| Repeat check | The following successful refresh printed `phase=skipped` / `SKIPPED_DELTA` / `快照未变`. `main` stayed `9aa26113`. |
| Commit | https://github.com/rainhuang0220/rainhuang0220/commit/9aa26113a3986c3991049943f5452a768ef56696 on default branch `main`. Parent `1a4019bf`. Files `README.md`, `wheretoken/preview-light.svg`, `wheretoken/preview-dark.svg`. Author `rainhuang0220` / `195641118+rainhuang0220@users.noreply.github.com`. Committer `wheretoken-profile[bot]` / `332889907+wheretoken-profile[bot]@users.noreply.github.com`. API verification: `verified: false`, `reason: unsigned`, `payload: null`. The repository is not a fork. `profile_commit_authors` has one row, `rainhuang0220` enabled. The other user count is zero. |
| Pages | `https://rainhuang0220.github.io/whereToken/profile/profile.json` still serves `sha256:99dd79a0…` and 22.66B. That mirror is not this publish. |

## Rollback

Not executed. The path that was checked:

- Hosted binary `/home/ubuntu/wheretoken/releases/sourcecov-d94d3a6/wheretoken-hosted` is still on disk. PM2 name `wheretoken-hosted-sourcecov-d94d3a6` is stopped and saved. Stop `wheretoken-hosted-v0721-d396b27`, start the old name, and point nginx `root` back to `/www/wwwroot/wheretoken-releases/6948f7522a0a`. The pre-change config is `/www/server/panel/vhost/nginx/wheretoken.plainlist.space.conf.bak-pre-v0721-20261202T124836Z`.
- Restore the gzip dump only if the new schema must be abandoned. v0.7.20 ignores `verified_lit_days` and `profile_commit_authors`. Do not delete the ledger.
- CLI rollback is the v0.7.20 GitHub Release archive. Homebrew cleanup removed the local 0.7.20 bottle cache.

## Remaining blockers

- November 30 has no token ledger. The published cell is still unknown. Grok Bot stays Class E.
- Cursor is `AUTH_REQUIRED`, coverage through 2026-11-22, gaps through 2026-12-02. Recovery is foreground `wheretoken cursor connect` in an interactive terminal. It was not run.
- Trae remains `SOURCE_UNAVAILABLE` / `LOCAL_READ`. Gemini remains `UNKNOWN`. Collection health stays degraded.
- The new profile commit is unsigned. The previous web-flow commit was signed. This note does not call `9aa26113` verified.
- The GitHub contribution graph was not observed after the author change. The author email on the commit is the account noreply address. Graph delay is separate.
- The whereToken Pages profile mirror does not yet serve the new snapshot.
