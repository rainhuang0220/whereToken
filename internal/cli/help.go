package cli

const helpText = `wheretoken — local coding-agent token usage, as a character table.

USAGE
  wheretoken [flags]
  wheretoken YYYY-MM-DD [flags]   report exactly one local calendar day
  wheretoken [flags] serve [--port 8787]
  wheretoken [flags] scan          observatory JSON (not schema 1; no --today/--tool)
  wheretoken collect [status|once] [--json]  read health or scan local logs offline
  wheretoken collect on|off       hourly local collection, no profile upload
  wheretoken [flags] sources
  wheretoken [flags] doctor     sources plus Community Rank and profile refresh (no upload)
  wheretoken [flags] rebuild     wipe the local scan index and rescan
  wheretoken [flags] update      replace this binary with the latest GitHub Release
  wheretoken [flags] uninstall   remove this binary
  wheretoken [flags] community [status|on|off|serve]
  wheretoken [flags] cursor [status|connect|disconnect]
  wheretoken cursor browser             register optional browser export sync
  wheretoken cursor collect             collect linked usage in this terminal
  wheretoken cursor sync --dry-run      compare confirmed account history privately
  wheretoken cursor sync --apply ID     apply the exact reviewed Cursor history
  wheretoken cursor watch               retry and collect hourly in the foreground
  wheretoken cursor check < usage.csv    preview matching account rows offline
  wheretoken cursor import < usage.csv   retain matched dashboard usage offline
  wheretoken cursor backfill --from DATE --to DATE   measured attribution, inclusive UTC dates
  wheretoken [flags] pricing     built-in model price card with official sources
  wheretoken pricing --usage     your usage priced by the card (--today/--since/--from/--to/--offline)
  wheretoken [flags] login [--no-sync]  pair and authorize initial and private background sync
  wheretoken login --no-sync           pair without initial or background sync
  wheretoken login --resume-source ID   reconnect a reviewed, revoked ledger source
  wheretoken login --new-source         confirm a separate ledger on the account
  wheretoken [flags] logout      revoke the device token and stop private background sync
  wheretoken corrections          list local Codex overlap corrections
  wheretoken corrections undo ID  restore one previous local amount
  wheretoken [flags] sync        upload daily usage and the sanitized public profile
  wheretoken sync auto on|off   enable or stop private checks and verified repairs every 30 min
  wheretoken sync auto status [--json]  show the last local result without networking
  wheretoken sync auto check [--json]   compare private aggregates without changing them
  wheretoken sync reconcile --dry-run    compare sanitized daily usage with hosted history
  wheretoken sync reconcile --apply ID   apply exactly the reviewed changes
  wheretoken sync reconcile --undo ID    revert only if the reviewed rows are unchanged
  wheretoken [flags] completion bash|zsh|fish|powershell
  wheretoken [flags] profile build <dir>     public snapshot + light/dark preview + live page
  wheretoken [flags] profile validate <path> check a profile.json or bundle
  wheretoken profile palette [cobalt|magenta|newsprint]  save the public Profile default
  wheretoken profile publish [cobalt|magenta|newsprint]   dry-run the GitHub profile publish
  wheretoken profile publish --yes                       push only after the dry-run is accepted
  wheretoken profile refresh [status|on|off|watch|doctor|repair|attribute-on|attribute-off]  sanitized snapshot (default off, macOS agent)
  wheretoken profile validate <path> --production   fail incomplete cloud token coverage
  wheretoken profile validate <path> --production --allow-partial
  wheretoken [flags] card <path.svg>         compatibility: legacy 800×576 SVG

INSTALL
  curl -fsSL https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.sh | bash
  irm https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.ps1 | iex
  curl.exe -fsSL -o "%TEMP%\wt-install.cmd" https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.cmd && call "%TEMP%\wt-install.cmd"
  brew tap rainhuang0220/wheretoken && brew install wheretoken
  go install github.com/rainhuang0220/whereToken/cmd/wheretoken@latest
  brew install --HEAD ./Formula/wheretoken.rb  # from a clone
No npm package. GitHub Release binaries are unsigned.
go install and brew --HEAD embed the CLI table; the kiln dashboard is in
GitHub Release and brew tap rainhuang0220/wheretoken.

wheretoken cursor connect records one explicit choice to read the operating
system's protected Cursor session, then may ask once. A later scan of that
same binary can reuse an OS grant in the foreground. Cached interactive
reports may check for missing usage hourly. Offline reads skip that step. Disconnect deletes that choice and stops
later reads. It does not remove an allow the operating system already
remembered for this binary. Remove that allow in the system keychain UI,
then run connect again. A zero-config scan still does not read the secret.
Linux sealed sessions stay unavailable. Windows sealed unwrap is
experimental and is not accepted full support. An unsigned upgrade can ask
again. A Developer ID build with the same team identifier keeps the grant.
Users do not create a certificate. A Cursor observation stored before an
account subject was recorded is not claimed by the first account that
connects. In a terminal, cursor connect shows that history and asks once.
yes binds it and continues the filtered collection. no keeps the old
history separate from later observations for the current account. A
normal scan still does not claim it and does not ask.

With no flags, scans ledgers already on this machine and prints the KPI box
since records began: total (M), cache hit rate, streaks, today/peak,
requests, user turns, estimated API-equivalent cost (not a subscription bill),
and your usage portrait. Then a 7-day spark
and a ranking of tools and vendors (with share of total). Degraded Trae/Cursor
logins become footnotes. Community rank is self-reported anonymous aggregate
usage among participants, not a global, worldwide, or all-AI-users rank.

FLAGS
  -h, --help           this text
  -V, --version        print version
  --today              only today in the local timezone
  --since 7d           last N local calendar days including today (7d, 30d)
  --from DATE          inclusive start (YYYY-MM-DD or RFC3339, local timezone)
  --to DATE            inclusive end date (YYYY-MM-DD or RFC3339, local timezone)
  --date DATE          doctor: explain one local day; a hole is not printed as zero
  --tool NAME          slice by tool (claude, kimi, grok, minimax, openclaw, opencode, codex, cursor, trae, gemini, qoder, qwen, cline, roo, kilo, zcode)
  --vendor NAME        slice by vendor (anthropic, moonshot, minimax, xai, …)
  --model NAME         slice by model id (user turns are per-tool, so that KPI is —)
  --claude --kimi --grok --minimax --openclaw --codex --opencode --qoder --cursor --trae
                       same as --tool=that-id
  --explain            show the token equation, source contributions and unpriced tokens
  --json               JSON on stdout (schema 1; docs/cli-json.schema.json). scan is a different dump
  --ascii              ASCII box drawing (also auto on old Windows consoles)
  --no-color           no ANSI (NO_COLOR in the environment does the same)
  -q, --quiet          no scan-progress lines on stderr
  --offline            local ledgers only; no account requests, hosted sync or community upload
  --rank today|all     community rank period (default today; all = uploaded days, not kiln 全部)
  --no-community       do not upload or fetch community rank
  --home DIR           fake home directory (tests)
  --port N             serve bind port (default 8787; tries 8787–8797 if busy)
  --width N            cap ranking width; drop 估价 then 回合/请求 before truncating names
  --include-models     profile build: export model breakdown (off by default)
  --include-cost       profile build: export API list-price equivalent (off by default)
  --public-palette ID  profile build: cobalt, magenta, or newsprint (else the saved palette)
  --production         profile validate: fail if a cloud source skipped account usage
  --allow-partial      profile validate: allow a production snapshot with partial coverage

ENV
  NO_COLOR             disable ANSI (same as --no-color)
  WHERETOKEN_ASCII=1   ASCII box drawing
  WHERETOKEN_HOME      override home (same idea as --home)
  WHERETOKEN_OFFLINE=1 same as --offline
  WHERETOKEN_COMMUNITY=off  same as --no-community (also DO_NOT_TRACK=1)
  WHERETOKEN_COMMUNITY_URL  rank service (unset = no upload; no public cluster)
  WHERETOKEN_COMMUNITY_FILE override community.json (Unix ~/.config/wheretoken, Windows %APPDATA%\\whereToken)
  WHERETOKEN_PUBLIC_PROFILE_FILE  override the saved public palette file
  WHERETOKEN_PUBLIC_PROFILE_DIR   local bundle used by My Token apply/preview
  WHERETOKEN_INDEX     path to the local scan cache (default ~/.cache/wheretoken/index.v1.db)
  WHERETOKEN_NO_INDEX=1  skip the scan cache
  WHERETOKEN_EXTRA_ROOTS   extra homes (Unix :, Windows ;, or commas)
  NO_UTF8              ASCII box drawing
  TERM=dumb            disable color
  FORCE_COLOR          ANSI even when stdout is not a TTY (NO_COLOR still wins)
  COLUMNS              cap ranking table width (same as --width)

EXIT CODES
  0  ok (including zero data, or a degraded Trae/Cursor login)
  1  runtime failure
  2  usage error (unknown command, tool, vendor, model, or flag)

PRIVACY
  Read-only local files. No telemetry. Never prints JWTs or access tokens.
  serve binds 127.0.0.1 only. Do not paste secrets into issues.
  Community Rank (when WHERETOKEN_COMMUNITY_URL is set and not opted out)
  uploads anonymous daily token totals only — never events, prompts, paths,
  request ids, credentials, or the SQLite index. It is not a global,
  worldwide, or all-AI-users rank. Unknown cost is omitted, never $0.
  Unavailable rank is omitted, never #0.
  wheretoken community off opts out. See docs/community.md.
  card writes a static SVG from this machine's ledgers. It does not
  upload the usage ledger, and it never calls Community Rank.
  The default report does not upload a public snapshot.
  With --home, WHERETOKEN_HOME, WHERETOKEN_LEDGER, WHERETOKEN_INDEX,
  WHERETOKEN_EXTRA_ROOTS or WHERETOKEN_NO_LEDGER=1, scan, serve, rebuild
  and reports skip automatic Hosted and Community Rank uploads. Use sync
  explicitly to upload a custom data set. Use --offline to skip cloud reads.
  On macOS with profile refresh enabled, terminal reports use the local
  per-file scan cache and clearly mark it as non-live. The background
  refresh and wheretoken scan continue to perform complete scans.
  profile refresh PUTs only the sanitized public snapshot. It is not part
  of wheretoken with no command, and the default install does not enable
  it. profile refresh on enables the switch and, on macOS, installs a
  user launchd agent that runs profile refresh watch. The agent checks at
  00:00, 10:30, and 17:00 owner-local time (plus one missed-slot catch-up
  after sleep/login), and otherwise sleeps without scanning. off disables
  the switch and uninstalls that agent. Linux and Windows do not install a
  background agent; use profile refresh watch in the foreground. The
  bare profile refresh command is one explicit PUT even when the switch
  is off. status and doctor accept --json. They report scheduler,
  source coverage, hosted acceptance and GitHub verification independently.
  doctor checks UTC gaps and any configured Pages mirror. repair reloads
  a missing agent. An unhealthy refresh exits non-zero in status or doctor.
  The refresh uploads a sanitized snapshot and keeps raw events,
  prompts, paths and the daily batch private. A powered-off Mac cannot publish.
  Catch-up is the next wake of watch, or RunAtLoad after a graphical
  login. An SSH session with no GUI login leaves status scheduler=dead.
  The GitHub README can update with the default newsprint palette before
  any theme publish. Same-day README writes still wait 30 minutes, then
  100,000 tokens or 6 hours. A strictly later local date does not wait.
  Intra-day token updates refresh the hosted JSON first.
  A smaller all-time total is not published.

EXAMPLES
  wheretoken
  wheretoken --today
  wheretoken --since 7d
  wheretoken --from 2026-08-01 --to 2026-08-19
  wheretoken rebuild
  wheretoken update
  wheretoken uninstall
  wheretoken --cursor
  wheretoken --today --cursor
  wheretoken --today --kimi
  wheretoken --today --grok
  wheretoken --tool=claude --json
  wheretoken --model=k3
  wheretoken sources
  wheretoken doctor
  wheretoken doctor --date 2026-11-30
  wheretoken pricing
  wheretoken pricing --vendor anthropic
  wheretoken pricing --model opus --json
  wheretoken pricing --usage --since 30d
  wheretoken --offline --quiet
  wheretoken serve
  wheretoken community off
  wheretoken community serve
  wheretoken completion zsh
  wheretoken card ./wheretoken-wall.svg
  wheretoken card profile.svg --offline
  wheretoken profile build ./public-profile
  wheretoken profile build ./public-profile --public-palette newsprint
  wheretoken profile palette cobalt
  wheretoken profile refresh
  wheretoken profile refresh on
  wheretoken profile validate ./public-profile --production

Dashboard: wheretoken serve   →  http://127.0.0.1:8787
Public:    ` + PublicSiteURL + `（公开/演示数据，本地账本不上传）
页内「刷新」重新扫描本机；浏览器重载只会显示上次结果。
`

func HelpText() string { return helpText }
