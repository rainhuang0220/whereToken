# Changelog

## 0.7.30 — 2026-12-20 (Alpha)

- Count a Claude Code response copied into multiple sessions once, even after a source file disappears or the scan index is rebuilt. Reports and private daily totals use the same request identity. Existing session facts remain available for recovery.
- Check both timed-out profile reads directly in the Windows regression test. The test now waits for the client to cancel each stalled request and verifies the saved failure category.

## 0.7.29 — 2026-12-20 (Alpha)

- Pair once to keep private usage in sync across tools. The new user-level task checks saved usage every 30 minutes, compares daily digests, uploads changed days and verifies the result. Existing pairings require one-time consent via `wheretoken sync auto on`. [Upgrade Hosted first](docs/hosted-reconciliation.md).
- Keep confirmed Cursor account usage separate from device requests. Automatically repair proven history gaps, exact model renames and supported Codex corrections. Preserve uncertain history and report unresolved differences.
- Stop implicit uploads from `scan` and `serve`. Private sync does not publish a profile. Deleting cloud usage pauses writes from existing devices until explicit sync or a new login.
- Preserve dated turns on days with no usage records. Show undated local counts separately in private sync status.
- Show the actual latest retained Cursor date, distinguish failed browser attempts from saved usage and keep missing token shares unavailable.

## 0.7.28 — 2026-12-20 (Alpha)

- Review confirmed Cursor history with `wheretoken cursor sync --dry-run`. The private exchange can recover older account days and upload missing measurements without changing the public profile. Review the proposed rows before using `--apply PLAN_ID`. [Upgrade Hosted first](docs/hosted-reconciliation.md).
- Preserve local request counts and prevent overlapping device and account tokens, including during a provider outage. Report blocked Cursor observations separately from successful windows.
- Detect inherited copies in complete legacy Grok imports where the original resume files have expired. Require a unique sequence of requests, exact payloads and matching creation times. Ambiguous copies stay intact. Corrections are versioned and reversible.
- Add encrypted self-hosted backups and a separate operator workflow for evidence-backed, reversible historical repairs. Automatic publication stays off for isolated data sources.
- Exercise upgrades on native Windows ARM64 in addition to Windows x64.

## 0.7.27 — 2026-12-20 (Alpha)

- Correct proven overlaps between cumulative and standalone Codex counters. Review and undo eligible local revisions with `wheretoken corrections`. Ambiguous history stays intact.
- Explain totals with `--explain`, keep missing observations visible in trend charts, and distinguish retained Cursor measurements from fresh usage.
- [Upgrade the Hosted service before the CLI](docs/hosted-reconciliation.md) for advanced history corrections. On the original paired device, run `wheretoken sync reconcile --dry-run`, review each proposed change and explicitly approve the plan before applying it. Local corrections alone do not authorize changes to Hosted history or a lower public total.
- Re-pairing can reuse a linked source on the same service and Hosted account when the original ledger retains its source identity. A new credential can resume an unlinked source only after explicit selection and revocation of its old writers. Separate ledgers need explicit confirmation when the account already has local history.
- Keep sign-in credentials bound to their service, make failed sign-outs retryable and prevent stale dashboard selections from publishing a different palette.
- Fix same-shell command resolution during installation and keep the npm launcher separate from the native executable.

## 0.7.26 — 2026-12-19 (Alpha)

- Skip project checkouts under Codex worktrees during scans, deleted-session recovery, cached reports and index imports. Copies of rollout test files in these checkouts could inflate usage.

## 0.7.25 — 2026-12-19 (Alpha)

- Keep the live profile on the same verified snapshot as the GitHub README while another upload is pending. Retry a delayed midnight publication if the client misses its next upload.
- Report the candidate total, publication floor and shortfall when a corrected ledger falls below a published total. Retry hourly even when all collectors are healthy. Keep the regression guard on every upload.

## 0.7.24 — 2026-12-17 (Alpha)

- Correct inclusive Codex reasoning and uniquely matched inherited counters with reversible, versioned ledger revisions. Preserve ambiguous historical usage.
- Refresh public model prices and distinguish Grok Build and Cursor product rates from direct API rates. Use single-call evidence for long context and label base-rate estimates for aggregates.
- Show priced-token coverage in the dashboard, terminal, and JSON. Carry fractional charges across small requests.

## 0.7.23 — 2026-12-16 (Alpha)

- Recover isolated Cursor browser histories that began with just one or two rows. Require every prior reading to match in a single export. Extend the normal 31-day window to recover an older overlap, up to 366 UTC dates.
- Add `wheretoken collect status` and optional hourly local log collection on macOS, Windows and Linux. Collection works independently of public profile publishing.
- Report browser sync errors, unavailable sources and stale scheduled runs. Distinguish rate limiting and denied access from sign-in failures.
- Existing browser users should run `wheretoken cursor browser` and reload the extension once after upgrading.

## 0.7.22 — 2026-12-16 (Alpha)

- Add optional [Cursor browser export sync](docs/reliability.md#cursor-recovery), foreground recovery, offline CSV checks and per-day diagnostics. Sealed desktop sessions remain foreground only.
- Correct verified duplicate Grok resume records with reversible ledger revisions.
- Read Qoder project usage and native Credits, and include committed OpenCode WAL rows and database overrides.
- Fail clearly on release download errors and test upgrades from 0.7.21.
- Build with Go 1.26.12 for standard library HTTP security fixes. Keep report renders reusable when a heatmap tooltip is visible.

## 0.7.21 — 2026-12-02 (Alpha)

- Publish a public activity wall when a measured day changes from unknown or empty to active, including a first token below the 0.01M / 0.01B usage gate. Same-day growth of a day that is already lit still waits for that gate. The midnight merge window is unchanged. A lower total still requires an audited correction. The verified activity baseline comes from the verified snapshot, or from its preview when the stored projection has moved. A newer candidate is not recorded as that baseline.
- Write the README and both previews in one Git commit. The branch moves only as a fast-forward of the commit that was read. `wheretoken profile refresh attribute-on` opts that signed-in account into using its GitHub noreply address as author. Other accounts stay bot-authored. The app remains the committer. Older commits are not rewritten.
- Read a refresh proxy from the environment, from `profile-proxy-url` written by `wheretoken profile refresh on`, or from the macOS system proxy. No proxy port is built in. Connection failures retry twice. A client timeout does not. A dead proxy gets one direct attempt. Proxy URLs that contain credentials are ignored.
- An empty GitHub Actions response is `check_failed`, not `ok`. `profile refresh on` and `repair` update an already installed freshness watchdog, and only when that script stays inside the profile home.

## 0.7.20 — 2026-11-19 (Alpha)

- Retry a failed automatic refresh once per hour, without the previous 30-second/two-minute retry bursts. Normal 00:00, 10:30 and 17:00 checks and idle CPU behavior are unchanged. Retry deadlines persist across sleep and restarts.

- Do not replace a verified public snapshot with an older date or a lower total unless the request carries an audited correction for that exact drop. An empty local read is unknown, and a quiet day is zero only when coverage says so. `profile refresh prepare-downgrade` makes the schedule readable by v0.7.19 without deleting it or touching the ledger.
- Keep scheduler liveness, collector failures, the public wall, and Pages repair as separate health results. One recovery closes only its own incident. A test cannot dial the production host. A full Cursor billing page with no next cursor is not a finished window.
- Remind Mac users when scheduled Cursor collection requires authorization and usage evidence is stale. Keep foreground authorization outside the shared scan lock.
- Require a ledger for account-bound Cursor refresh and keep verified browser data across a reload in the same tab.

- Build with Go 1.26.11 to pick up the standard-library HTTP security fix.

- Report source freshness, UTC gaps, hosted acceptance, GitHub verification and Pages diagnostics independently. A refresh can retain trusted usage and display an incomplete activity wall.
- Recover audited Cursor windows in bounded UTC batches. Keep sealed macOS sessions on the foreground authorization path and reject account observations that lower confirmed daily totals.
- Keep refresh retries across sleep, restart and calendar slots. Repair stale Pages deployments independently of mirror commits and keep newer verified snapshots in the browser.

## 0.7.19 — 2026-11-10 (Alpha)

- Interactive reports and `pricing --usage` show the existing mascot on stderr while a cached read is still running. The first frame waits 140ms so a fast command does not flash. `--json`, `--quiet`, pipes, and `TERM=dumb` stay clean. The mascot does not change token totals or avoid a full scan when the cache is missing.

## 0.7.18 — 2026-11-10 (Alpha)

- Keep measured model identities separate when no public price card exists, including Cursor Grok variants and unresolved `default` routing. Only genuinely missing model names use the unknown-model bucket; prices remain unavailable and token totals do not change. Existing priced aliases still use normalized card identities.
- Match an exact original model in `pricing --usage --model` before price alias aggregation, preserving precise effort variants. Family queries still match priced card ids. An unpriced id matches only its full raw name, and a partial row does not publish a card rate against tokens that have no public price. Mixed dated usage keeps its priced amount regardless of event order while pre-card usage remains unpriced.

## 0.7.17 — 2026-11-10 (Alpha)

- Preserve every allowlisted vendor in Profile breakdowns and activity series, including low-ranked Cursor Composer and Google. Unknown routing remains `unknown` rather than sharing the sanitized `other` bucket; no duplicate `other` rows are produced. Token components and publication gates are unchanged.

## 0.7.16 — 2026-11-09 (Alpha)

- Preserve account API model, vendor, original request time and endpoint provenance in the durable ledger. Older day-only observations remain historical unallocated usage. `cursor backfill --from DATE --to DATE` revisits explicit UTC windows with the linked account, validates pagination and token components, and splits only existing daily components. Unmatched history remains unallocated; the verified token baseline does not change. Authenticated dashboard CSV provides compatibility when billing v2 cannot supply rows. Unknown routes are never inferred from request counts.
- Bound automatic Profile refresh to five minutes in its own process, with at most three attempts per scheduled slot and 30-second/two-minute backoff. Idle clock checks do not scan sources. Homebrew upgrades rebuild agents using maintained command links. Explicit Cursor authorization enters the normal macOS prompt directly; unattended refresh still never opens Keychain.
- Align local freshness checks with the longest scheduled gap and retain the UTC incident date on legacy alerts without duplicate issues. Reports identify exact unallocated historical tokens and their recorded UTC date range.
- `pricing --usage` reads the same marked, read-only cache and linked Cursor history as ordinary reports when background refresh is enabled. Xiaomi MiMo model IDs now identify Xiaomi; their API-equivalent price remains unavailable without a public card entry.
- Homebrew updates explicitly refresh metadata before upgrading whereToken; a failed refresh stops the update instead of silently using a stale tap.
- Pages keeps its exact last verified snapshot while a newer hosted snapshot is pending, reporting a waiting state without publishing the pending data or falsely failing a normal midnight merge.
- A timed-out upload confirmed as stored remains pending until the hosted response proves GitHub verified the same snapshot, date and total; storage alone no longer reports publication.

## 0.7.15 — 2026-11-09 (Alpha)

- **Unattended Profile refresh cannot be held hostage by macOS Cursor Keychain prompts.** Some unsigned upgrades cause Security.framework to wait inside `SecItemCopyMatching` even when `kSecUseAuthenticationUIFail` was requested, leaving scheduled scans stalled for minutes. Both `profile refresh watch` and one-shot `profile refresh` now avoid OS Keychain unsealing for sealed Cursor sessions. They still scan local Cursor activity, all other sources and any plain Cursor session; previously verified Cursor account history is reused **only** when the same account has explicit recorded consent. This does not fabricate new Cursor account usage or discard old measurements. An explicit `cursor connect` or standalone `wheretoken scan` retains its original interactive authorization path. The rest of the v0.7.14 timed scheduler, cache, CPU and GitHub publishing changes remain intact.

## 0.7.14 — 2026-11-09 (Alpha)

- **Interactive reports no longer block on multi-gigabyte Cursor scans when macOS Profile auto-refresh is enabled.** Bare `wheretoken`, date queries, and their report filters read the latest normalized per-file local index checkpoints, in read-only mode, and explicitly mark the output as cached/not live. They preserve already-confirmed, account-linked Cursor history without treating unmeasured days as zero. An unavailable, corrupt, or empty cache falls back to the existing full scan instead of silently showing zero. `wheretoken scan`, the scan index writer, and the original publication/update pipeline are unchanged.
- **Fixed local refresh checks:** Profile refresh scans at 00:00, 10:30, and 17:00 owner-local time, plus one catch-up after a missed slot on login/wake. A rebootstrap within an already checked slot does not rescan. The launchd watcher sleeps between checks. The hosted verified-GitHub-wall publication path, coverage/regression gates, and midnight coalescing remain unchanged; only scan frequency is reduced. Below 1M total usage, one token is the smallest measurable 0.01-unit growth; from 1M, use 0.01M, and from 1B, use 0.01B. GitHub freshness alert issues include their UTC incident date and reuse the same-day issue instead of duplicating it.
- **Cursor local SQLite key-prefix queries now use the existing BINARY key index.** Case-sensitive `GLOB` replaces default `LIKE` for `composerData:*` and `bubbleId:*`; no tokens, model attribution rules, prompts, or history are modified. Tests pin the index-query plan and read-only cache/ledger behavior. This improves full scans as well as interactive fallback but does not claim to make a full 11 GB database parse instantaneous.

## 0.7.13 — 2026-11-08 (Alpha)

- **Single-day CLI queries:** `wheretoken YYYY-MM-DD` selects exactly one owner-local calendar date using the existing report-window path; `--json`, `--cursor`, and other report filters work as before. Invalid dates and conflicting date-range arguments fail with a usage error.
- **Model-vendor attribution:** Cursor remains the *tool* for Cursor requests. Recognizable third-party model IDs continue to count toward their actual vendors (e.g. Claude → Anthropic, GPT → OpenAI, Gemini → Google, Grok → xAI); Cursor's own Composer models are now credited to the Cursor model vendor. Auto/unknown routes remain unknown rather than being guessed.
- **No refresh or publishing-policy changes:** scheduler, background sync, GitHub Profile refresh, GitHub Pages mirroring, raw token accounting, and existing verified history are unchanged. Cursor's upstream personal usage endpoint limitations remain unresolved; this release does not claim to recover missing model metadata.
- CI and release build workflows use Go 1.26.10 as requested by `go.mod`: Linux CI and release use the runner toolchain; macOS/Windows CI explicitly select Go 1.26.10. This avoids attempted downloads of an older bootstrap toolchain and does not affect runtime behavior.

## 0.7.12 — 2026-11-05 (Alpha)

- **Terminal totals are adaptive again.** The human-readable CLI displays 1.00 B and above in billions with two decimal places, while smaller measured amounts remain in millions; machine-readable JSON values and unit contracts are unchanged. Missing token measurements remain unavailable, never zero.
- **Public wall publication uses raw growth rather than rounded display ticks.** Above 1B, a same-day change must reach 0.01B (10,000,000 tokens) since the last independently verified GitHub README wall; below 1B the raw threshold is 0.01M (10,000 tokens). A strictly later owner-local date still publishes without waiting for Token growth, subject to coverage and regression checks. Changes arising in the final four owner-local hours before midnight are coalesced into the date rollover instead of publishing twice. A pending old-day snapshot is not published by midnight maintenance ahead of the new-day client snapshot.
- **GitHub Pages `/profile/` now matches the verified README wall.** A hosted snapshot may replace the static fallback only when its revision, owner-local date and raw total match the independently verified wall; newer unverified projections cannot make the two surfaces disagree. The hourly freshness workflow mirrors the entire privacy-safe verified snapshot, manifest and preview SVGs to the static Pages fallback, then dispatches a Pages deployment if changed. The initial fallback was synchronized with the November 5 verified 19.65B wall.
- **Static macOS Go client and Fake-IP DNS:** the official CGO=0 binary now honors the macOS `/etc/resolver/wheretoken.plainlist.space` scoped nameserver specifically for hosted Profile-refresh requests. This avoids the Clash/TUN Fake-IP trap where native macOS apps resolve the real host but the pure-Go resolver sees an unreachable synthetic IP. Other domains, custom hosted URLs and TLS hostname verification are unchanged. The behavior is tested on a real macOS static-Go build.
- Regression coverage includes raw 0.01B boundaries, the 20:00 midnight-merge boundary, no duplicate stale-midnight publication, server-side MySQL integration, and public-profile Chromium browser tests. The hosted server must also run the updated binary for these publication rules to take effect; upgrading only the CLI is insufficient. No stored usage records or Cursor account authorizations are modified by this release.
- **Still unresolved upstream:** Cursor's undocumented personal account Billing V2 API may return `missing_team_id` with no available team; previously verified Cursor history remains visible but new account tokens are not invented or described as freshly synced.


## 0.7.11 — 2026-11-03 (Alpha)

- **Cursor account history no longer disappears when the upstream API fails.** For a history explicitly linked to the authenticated account via `wheretoken cursor connect`, the CLI can render its verified, retained per-day token total without treating missing remote dates as measured zero. Local request/turn counts stay available and local `tokenCount` is not added a second time. Unbound or declined legacy history is never silently attributed to a new account. Repeated scans preserve historical values and an offline report does not unlock macOS Keychain or make cloud calls.
- Added a guarded fallback from Cursor's legacy `GetFilteredUsageEvents` response to its private Billing V2 query. Billing V2 is **undocumented and unreliable**: when it responds with `availability: missing_team_id`, the client only attempts to resolve a unique team belonging to the active account; it never guesses `teamId=0`, silently changes account scope, or treats an empty team list as valid. A valid response must have a complete, bounded cursor-page chain and consistent per-item token meters before the month is saved. Older verified snapshot dates remain protected and already-confirmed monthly windows can be reused.
- **Known limitation, not a live-sync restoration:** On the maintainer's personal Cursor account, the current Billing V2 API returns `missing_team_id`, while the authenticated team lookup reports zero teams. New account usage cannot presently be refreshed. whereToken therefore displays the last verified account history with an explicit `ENDPOINT_UNAVAILABLE` note; it must not claim current-day completeness. This release is a historical-ledger and reporting regression fix, **not** evidence that every macOS/Windows/Linux login can collect fresh Cursor tokens. Developer ID signing is still absent, unsigned macOS upgrades can prompt again, sealed Windows DPAPI remains experimental, and sealed Linux sessions are unsupported.
- Recoverable Cursor pagination/schema errors now preserve a safe reason and incomplete-window dates instead of masking them as zero or generic success; failures remain partial. The profile-refresh and local dashboard retain the already verified account totals instead of dropping them on transient API failure. No secrets or raw upstream response bodies are logged.

## 0.7.10 — 2026-11-03 (Alpha)

- Restored Cursor account token tracking for a sealed macOS session. `wheretoken cursor connect` is the explicit way to read a sealed Cursor session. The default scan still leaves `cursor-safe-storage` unread and does not send that envelope. After connect, macOS asks once through Security.framework in this process, then hourly scans of that same binary use no dialog. Windows sealed unwrap uses the account DPAPI secret already stored for Cursor and is experimental: a real Windows login has not been accepted, so it is not full support. Linux sealed sessions stay unavailable. Disconnect deletes the choice and stops later reads. It does not remove an allow the operating system already stored for this binary. Users do not create a certificate, and the install does not grant `/usr/bin/security` access to Cursor's item. An unsigned upgrade can ask again. A Developer ID build with the same team identifier keeps the grant. A Cursor observation stored before an account subject was recorded is not claimed by the first account that connects, and that history is not overwritten or merged. In a terminal, `cursor connect` shows that history and asks once. `yes` binds the current account and continues the filtered collection. `no` keeps the old history separate from later observations for that account. A normal scan still does not ask and does not claim it. A first allow on a clean login keychain, with no leftover Bridge, `/usr/bin/security`, or test ACL, has not been recorded for this release. The filtered usage call is the logged-in session endpoint, not a public personal-token API.
- Account tokens come from `GetFilteredUsageEvents`, one UTC month at a time, deduped by request id. The first scan can walk the whole lookback. A later scan requests months that are not already stored as a finished filtered window, plus the open month and the month before it. A retained snapshot's first and last day does not count as a finished window. A short or unfinished page is not replaced by the aggregated total. Aggregated usage is only the fallback when every filtered window is missing. A finished window updates only its own days. A verified day before the new lookback stays. A calendar day with no stored components is not filled in. One failed window does not erase the others and does not mark the whole lookback finished. Each successful window keeps a desensitized count audit. The window that ends on the current UTC day is marked open. A window that was never audited stays missing, and that missing check is not stored as zero. A 429 leaves the previous verified days of that window in place; the next scan requests the window again. A missing `tokenCount` is not shown as `0.00 M`. A failed account fetch still leaves a retained observation in place.
- A session stored as one JSON string, including a WorkOS `user id::JWT`, is still sent as the bearer. A sealed envelope stays unread.
- A sealed Cursor fetch leaves other measured agents publishable. A held account observation stays on the wall as partial coverage and does not freeze the refresh on `BLOCKED_DATA`. The dashboard labels a degraded row with requests and no tokens as 不可用. Zero-config Cursor data is local request and turn activity.
- `wheretoken --json` keeps `total` as an integer. `tokens_known` and `coverage` say whether that integer is a measurement. Unavailable Cursor tokens stay `tokens_known: false` and `coverage: "unavailable"`; a measured zero stays `0` with `tokens_known: true`. `profile validate --production` follows the same split as refresh: an unmeasured Cursor gap does not block Grok or Codex, and a snapshot with no credible token total still fails. The 工具 × 厂家 table uses that quality instead of printing a degraded zero as `0.00 M`. `/oauth/token` runs only when the stored refresh JWT payload type is `refresh_token`. A different session JWT is not posted.

## 0.7.9 — 2026-10-27 (Alpha)

- The public sync route ignores client correction headers and does not attach an in-memory permit. A device bearer cannot publish a lower total by naming the drop. A stored `corr:` retry tag is not replayed as authorization. Upward publication is unchanged. The local ledger still records a correction permit and does not clear it on an ordinary verified, cooldown, or pending result.
- Same-day skip text names the reason. It no longer says the gate is a fixed 0.01 M. The gate is still a visible two-decimal change, then one hour since the verified wall. A failed GitHub publish of an accepted upward snapshot still retries without that gate.
- The hourly profile freshness check opens one GitHub issue when the public wall is stale or the check itself fails, and closes that issue after a later success. It does not comment on every failure. Open-issue lookup matches the title exactly and does not use GitHub search. A classify step that fails before it writes a class still opens that alert. A separate local check can tell a stale wall, an offline Mac, a stuck publisher, and a silent Actions schedule apart.

## 0.7.8 — 2026-10-27 (Alpha)

- Confirmed usage is stored in a durable ledger outside the scan cache. Deleting a parsed source file or running `wheretoken rebuild` does not drop those facts. Account API rows stay out of that ledger so they are not added on top of a source the API already reported. A lower stored count is a versioned correction with a reason, and the same correction does not apply twice. The net drop is one publication permit. An ordinary scan does not grant it, and the wall accepts that lower total only when the drop matches the permit. `profile refresh doctor` prints `ledger_facts`, `ledger_tokens`, and `ledger_import_gaps`.
- The public profile page defaults to English. `?lang=en` or `?lang=zh-CN` selects the page language, and an explicit switch is remembered in the browser. The GitHub README SVG stays English. A color choice on that page is a browser preview. Opening the local dashboard is a separate confirmation and does not publish.
- A Codex rollout this machine already parsed stays in the scan after Codex deletes the jsonl, so a published total is not forgotten while the scan cache still exists. The durable ledger is what survives `wheretoken rebuild`. A lower total is `BLOCKED_REGRESSION` and does not publish on a new date. Same-day publication follows the visible two-decimal total, then one hour since the verified wall. `profile refresh watch` wakes hourly and at local midnight. A failed GitHub publish retries about hourly and is not cancelled by the same-day gate. `profile refresh doctor` and `repair` check the launchd job; `status` exits non-zero when that job is dead or the last result is blocked. An hourly health agent reloads a missing job and does not scan.
- Each public agent is labeled fresh, retained, partial, or unavailable. A retained account observation shows the window it was measured on. The page header stays the snapshot time and is not that observation's date.

## 0.7.7 — 2026-09-26 (Alpha)

- Unified verified GitHub wall publication state and automatic refresh scheduling. The watermark is the last README and SVG pair that was read back and matched. A hosted PUT accepts a snapshot and does not by itself publish. Usage growth still publishes at 10,000 raw tokens and one hour since that verified publication. A strictly later owner-local calendar date publishes without waiting out that usage cooldown, including when the total did not grow. `profile refresh watch` still checks about every 15 minutes and also wakes at the next owner-local midnight. A failed theme publish of the same usage snapshot is retried with the requested palette. Automatic publication stays opt-in. This stays 0.7.7. The watermark change is a publication-behavior change on the existing 0.7.x line: an accepted hosted snapshot is not a verified wall. The release checklist ships 0.7.x patches until a minor bump is requested.
- The hosted migration adds nullable verified identity and one pending publication. It copies the raw total and local date only when the applied README snapshot is still the accepted projection and the JSON total is present. Unknown totals stay NULL. A newer accepted snapshot is not copied into the verified columns. The statements are additive and can be run again.

## 0.7.6 — 2026-09-25 (Alpha)

- `wheretoken profile refresh on` enables the sanitized public snapshot and, on macOS, installs a user launchd agent that runs `profile refresh watch --quiet`. The switch file is flushed with `enabled` true before that agent is bootstrapped, so the first `on` cannot start a watch that exits while the file is still missing. If bootstrap fails, the switch stays on and `status` can show `scheduler=dead`; a later `on` bootstraps again. `off` turns the switch off and uninstalls that agent. Linux and Windows do not install a background agent. The default install and a plain `wheretoken` report do not upload. The bare `profile refresh` command is still one explicit PUT when the switch is off, and launchd does not run that bare command. A powered-off Mac does not publish; catch-up is the next wake of `watch`, or RunAtLoad after a graphical login. SSH without a GUI session leaves `scheduler=dead`.
- The refresh gate is 10,000 raw tokens, or a strictly later local calendar day whose total is at least the last accepted total, and always at least one hour since `freshness.updated_at`. A missing `updated_at` is not an elapsed hour. An earlier local date is not a rollover. A smaller total is not published. Missing totals stay unavailable.
- The GitHub README no longer waits for a palette publish. The first write uses the verified palette or newsprint. Same-day updates still wait 30 minutes, then 100,000 tokens or 6 hours. A strictly later `as_of_date` does not wait. A failed README write leaves the projection in place and retries on the hosted process without another PUT. A later same-day PUT that coalesces does not clear that failure while the accepted snapshot is still ahead of the applied README; the retry publishes the newest accepted snapshot. A remote README conflict on that usage write does not mark the README applied or the theme published. `wheretoken serve`'s 15-minute full sync is unchanged. The hosted migration is not live on wheretoken.plainlist.space until that binary is deployed.

## 0.7.5 — 2026-09-24 (Alpha)

- Public profile theme choices stay a preview (`预览中`). Publishing is the separate action `发布到 GitHub 主页`, confirmed once as `将 Cobalt 应用到 github.com/<login>`. Cobalt and Magenta heatmap cells use the same light and dark palette tokens as the README SVGs, including empty cells. Newsprint keeps its paper material.
- A public sync keeps the current projection when the new snapshot has weaker coverage or drops a provider that previously had measured tokens. A palette publish aborts unless both rendered previews match the requested palette, and it does not treat a stored palette as published while the GitHub files still show another theme. Partial coverage stays labeled partial, including a provider whose account API failed.
- The public profile shows `登录并应用到我的 GitHub 主页` under the palette before login. Profile script URLs carry a content hash so a cached `profile.js` cannot leave that control hidden. The hosted README alt is rewritten from the same sanitized snapshot as the preview. GitHub OAuth tries another verified `github.com` address when the DNS address does not connect.
- The public profile shell can replace its committed snapshot with a hosted projection after `wheretoken sync` or a paired scan. `wheretoken serve` repeats that sync every 15 minutes. The page labels hosted, committed, and unavailable data separately. Palette confirmation on the public page publishes through a server-side GitHub App; the browser does not receive a GitHub write token. README images stay static and change only on an explicit theme confirmation or a coalesced usage update. The product repository is not the live database. Local `profile publish` remains the fallback.

## 0.7.4 — 2026-09-23 (Alpha)

- Public Profile hands the selected Cobalt, Magenta, or Newsprint color to My Token on this computer. `发布到我的 GitHub 主页` shows the two-repository preflight and pushes only after an explicit confirmation. `仅保存本机` still writes only the local owner file and bundle. Publishing uses the existing `gh` login and a configured checkout; it does not add a hosted write token. The GitHub profile README stays a static SVG, and the live Newsprint light stays on the linked public page.
- Newsprint on the public page is shaded in the browser from the scanned Paper001 height field: WebGL2 normals, roughness, and a broad window. The static JPEG remains the fallback. A fine pointer eases the light; reduced motion and touch keep it fixed.
- Public Profile palette stays separate from the dashboard glaze. `wheretoken profile palette` saves `cobalt` / `magenta` / `newsprint`. `profile build` and `profile publish` write that default into `presentation.json` and both preview SVGs. A visitor override stays in the browser. `snapshot_id` stays data-only.
- Fix: Windows Command Prompt installer exports PATH to the calling `cmd.exe` (`setlocal` no longer rolls it back), so `wheretoken` works in the same window after the README one-liner
- Windows PowerShell installer detects WOW64 (`PROCESSOR_ARCHITEW6432`), fails clearly on download errors instead of falling back to `go install`, and does not `exit` the `irm | iex` host
- README: one-command install, then `wheretoken` in the same terminal. Command Prompt uses `call` and a quoted `%TEMP%` path
- Tests: same-shell CMD and PowerShell installer smoke on `windows-latest`

## 0.7.3 — 2026-09-14 (Alpha)

- Public profile schema 2: per-source `coverage` (tokens/requests/token_source/window/reason) and activity series with an explicit `metric` (`tokens` | `requests`). Missing token ledgers stay unavailable (`—`), never `available` `0`
- Cursor account pagination is atomic: a failed or truncated filtered response is discarded, a complete aggregate fallback may recover it, and a successful empty response remains an authoritative measured zero
- `wheretoken profile validate --production` fails when a cloud-enriched source still has requests but skipped account usage; `--allow-partial` is required to publish that snapshot. Real profiles must be built without `--offline`
- Live page: tokens tracked hero, Tokens/Requests switch, ranked breakdown, source coverage panel, 30-day trend, discrete heatmap, and no All-series fallback when a selected agent has no token wall
- Preview SVGs use the same light/dark tokens. v1 snapshots still validate

## 0.7.2 — 2026-09-14 (Alpha)

- New command: `wheretoken profile build <dir>` writes one sanitized public-profile bundle—schema-versioned JSON, independent GitHub light/dark SVG previews, and an offline-static interactive page with range, breakdown, filter, theme, keyboard tooltip, reduced-motion, and mobile support. Models and API-equivalent cost remain explicit opt-ins
- `wheretoken profile validate` now executes the embedded Draft 2020-12 JSON Schema before semantic and privacy checks. Nested unknown properties, missing required fields, invalid enums/types, tampered snapshot IDs, unsafe owners, raw sources, and unresolved model names are rejected or allowlisted
- Public artifacts have explicit provenance: synthetic documentation data is served only at `/profile-demo/`; Pages publishes `/profile/` only from the maintainer's committed `local_sanitized_snapshot` bundle and never falls back to demo data. A deterministic snapshot ID drives GitHub Camo cache-busting and ties JSON, manifest, previews, and the live page together
- CLI report, dashboard, cards, and public profiles now use the same merged request calendar. Cross-midnight complementary rows, overlapping stream rows, and placeholder/final pairs preserve totals while assigning the complete request to its latest local date
- Fixes from the independent release gate: empty `--include-cost` snapshots stay unavailable instead of failing or showing `$0`; cost metadata uses contributing vendors' verification dates; compatibility cards keep top three agents plus aggregated Rest; activity intensity continues to use full history

## 0.7.1 — 2026-09-13 (Alpha)

- New command: `wheretoken card <path.svg>` writes a local 800×576 Vibe Coding Wall SVG for a GitHub Profile README (all-time tokens, last 53 weeks, streaks, API-equivalent cost, Monday-first 53×7 wall). Allowed flags: `--help` / `--version`, `--offline`, `--quiet`/`-q`, `--home`. An empty ledger still writes an honest SVG (exit 0). Unknown tool ids render as Other. Missing usage is —, never `$0`

## 0.7.0 — 2026-09-06 (Alpha)

- Hosted Web: GitHub OAuth (PKCE S256, no extra scopes), signed-in sessions, device pairing, and privacy-safe daily×model sync. The CLI `wheretoken login` pairs, stores the device token in macOS Keychain (file fallback elsewhere), then runs the first sync automatically (`--no-sync` opt-out)
- Hosted dashboard reuses the local `wheretoken serve` kiln UI (forge / rail / KilnKid / KPI 2×5 / tables / themes). Empty hosted states stay honest (no local “cold kiln” copy, no sample JSON). Account menu + Settings cover identity, appearance, devices, sync/privacy, and danger actions (delete synced data / delete account) without fake Auto Sync / Sync now controls
- Sync contract: `account_global` sources REPLACE (Cursor cloud is one ledger, not N devices); `device_local` sources SUM. Serialized batches reject prompts, paths, credentials, and unknown fields. `devices.client_version` is VARCHAR(64) so Go pseudo-versions pair under MySQL 5.7 STRICT_TRANS_TABLES
- CLI report footer `Web:` now points at https://wheretoken.plainlist.space. `--help` and the local `serve` banner keep the project site (https://rainhuang0220.github.io/whereToken/). The project site gains an Open Web App CTA
- Production: `wheretoken.plainlist.space` SPA + `/api` → `wheretoken-hosted` on loopback. Neighbors (Foreshadow / PlainList / kiln) untouched

## 0.6.4 — 2026-09-04 (Alpha)

- Fix: the CLI 2×5 report now ends with **用户画像**, matching the v0.6.0 product definition the web dashboard already shipped. v0.6.0 wired the deterministic portrait only into the summary JSON (`scan.buildSummaryJSON`); the terminal renderer kept the pre-v0.6.0 rank cell, so release binaries still printed 排名 + a 社区排名暂不可用 footnote. `report.Snapshot` gains a `Portrait` field fed by the same `profile.Evaluate` engine (seeded by the anonymous install id; windowed reports profile the window) — no second portrait implementation
- Fix: the default report drops the community-rank footnote entirely. Community rank stays available in `wheretoken community` and the `--json` community block; `--rank` is still accepted for compatibility
- CLI: the headline 估价 KPI renders 2-decimal with thousands separators ($3,670.69). Detail rows, notes, `--json`, and `pricing --usage` keep micro precision; the cost math is untouched
- Tests: semantic guards pin the terminal report — 用户画像 present, 排名 / 社区排名暂不可用 absent across default, today, 7d/30d, custom range, scoped, no-data, ASCII, and narrow widths. `scripts/verify-cli.sh` asserted the *old* rank cell before; it now asserts the portrait and rejects rank, and docs/releasing.md dogfood gained the same packaged-binary KPI assertions

## 0.6.3 — 2026-09-04 (Alpha)

- Revert the GitHub Pages custom-domain cutover: the project site stays at `https://rainhuang0220.github.io/whereToken/` and the demo at `/whereToken/demo/` again (the domain-root demo base had broken the demo on the old URL). `wheretoken.plainlist.space` is a separate nginx host reserved for a possible future hosted app, not GitHub Pages
- CLI footer and `serve` output again point at the GitHub Pages project site

## 0.6.2 — 2026-09-04 (Alpha)

- Fix: `serve` releases the scan-in-progress flag before writing the response, so a fast follow-up refresh no longer races into a spurious 煅烧进行中 (409)
- Fix: community config reads/writes are serialized — concurrent dashboard toggles could fail on Windows where a rename cannot replace an open file
- Tests: install-id path assertions follow the platform config dir (XDG / AppData) instead of assuming a unix layout

## 0.6.1 — 2026-09-04 (Alpha)

- Production domain: the public site moves to https://wheretoken.plainlist.space (GitHub Pages custom domain). The CLI report footer and `serve` output print it; the demo lives at /demo/ and the old github.io project URL redirects once the domain is active
- Distribution: the in-repo Homebrew formula and the `rainhuang0220/homebrew-wheretoken` tap leave v0.3.0 and track the current release; a version-consistency test pins Formula / npm / site metadata to the CHANGELOG so they cannot silently drift again
- npm wrapper: metadata aligned to the CLI version and marked experimental — it is not published to the npm registry and is not the primary install channel; Homebrew, the install scripts, and `wheretoken update` are
- Site: version-free Download button (href already tracks releases/latest), canonical/og metadata, and refreshed dashboard + CLI screenshots rendered from synthetic demo data
- docs: new docs/releasing.md checklist covering gates, tag, goreleaser, Formula/tap/npm bumps, Pages smoke, and release-binary dogfood

## 0.6.0 — 2026-09-04 (Alpha)

- Model-level pricing: usage and API-equivalent cost aggregate per (vendor, normalized model). `/api/summary` gains `by_model` with per-category unit prices (USD per 1M tokens, `null` = unlisted); the dashboard 估价 cell opens a per-vendor per-model estimate detail modal with a TOTAL row; pricing resolution is memoized per vendor/model/day
- Price: version-first model ids (Cursor's `claude-4.6-opus-high-thinking`, `claude-4.5-sonnet`, `gpt-5-high`) normalize to the family-first card rows and trailing effort/thinking suffixes are stripped, so Cursor usage prices against the Opus / Sonnet / GPT cards instead of falling through unmatched. A pinned regression ledger (3.6B synthetic tokens) computes $14,190.50, not ~$6; on real data the maintainer's ~7.9B-token Cursor ledger moved from $6.90 to $864.00. Raw ids stay on events for drill display
- Cursor observed spend stays unavailable: the usage-events API exposes token columns but no spend field, so the Cursor estimate remains API-equivalent list cost only (docs/cost.md)
- Cursor scan performance: `loadBubbles` decodes one JSON array per row with a SQL-side bubble-type filter instead of eight `json_extract` calls per blob, and the local sqlite rides `index.LoadOrReplay` so warm scans skip unchanged blobs. API pages stay sequential (rate-limited)
- Dashboard: the KPI readout is a fixed 2×5 grid — 总用量 / 命中率 / 最长连烧 / 当日用量 / 估价 over 当前连烧 / 请求 / 用户回合 / 单日最高 / 用户画像. 估价 shows the 2-decimal period total with an API-equivalent tooltip
- Dashboard: 用户画像 is a deterministic local usage portrait (`internal/profile`): eight bucketed trait dimensions (intensity / cost / model+vendor diversity / cache reuse / consistency / burstiness / concentration) and a ~200-phrase Chinese bank, seeded by the anonymous local install id (community participant_id when present, else `~/.config/wheretoken/install-id`, UUIDv4, 0600). No LLM, no network, no PII in the seed; bucket-based selection keeps small fluctuations from rewording. No records is `—`, under 100k window tokens is `数据不足`
- Dashboard: the rank insight line leaves the summary payload; the community package, `wheretoken community`, and the JSON field are untouched
- New CLI: `wheretoken pricing --usage` prices the local ledger per model against the same public card — per-category tokens and unit rates, unavailable components stay `—`, TOTAL matches the dashboard 估价. Takes the report window flags (`--today` / `--since` / `--from` / `--to`) and `--offline`; `--json` adds an additive `usage` block
- CLI: the report footer prints `Web: https://rainhuang0220.github.io/whereToken/` (human output only); `serve` prints the Local dashboard URL plus the Public site with a privacy note (公网仅展示公开/演示数据，本地账本不会因此上传。)
- Calendar stats expose today's totals (`TodayTotal`) for the 当日用量 cell

## 0.5.0 — 2026-09-01 (Alpha)

- Dashboard: the KPI row is a fixed 2×4 grid again; the fourth column is 估价 over 用量评价. 用量评价 is a local, deterministic profile of the selected period (高强度使用 / 成本偏高 / 多模型探索 / 单模型集中 / 高缓存复用 / 稳定使用 / 轻量使用) with a one-line reason; empty data is — and too little data is 暂无评价, never 轻量使用. It follows the selected period and rides the summary payload (`evaluation`)
- Dashboard: the Community Rank cell leaves the KPI row (no public rank backend exists to back a podium). The community package, `wheretoken community`, and the rank insight line stay
- New command: `wheretoken pricing` prints the built-in price card the estimator actually uses — per-vendor rows with input / cache-read / cache-write / output rates, the official source page, and the maintainer verification date. `--vendor` / `--model` filter (model match uses the calculator's normalization), `--json` emits a stable schema. Unlisted components are `—` / `null` (never `$0`); card-listed free cache write is `$0.00 限免` / `cache_create_free`. Report-only flags are rejected
- Price card gains provenance metadata (`price.Sources`); docs/cost.md lists every official source with verification dates and the pricing command
- Demo payloads regenerate through the real pipeline, so the public demo's 用量评价 is computed by the evaluator

## 0.4.6 — 2026-08-31 (Alpha)

- ZCode (Z.ai ADE) adapter: `~/.zcode/cli/db/db.sqlite` `model_usage` rows, cache/reasoning-inclusive buckets split out, `computed_total_tokens` disambiguation, legacy schema without the column still counts
- Price: DeepSeek v4-flash / v4-pro at the public peak list; Z.ai `glm-4.5-air` / `glm-4.5-x` / `glm-4.5-airx` / `glm-4.7-flashx` rows; Z.ai cache write is listed free and bills $0 instead of going unavailable
- Dashboard: empty scan renders 合计/峰值/当日/单日最高 as — (never a fake 0.00 M), the no-ledger hint no longer lists a stale tool subset, quality captions stop wrapping
- Dashboard: period switch during the first load no longer dead-ends on 尚未扫描; a failed refetch keeps the old period highlighted; malformed scan-stream frames are skipped
- Codex keeps scanning sibling rollouts when one file fails
- Scan/index errors no longer embed filesystem paths
- ZCode still reports usage when the session table loses workspace columns, `turn_id` is absent, or `model_usage` ids are NULL
- Provider API numeric strings parse strictly: no partial prefixes, scientific notation counts

- OpenClaw honors `OPENCLAW_STATE_DIR` / `OPENCLAW_HOME`, skips `identity/`, and does not parse `.zst` delete archives as JSONL
- Same-size JSONL rewrite with a pending tail is a full rescan. Oversize incomplete lines no longer grow the read buffer to EOF. Complementary RequestID merge keeps the dated timestamp
- CLI ranked 估价 marks 部分; `$0*` never appears in the KPI. Unconfigured rank footnotes 「未配置远程服务」. Dashboard unavailable rank no longer pretends you are on a worldwide board
- Price: drop invented `haiku-4`; price official `grok-build-0.1` and Z.ai GLM 5.x / 4.7 list rows
- Kilo Code leftover VS Code `ui_messages.json` plus CLI `kilo.db` (`message.data.tokens`). OpenCode is not pointed at `kilo/`
- Gemini CLI folds `tokens.thoughts` into Output (official `total` and Gemini output billing). Reasoning is still stored and not added twice
- Dashboard KPI uses 不可用 / — for absent usage and a missing day, never a fake `0.00 M`. Rank hides a podium when `participants` < 20 even if display is only `#1`

## 0.4.5 — 2026-08-20 (Alpha)

- Gemini CLI reads official session `tokens` (`~/.gemini/tmp/*/chats/`). Qwen Code reads `~/.qwen/usage/token-usage-*.jsonl`. Cline and Roo Code read VS Code-family `ui_messages.json` metrics only
- `adapter.Caps` / `Probe` distinguish discovery from usage. Global class table: `docs/provider-matrix.md`
- Negative token fields are dropped in `metric.Aggregate`; huge sums saturate instead of wrapping
- Gemini/Qwen/DashScope context-tiered list prices stay unpriced (no guessed tier). Flat Kimi K3/K2.7/K2.5 and Gemini Flash/Lite list rows are priced
- Incremental parse errors still emit cached events (`index.Forward`). Kimi honors `KIMI_CODE_HOME` and skips session-scoped cumulative `usage.record` rows
- Codex reads `cache_write_input_tokens`. Gemini walks subagent `chats/<parent>/` files and honors `GEMINI_CLI_HOME`. Qwen honors `QWEN_HOME` / `QWEN_RUNTIME_DIR`
- `--tool` completions follow `adapter.Catalog`

## 0.4.4 — 2026-08-20 (Alpha)

- OpenClaw counts `/reset` and `/delete` session transcripts (`*.jsonl.reset.*`, `*.jsonl.deleted.*`). A rename no longer drops historical tokens. Trajectory `data.usage` is a fallback only when that session has no transcript; prompts stay off the event. Compaction `*.checkpoint.*` is skipped
- Incremental JSONL parse errors keep the cached events for that file (append-only totals must not collapse). A today/7d window no longer marks last week's OpenClaw as 数据不可用
- Trae `--offline` with local sessions is skipped-cloud (degraded), not a silent empty ledger. Credit-account `empty_result` is unavailable, not 0. CLI/JSON print `不可用` for an absent/empty degraded tool instead of `0.00 M`
- Cost: `chatgpt-4o` does not inherit `gpt-4o`. A missing cache-write list rate is unavailable, not a `$0` complete bill
- Adapter labels/IDs live in `adapter.Catalog` so doctor/`--tool` do not need a third copy
- Completions offer `doctor --no-community`. Man page: unavailable rank is not `#0`. `verify-cli.sh` rejects `$0.00`, empty-home `#0`/`$0.00`, and `doctor --no-community` / `DO_NOT_TRACK=1`
- `verify-cli.sh` requires 估价/排名, rejects `#0` / `rank: 0`, and checks `--no-community`
- `--help` / man: `--rank all` is uploaded days, not kiln 全部
- 用量说明 drops a Community Rank podium when N is below 20 (`#1 / 3` cannot appear)
- README says Rank 累计 is uploaded days, not kiln 全部; `DO_NOT_TRACK=1` is listed next to community off
- Man page documents `doctor` Community Rank (no upload) and `DO_NOT_TRACK`
- Claude Code skips `feedback-bundles/` (full transcripts) and `stats-cache.json`
- All-time 用量说明 uses 累计 rank (uploaded days), not today's podium. The 累计 control says it is not kiln 全部
- `DO_NOT_TRACK=1` (also true/on/yes) turns Community Rank off the same way as `WHERETOKEN_COMMUNITY=off`; empty and `0` do not
- OpenClaw skips the per-agent runtime SQLite dir (`agent/`); JSONL archives still count
- SanitizeStanding and dashboard rankCaption hide `#n / m` when m < 20 so a remote payload cannot show a three-person podium
- xAI `grok-4` / `grok-4-fast` / `grok-4-latest` stay unpriced; prefix match treats `-`, `.`, or a following digit as a different model id
- Community Rank leave drops the participant's rate-limit hits and does not write an `opted_out` tombstone. Local leave invalidates the rank cache
- Community Rank CLI/dashboard copy: not a global / worldwide / all-AI-users rank; estimated cost is not a subscription bill
- `GET /api/summary` no longer uploads Community Rank. `serve --no-community` forbids dashboard join/leave and does not mint `community.json`
- `--json` and `/api/community` omit `$0.0000` and sanitize `#0`. Rank upload rejects an `estimated_cost_usd` that formats as `$0.0000`. Non-ok standing never keeps a podium. Dashboard `?since=today` is the local calendar day
- Community Rank `community.json` tests use testhome XDGConfig vs AppData (Unix and Windows); the man page names both defaults
- Community Rank leave of an unknown UUID matches never-seen (no `opted_out` oracle). Empty `ipHit` keys are evicted
- GET `/rank` after leave matches a never-seen UUID. Unconfigured `/api/community` stays disabled
- `community off` and dashboard 退出社区 stay enabled if remote leave fails. `o4-mini` uses the standard list ($1.10 / $0.275 / $4.40), not Batch/Flex
- Dashboard fifth cell keeps 估价 over 排名 and always shows the Community Rank footnote
- Dashboard complete 估价 footnotes that it is not a bill. `FormatUSD` omits `$0.0000` when a price is unavailable
- Dashboard treats `$0.0000` as unknown. Cost rank scores round to µUSD. Rank GET is rate-limited
- Cost footnotes skip a blank/zero bill when the priced amount rounds under `$0.0001`
- 用量说明 uses the same cost formatter as the KPI (sub-cent rounding to `$0.0000` is omitted)
- CLI tool/vendor/model rankings print 估价 (`—` when unpriced). Narrow terminals drop that column first
- 工具 × 厂家 prints 估价; a partial slice with no priced dollars omits `cost_usd` instead of `$0.0000`. Rank HTTP sanitizes `#0` before encode
- Session and workspace drill print 估价 the same way as models (`—` when unpriced). 用量说明 names a real Community Rank place, never `#0`
- Community Rank client accepts only http(s) URLs, refuses redirects, and rate-limits the fake rank server by connection IP
- `wheretoken doctor` reports Community Rank configuration without uploading; `--help` says so
- Sub-cent estimates that round to `$0.0000` are omitted; ApplyWindow clones Community Rank
- `--width` drops 估价 before 回合/请求
- Dashboard copies the last scan under the mutex so 刷新 and 退出社区 cannot tear Community
- `serve --no-community` skips rank Sync even when `WHERETOKEN_COMMUNITY_URL` is set
- Windowed observatory insights no longer paste today's Community Rank onto a 7d/today total
- `--json` sanitizes Community Rank so `status=ok` never ships with `rank: 0`
- Drill sessions fold into `(其余)` after 40 rows; `--offline` also skips community upload
- Vendor-axis workspace drill keeps user turns; 用量说明 is Chinese and notes it is window-all, not the kiln axis
- Unconfigured Community Rank no longer looks opted-in on the dashboard
- Hyphenated Anthropic ids (`claude-opus-4-6`) use the current Opus card, not retired Opus 4
- `wheretoken serve --no-community` actually disables rank upload; rank HTTP rejects dates outside a ±2 day window
- Community status redacts the participant UUID; leave is rate-limited
- Dashboard fifth column keeps 估价 over 排名 in one cell on narrow layouts
- Drill JSON omits `cost_usd` when a slice has no list price; usage insights skip unlabeled model/session buckets
- Estimated API-equivalent cost stays in the CLI/dashboard fifth column (row 1); unknown prices stay `—`, never `$0`
- Community Rank (row 2): anonymous daily totals, Today/All, competition ranking, `#n / N`; not a global / worldwide / all-AI-users rank
- `wheretoken community status|on|off|serve`, `--rank`, `--no-community`, `WHERETOKEN_COMMUNITY_URL`
- Privacy docs: local-first remains the core; no public `WHERETOKEN_COMMUNITY_URL` (remote deploy blocker); rank uploads aggregates only; estimated cost is API-equivalent, missing ≠ zero (`docs/community.md`)

## 0.4.3 — 2026-08-19 (Alpha)

- Windows cmd one-line install: `curl.exe -fsSL -o %TEMP%\wt-install.cmd …/install.cmd && %TEMP%\wt-install.cmd`
- `wheretoken update` / `uninstall` replace or remove a running Windows `.exe`

## 0.4.2 — 2026-08-19 (Alpha)

- OpenClaw session JSONL is re-read: an earlier empty index cache no longer sticks at 0
- Trae CN login is read from the encrypted `storage.json` blob (same format Trae uses). Missing `trae-jwt-token` is no longer treated as logged out

## 0.4.1 — 2026-08-19 (Alpha)

- Estimated API-equivalent cost (`docs/cost.md`): unknown prices stay unavailable, never `$0`
- Price card matches public 2026-08-19 list pages (retired Opus 4 / 4.1, GPT-5.6 cache writes, xAI short-context only)
- MiniMax Agent local ledger (`~/.minimax/v2/sqlite/runtime-state.sqlite` `local_runtime_token_usage`)
- OpenClaw session JSONL (`~/.openclaw/agents/*/sessions/*.jsonl`; not trajectories)
- MiniMax M2.1 / M2.5 / M2.7 pay-as-you-go list prices; M3 stays unavailable (context-tiered)
- Vendor-axis session drill keeps user turns; model drill prints server cost_usd
- OpenClaw top-level numeric timestamps still count; MiniMax NULL model rows no longer abort the ledger
- MiniMax sqlite replay stays unchanged; OpenClaw JSONL appends incrementally and truncations rescan
- Deterministic usage insights on the observatory payload and dashboard
- Dashboard period clicks ignore stale `/api/summary` replies
- README no longer claims the product does not estimate cost

## 0.4.0 — 2026-08-19 (Alpha)

- `wheretoken update` replaces this binary with the latest GitHub Release (`brew upgrade` when Homebrew owns it)
- `wheretoken uninstall` removes this binary (`brew uninstall` when Homebrew owns it)
- Incremental JSONL stores the last consumed newline offset, so an unfinished last line is reread when the writer finishes it
- Incremental JSONL scan (path / size / mtime / inode / offset). Truncation or a replaced file is a full rescan of that source
- `wheretoken rebuild` deletes `~/.cache/wheretoken/index.v1.db` and reads agent data again
- Scan stderr names each source `full` / `incremental` / `unchanged`
- `--since 7d`, `--from`, `--to` (local timezone). Dashboard: 今日 / 7 天 / 30 天 / 全部, plus 较上期
- Token accounting and adapter map: `docs/token-accounting.md`. Events carry `derivation`. Observatory JSON has `why`
- `docs/data-sources.md` is the adapter contract; machine snapshots moved to `docs/data-sources/fixtures.md`
- `docs/adding-an-adapter.md` and complementary Claude merge tests (missing fields cannot wipe a sibling column)
- `wheretoken doctor` and `sources` report detect / usage / quality from the same scan
- Dashboard shows 完整 / 降级 / 估算 / 数据不可用 and does not present absent usage as 0.00 M
- README frames whereToken as local-first usage observability: why it exists, how agents are normalized, missing data is not zero
- `verify-cli.sh` looks for the `--offline` banner in the whole table. The 3-line slab is no longer the first two lines

## 0.3.0 — 2026-08-18 (Alpha)

This is an **Alpha**. Please try it, open issues when something is wrong, and send pull requests. macOS GitHub binaries are still unsigned.

- Grok CLI is a tool (`--grok` / `--tool=grok`). Reads `~/.grok/sessions/**/updates.jsonl` `turn_completed.usage`. Vendor stays xAI. Scan is a snapshot — rerun `wheretoken` or 刷新 to refresh today
- Claude Code JSONL without a top-level `requestId` still counts, keyed by `message.id`. Rows with only a per-line `uuid` stay skipped
- After `curl | bash`, the only next line is the installed path
- Accent gold is `#FFD700`. The scan mark is a filled slab with two vertical eye slots; captions stay `挠头中` / `搬煤中` (`--ascii` keeps `(o_o)` / `(^_^)`)
- All-time KPI box adds 当日用量 / 单日最高
- Dashboard home: muted status line, footnotes in 窑口, empty-kiln stage, hit-rate bands on the KPI
- An empty home puts the mark above the zero table: 窑里还是冷的

## 0.2.0 — 2026-08-18

The first-run character table. Same code as 0.1.2 plus a one-line install next-command.

- After `curl | bash`, the only next command is the installed path (`~/.local/bin/wheretoken`)
- KPI total is bold, hit rate is green/yellow/red, and the title uses kiln orange (TTY only; `NO_COLOR` still wins)
- `install.sh` writes `~/.local/bin` into `~/.zshrc` so the next terminal finds `wheretoken`

## 0.1.2 — 2026-08-18

Colored CLI table, first-run copy, and install PATH. Superseded the same day by 0.2.0.

- KPI total is bold, hit rate is green/yellow/red, and the title uses kiln orange (TTY only; `NO_COLOR` still wins)
- `install.sh` writes `~/.local/bin` into `~/.zshrc` so the next terminal finds `wheretoken`
- Trae account fetch overlaps session requests (8 at a time) and gives up after 30s instead of walking 500 × 20s
- Hitting Trae’s 500-session cap still keeps those 500 rows; the error is a footnote, not a zeroed Trae
- GET `/api/summary` marks `"scanning": true` while a 刷新 is running; a 409 刷新 waits for that scan instead of leaving a dead kiln
- A 409 still explains itself when the previous kiln is on screen
- `--help` says `scan` is observatory JSON, not schema 1, and that `go install` / `brew --HEAD` are the CLI table
- `wheretoken completion zsh --quiet` is valid (flags after the shell name)
- Empty-home `--today` uses the same “本机没有找到账本” line as the all-time table
- `POST /api/scan` / `GET /api/summary` refuse a foreign `Origin` / `Referer`
- From a clone, `go run` uses `./web/dist` only when `go.mod` is this module; README says `WHERETOKEN_WEB`
- OpenCode rows without `time.created` stay undated (not 1970)
- Same-millisecond Kimi `usage.record` rows stay two requests
- Redact `X-Cloudide-Token` and JSON `access_token` / `refresh_token` fields
- The KPI box shrinks with `--width` instead of overflowing a 40-column terminal
- All-time `--json` keeps `max_streak_days` / `current_streak_days` when they are 0 (`--today` still omits them)
- Missing `--tool` / invalid `--port` say so without Go's `flag needs an argument` / `parse error`
- 窑墙轴 skips absent tools, is one tab stop, and moves with arrow keys
- Completions after `scan` / `serve` / `completion` no longer offer table filters those commands reject
- Kiln bricks are one tab stop; arrow keys move on the 7-row week grid
- Cursor account pagination continues when a page’s parsed rows are fewer than the raw list (and fewer than 1000)
- Trae keeps the current session, then memento list order, so the 500-session cap is stable
- `--help` says `--json` is schema 1 and `scan` is a different dump
- A plaintext JWT in Trae `storage.json` is used; only non-JSON blobs stay “encrypted storage”
- Empty first 刷新 hides hollow ranking / drill tables; KPI readout is 2×3 below 1100px
- Homebrew tap [`rainhuang0220/wheretoken`](https://github.com/rainhuang0220/homebrew-wheretoken) installs the GitHub Release binary (`brew tap rainhuang0220/wheretoken` then `brew install wheretoken`); no Go required
- Release workflow signs and notarizes macOS binaries when `MACOS_SIGN_P12` and the other Apple secrets are set; otherwise it still publishes unsigned archives ([`docs/macos-signing.md`](docs/macos-signing.md))
- `wheretoken serve` prints that 刷新 rescans and that reloading the tab does not
- An empty kiln visit says the same “本机没有找到账本” line as the CLI table
- `scan --json` / `/api/scan` mark `"offline": true` when Cursor/Trae APIs were skipped; the dashboard shows the same offline banner as the table
- Unknown vendor rows are labeled `未知厂家`, not `Unknown`
- Dashboard request and turn counts use the same thousands grouping as the CLI table
- Kiln bricks are keyboard-focusable and announce the same two-line caption as pointer hover
- `GET /api/summary` before the first 刷新 still includes a Monday-based kiln window
- `/api/scan` and `/api/summary` refuse a non-localhost `Host`
- `wheretoken --help` and the man page say 刷新 rescans; man page documents `COLUMNS` / `FORCE_COLOR` / `NO_UTF8`
- Empty `Host` on a localhost bind is still allowed (old HTTP clients)
- Error strings redact `Cookie` / `Set-Cookie` the same way as JWTs
- Cursor / Trae / OpenCode open SQLite through one escaped `file:` URI so `?` and `#` in the path cannot steal the query
- Axis damper aria-label is `窑墙轴`, not `消耗轴`
- GitHub Release archives include `docs/wheretoken.1` (not only the .deb/.rpm)
- The kiln dashboard no longer loads Google Fonts (local-first; system fallbacks stay in the glaze stacks)
- `grok-*` / xAI models map to vendor `xai` (label `xAI`) instead of 未知厂家
- Linux CI runs `scripts/govulncheck.sh`
- Dashboard 刷新 treats an SSE `error` event as a failure instead of hanging as “scan incomplete”
- `--help` vendor list includes `xai`
- Chinese README says 刷新 rescans and that the dashboard does not load third-party fonts
- Tool and vendor table rows are keyboard-activatable (Enter/Space); absent rows stay inert
- Trae billing JSON no longer double-counts a parent total and its session leaves, and two models in one session sum instead of taking max
- Codex `last_token_usage` followed by a matching `total_token_usage` is one request, not two
- Trae rows without a timestamp stay undated so the kiln does not dump them on today
- 工具 × 厂家 includes 缓存写; session drill request counts use thousands grouping
- Authoritative Cursor tokens footnote the 53-week account window
- Cursor account events with the same millisecond and model keep both conversations
- Linux CI runs `go vet` the same way `make ci` does
- Trae CN JWT files pick the CN API host even when the discovered product folder is named `Trae`
- A failed first 刷新 (including 409 煅烧进行中) explains what to do instead of leaving a silent cold kiln
- `~/.kimi` symlinked to `~/.kimi-code` is one Kimi root, not two
- `WHERETOKEN_EXTRA_ROOTS` that only aliases the same home (symlink) is not scanned twice
- Empty-home `--claude` / `--model=k3` explain themselves instead of a silent zero table or exit 2
- `--today` keeps Trae/Cursor login notes
- Claude stream rows without `requestId` are skipped so they cannot inflate cache_read
- `wheretoken serve` no longer prefers `./web/dist` from the current working directory
- Theme boot does not write `localStorage` until 应用
- `verify-cli.sh` clears `WHERETOKEN_EXTRA_ROOTS`
- `--help` says `go install` is the CLI table; kiln UI is in Release / brew
- Redact `Cloud-IDE-JWT` headers
- Default table width follows the TTY when `COLUMNS` is unset (bash does not export it)
- `wheretoken scan --today` is usage: observatory JSON does not take table filters
- Trae says so when it only fetched the first 500 sessions

## 0.1.1 — 2026-08-17

Query and install polish for a stranger's first run.

- Empty home prints a Chinese footnote instead of a silent zero table; `--today` with no rows says so, and `--today --kimi` (when all-time Kimi exists) hints to drop `--today` instead of mixing all-time rows
- Unknown vendor footnote is `未知厂家`, not mixed `Unknown 厂家`
- Unknown flags exit 2 as `unknown flag "--name"` (not Go's `flag provided but not defined`)
- `--help` examples include `--today --kimi`; INSTALL says no tap, no npm, unsigned binaries
- README has a short **Not yet** list (unsigned, no tap, no npm, Trae/Cursor need those apps signed in)
- `Formula/wheretoken.rb` pins the `v0.1.1` source tarball SHA256 and still offers `--HEAD`

## 0.1.0 — 2026-08-16

CLI: `wheretoken` prints a character table (total M, cache hit rate, streaks, requests, turns), then tool/vendor rankings with share and a 7-day spark.

- Install: `curl -fsSL https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.sh | bash` (Windows: `irm …/install.ps1 | iex`). `go install github.com/rainhuang0220/whereToken/cmd/wheretoken@latest` if you already have Go. Homebrew: `brew install --HEAD ./Formula/wheretoken.rb`. The npm package is not on the registry.
- GitHub Release archives (darwin/linux/windows, amd64/arm64) plus `checksums.txt` (SHA-256)
- `wheretoken serve` still serves the kiln dashboard on `127.0.0.1`; `--offline` / `WHERETOKEN_OFFLINE` skip Cursor/Trae APIs on dashboard 刷新 too
- `--today`, `--tool`/`--vendor`/`--model`, brand flags, `--json`, `--ascii`, `--no-color`, `--quiet`, `--offline`, `--width`
- Exit `0` ok (including zero data / degraded login), `1` runtime, `2` usage
- Never prints JWTs or access tokens
- `wheretoken serve` sets `ReadHeaderTimeout`; go.mod pins `toolchain go1.25.13` for stdlib TLS/HTTP fixes
- `--json` includes raw `total` on each tool/vendor row (not only `total_m`)
- ASCII rankings use `...`, not a Unicode ellipsis
- `--today` keeps the offline note; a slice with requests but 0 tokens says so in plain language
- Windows: `scripts/install.ps1`; Homebrew formula installs bash/zsh/fish completions
- Narrow terminals drop ranking columns (回合, then 请求) instead of turning every name into `C...`
- `--cursor` / `--tool` slices no longer foot-note an unused Trae login
- Hide the model ranking when every model is 0.00 M (offline Cursor was a 40-row zero dump)
- Redact `openai-api-key` / `anthropic-api-key` headers the same way as JWTs
- CI copies pin GitHub Actions to commit SHAs (checkout v4.2.2, setup-go v5.5.0, setup-node v4.4.0)
- `install.sh` / `install.ps1` / npm postinstall verify `checksums.txt` (SHA-256) before installing a GitHub Release binary
- `wheretoken scan --json` and `/api/scan` redact JWTs in error strings; serve sends `X-Content-Type-Options: nosniff` and `X-Frame-Options: DENY`
- Reject `--width < 0` and out-of-range `--port` as usage (exit 2)
- `--model` slices do not inherit the tool's user-turn count (turns have no model id); the table shows — not 0
- `--model=k3` matches `kimi-code/k3`; `--json` sets `hide_turns` when that KPI is not meaningful
- Fish completion lists vendor ids the same way zsh already did
- Honor `WHERETOKEN_HOME` through the CLI's env lookup (tests and `--home` stay fake-home only)
- CI runs `gofmt -l`; `make fmt-check` does the same locally
- `--help` examples include `--model=k3`; INSTALL leads with curl / irm, then `go install`
- `install.sh` / `install.ps1` fall back to `go install` into PREFIX when no GitHub Release exists (and do not print the GitHub 404)
- Man page EXAMPLES; fixture script asserts COLUMNS=40 still spells Kimi
- Cursor and Trae HTTP clients have a 20s timeout contract test
- Redirects off Cursor/Trae API hosts are rejected (loopback too, unless it is APIBase)
- `wheretoken sources` with no ledgers keeps stdout empty and hints on stderr
- Flags may precede a subcommand (`wheretoken --home DIR sources`) and also follow it (`wheretoken --offline serve --port 8799`)
- Redact `x-goog-api-key` the same way as other vendor API-key headers
- Ranking tables treat rocket/extended emoji and Hangul as double-width
- Narrow terminals wrap the legend, offline banner, and footnotes instead of letting them spill
- 40-column wrap breaks after ideographic commas, keeps `Cursor`/`token` whole, and hanging-indents so a middle-dot does not look like a second bullet
- `make ci` runs fmt-check, vet, tests, race, and the fixture CLI
- `--json` publishes `docs/cli-json.schema.json`; goreleaser builds .deb/.rpm with man + completions
