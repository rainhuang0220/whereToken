<p align="center">
  <img src="docs/media/logo.png" width="96" alt="whereToken">
</p>

<h1 align="center">whereToken</h1>

<p align="center">
  <b>Local-first token usage analytics for coding agents.</b>
</p>

<p align="center">
  Track token usage across Claude Code, Kimi Code, Codex, Cursor,<br>
  OpenCode, Qoder, Grok CLI, Trae, and other supported tools.
</p>

<p align="center">
  <a href="https://rainhuang0220.github.io/whereToken/demo/"><b>Try Demo</b></a>
  ·
  <a href="#install"><b>Install</b></a>
  ·
  <a href="./docs/token-accounting.md"><b>How data is counted</b></a>
</p>

<p align="center">
  <a href="./README.md"><b>English</b></a> ·
  <a href="./README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/status-alpha-FFD700?style=flat-square" alt="Status: Alpha">
  <a href="https://github.com/rainhuang0220/whereToken/releases"><img src="https://img.shields.io/github/v/release/rainhuang0220/whereToken?include_prereleases&style=flat-square" alt="release"></a>
  <a href="https://github.com/rainhuang0220/whereToken/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/rainhuang0220/whereToken/ci.yml?branch=main&style=flat-square&label=CI" alt="CI"></a>
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/rainhuang0220/whereToken?style=flat-square" alt="MIT"></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/github/go-mod/go-version/rainhuang0220/whereToken?style=flat-square" alt="Go"></a>
</p>

<p align="center">
  <img src="docs/media/dash-newspaper.jpg" alt="whereToken dashboard rendered from a synthetic sample ledger" width="900">
</p>

<p align="center">
  <sub>Synthetic sample, not a live account. <b>墨</b> is the monochrome, newspaper-style theme. The no-install demo is the same kind of fabricated ledger.</sub>
</p>

Modern developers often use several coding agents at once. Each tool stores usage differently, so there is no single place to see where tokens went. whereToken discovers the data those agents already keep, normalizes it, and presents one view in the CLI, a local dashboard, and JSON.

It is designed to operate locally. Feedback and bug reports are welcome.

## Install

macOS / Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.sh | bash
```

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.ps1 | iex
```

Command Prompt (without PowerShell):

```bat
curl.exe -fsSL -o "%TEMP%\wt-install.cmd" https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.cmd && call "%TEMP%\wt-install.cmd"
```

Then, in the same terminal:

```bash
wheretoken
```

Homebrew, `go install`, and source builds: [Other install methods](#other-install-methods).

## Features

### Unified usage overview

View token usage from every supported coding agent that has data on this machine.

### Agent, provider, and model breakdown

See which application issued the request, which provider served the model, and which model was used.

### Historical usage

Inspect daily totals, streaks, and cache hit rate.

### Local dashboard

Explore the same data in a browser interface that runs on your machine. A
2×5 KPI readout ends with the period's estimated cost — the per-vendor,
per-model breakdown is one click away — and a deterministic usage portrait
(用户画像: 高强度使用, 多模型探索, …) computed locally from your own numbers:
bucketed traits and a fixed phrase bank, no ML, no network, and "no data" is
never called "light usage".

### CLI and JSON

Query usage from the terminal, or export a normalized JSON report for scripts.

whereToken reports token counts. When a public list price exists, it also shows an API-equivalent estimate. That is not a subscription bill, and a missing price is not written as $0. `wheretoken pricing` prints the full price card with each vendor's official source page and the date the rates were last verified; `wheretoken pricing --usage` prices your own ledger per model against the same card — per-category tokens and unit rates, with unpriced models shown as unavailable, never $0.

### Public Profile

Publish a sanitized snapshot of local usage: GitHub-light/dark preview SVGs plus a static interactive page. The page is live in the browser. The numbers are a locally generated public snapshot, not a live cloud sync. `wheretoken` with no command is only the local report and does not upload that snapshot. The install scripts do not enable upload either. `wheretoken profile refresh` is one explicit PUT. `wheretoken profile refresh on` enables it and, on macOS, installs a user launchd agent; `off` disables the switch and uninstalls that agent. On Linux and Windows, run `wheretoken profile refresh watch` in the foreground.

Use `wheretoken profile refresh status --json` to check collection and publication. `wheretoken profile refresh doctor` lists unverified UTC dates and recovery steps. See [Profile refresh reliability](docs/profile-refresh-reliability.md).

```bash
wheretoken profile build ./public-profile
wheretoken profile validate ./public-profile --production
wheretoken profile refresh
```

Build online. `--offline` is for tests and local-only fixtures; it skips Cursor/Trae account usage.

Point a GitHub Profile README at the previews and the live page (do not link the raw SVG as the destination). See `docs/public-profile.md`.

<p align="center">
  <a href="https://rainhuang0220.github.io/whereToken/profile-demo/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/media/public-profile-demo/preview-dark.svg?v=6d43c1f193eff56ffc9e4c18f8f275558417029d172492a574b0fb925ebb09e5-99138cc83121162ba697fedd0e1323fde9b507d536ad5a0e8fff95270f1f85e7">
      <source media="(prefers-color-scheme: light)" srcset="docs/media/public-profile-demo/preview-light.svg?v=6d43c1f193eff56ffc9e4c18f8f275558417029d172492a574b0fb925ebb09e5-99138cc83121162ba697fedd0e1323fde9b507d536ad5a0e8fff95270f1f85e7">
      <img src="docs/media/public-profile-demo/preview-light.svg?v=6d43c1f193eff56ffc9e4c18f8f275558417029d172492a574b0fb925ebb09e5-99138cc83121162ba697fedd0e1323fde9b507d536ad5a0e8fff95270f1f85e7" width="800" alt="whereToken public profile preview using synthetic demo data; opens the interactive demo">
    </picture>
  </a>
</p>

<p align="center">
  <sub>Synthetic demo. Your snapshot comes from your own machine.</sub>
</p>

#### Compatibility: `wheretoken card`

`wheretoken card path.svg` still writes the 800×576 Vibe Coding Wall from the same snapshot. Prefer `profile build` for new READMEs.

## Other install methods

Homebrew:

```bash
brew tap rainhuang0220/wheretoken
brew install wheretoken
```

If you already have Go:

```bash
go install github.com/rainhuang0220/whereToken/cmd/wheretoken@latest
```

Current source builds include the local dashboard. When developing the UI, run `cd web && npm ci && npm run build` and point `WHERETOKEN_WEB` at the absolute path of `web/dist`.

The `npm/` wrapper is **not on the npm registry** yet. GitHub Release binaries are currently **unsigned**.

## Quick start

```bash
wheretoken
```

<p align="center">
  <img src="docs/media/cli-kpi.png" alt="whereToken CLI summary" width="720">
</p>

<table>
  <tr>
    <td width="50%" valign="top"><img src="docs/media/cli-tools.png" alt="Usage by agent"></td>
    <td width="50%" valign="top"><img src="docs/media/cli-vendors.png" alt="Usage by provider"></td>
  </tr>
  <tr>
    <td align="center"><sub>By agent</sub></td>
    <td align="center"><sub>By provider</sub></td>
  </tr>
</table>

```bash
wheretoken --today
wheretoken --since 7d
wheretoken --json
wheretoken --offline --since 7d --explain
wheretoken serve
wheretoken doctor
wheretoken pricing
wheretoken pricing --usage
wheretoken rebuild
wheretoken update
wheretoken uninstall
```

`wheretoken doctor` explains which agents were found and whether their usage data is complete. `wheretoken rebuild` deletes the local scan cache and reads agent data again. Run `wheretoken --help` for the complete command reference.

To check a daily total, run `wheretoken --offline --today --explain`. See the four token components, contributions from local records, account observations and retained history, and how many tokens lack full pricing. Add `--json` for the same breakdown. When usage is unavailable, the report omits the breakdown. [Accounting and migration notes](docs/accounting-design.md)

Use `wheretoken corrections` to review [local Codex overlap corrections](docs/token-accounting.md#mixed-codex-counters-parser-version-4). If sync asks for a review, `wheretoken sync reconcile --dry-run` compares sanitized daily rows with the paired service. No remote changes are made during preview. See [Hosted migration and rollback](docs/hosted-reconciliation.md) before confirming.

## Optional private sync

The local report, `wheretoken scan` and `wheretoken serve` leave Hosted usage and the public profile unchanged. Installing or upgrading the CLI grants no new permissions. Provider collection and Community Rank have separate controls.

Approving a new `wheretoken login` starts an initial sync. It sends private daily aggregates and attempts to update the sanitized public profile snapshot. **For pairing only**, use `wheretoken login --no-sync`. A manual `wheretoken sync` also attempts both uploads.

After a successful initial sync, supported installations schedule a private check every 30 minutes for the current user. It compares already recorded usage, sends changed aggregates and applies only verified repairs. It never refreshes the public profile or signs into providers. A match cannot prove that a provider reported every day. Prompts, code, paths and raw logs stay on the device.

Existing pairings can opt in once with `wheretoken sync auto on`. Use `wheretoken sync auto status` for the last local result or `wheretoken sync auto off` to stop the task. Deleting cloud usage pauses automatic writes for every linked device. [Private checks, recovery and resuming sync](docs/hosted-reconciliation.md#automatic-private-checks)

## Dashboard

Start the local dashboard with:

```bash
wheretoken serve
```

The dashboard runs locally on your machine. It provides a visual overview of token usage across supported coding agents, providers, and models. Use the refresh control in the page to rescan; reloading the browser tab does not.

**窑** is whereToken's furnace mascot.

<p align="center">
  <img src="docs/media/dash-kiln.png" alt="窑, the whereToken mascot" width="900">
</p>

## Live Demo

**<https://rainhuang0220.github.io/whereToken/>** — landing page and a hands-on [dashboard demo](https://rainhuang0220.github.io/whereToken/demo/) running on a synthetic sample ledger (no install, no backend).

The public site is a static GitHub Pages deployment: it reads nothing from your machine. The dashboard demo and `/profile-demo/` use fabricated data; `/profile/` may contain the maintainer's explicitly published, sanitized local snapshot. The **local dashboard** (`wheretoken serve`) binds `127.0.0.1` and reads your real local ledgers. A separately authorized private sync task may run while the dashboard is open. GitHub Actions does not scan your local ledger. Deployment details: [`docs/deployment.md`](docs/deployment.md).

## Supported coding agents

whereToken reads usage information from data made available by supported coding agents. Completeness varies by tool and may depend on whether the application is signed in.

| Coding agent | Usage data | Authentication |
|--------------|------------|----------------|
| Claude Code | Full | Not required |
| Kimi Code | Full | Not required |
| Codex | Full | Not required |
| OpenCode | Full | Not required |
| Grok CLI | Full | Not required |
| MiniMax Agent | Full | Not required |
| OpenClaw | Full | Not required |
| Gemini CLI | Full | Not required |
| Qoder | Partial, reported token counters or local Credits | Not required |
| Qwen Code | Full | Not required |
| Cline | Full | Not required |
| Roo Code | Full | Not required |
| Kilo Code (legacy VS Code + CLI `kilo.db`) | Full | Not required |
| ZCode (Z.ai ADE) | Full | Not required |
| Cursor | Partial; fresh account tokens can be blocked by upstream API | Local requests require no login; sealed account token requires `cursor connect` |
| Trae / Trae CN / TRAE SOLO | Partial | Required |

Run `wheretoken collect status` to see the last local scan, browser sync, latest Cursor, Grok Bot and Grok CLI readings, and any unknown or partially measured dates. `wheretoken collect once` scans local logs offline. To run it hourly in your user session, use `wheretoken collect on`. Stop with `wheretoken collect off`. This [optional local task](docs/reliability.md#local-collection) skips Cursor and Trae, and never publishes a profile.

[Cursor browser sync](docs/reliability.md#cursor-recovery) is optional. Run `wheretoken cursor browser` for setup. It syncs personal usage exports while Chrome or Edge is running without copying login tokens. Check a gap with `wheretoken doctor --date YYYY-MM-DD`. Qoder Credits are shown separately when actual token fields are unavailable.

Cursor account tokens need a session Cursor has already stored. A plaintext JWT is used directly. A `cursor-safe-storage` envelope stays unread until `wheretoken cursor connect`. That command records the choice and asks the operating system once: macOS through Security.framework in this process. Windows sealed unwrap uses the account DPAPI secret Cursor already stored and is experimental, not full support, because a real Windows login has not been accepted. A sealed macOS session can be collected in the foreground after system approval. The unattended watcher reports `AUTH_REQUIRED` for a sealed session. macOS can ask again after an upgrade or restart. Linux sealed sessions stay unavailable. Disconnect deletes the choice and stops later reads. It does not remove an allow the operating system already remembered. A Cursor observation stored before an account subject was recorded is not claimed by the first account that connects. In a terminal, `cursor connect` shows the historical total, dates, and recorded days, and it says when that snapshot is not enough to prove the association. `yes` binds the account and continues the filtered collection. `no` keeps the old history separate. A normal scan does not claim it. The install does not create a certificate and does not grant a helper broad access to Cursor's secret. Zero-config Cursor collection is local requests and turns. A complete account token total exists only after a full filtered observation. Rereading `state.vscdb` from the start is the file index mode `full`. A retained observation keeps the earlier account measurement on its own window, separate from local `tokenCount`. Encrypted Trae storage is reported, not decrypted. Cline, Roo Code, and leftover Kilo Code VS Code tasks are read from `ui_messages.json` metrics only; settings and transcripts are skipped.

**Cursor Billing V2 limitation (v0.7.11):** The private personal-account API may return `availability: missing_team_id` while the same account has no discoverable teams; in that case **new token usage cannot be refreshed**. whereToken reports `ENDPOINT_UNAVAILABLE` and, only for a history you explicitly linked to the account, continues displaying the last verified token totals. The displayed number is **not a current live measurement**. Offline reports do not request the macOS Keychain or cloud usage. Never use a guessed `teamId=0` to circumvent an unavailable account scope. Real macOS first-authorization on a clean login/keychain and Windows sealed-session collection remain unverified. See [Cursor data-source and coverage rules](docs/data-sources.md#cursor).

When a coding agent does not expose reliable usage information, whereToken reports the data as unavailable rather than treating it as zero. The dashboard labels each agent authoritative, degraded, estimated, or unavailable.

See [`docs/data-sources.md`](docs/data-sources.md) for how each agent is read and [`docs/token-accounting.md`](docs/token-accounting.md) for the normalized token model.

### Not currently supported

Windsurf, GitHub Copilot, Continue, Aider, GLM/Doubao first-party CLIs, and Lingma are not currently supported because whereToken does not yet have a reliable **safe** usage ledger for these tools. Finding a config directory is not the same as finding usage. See [`docs/provider-matrix.md`](docs/provider-matrix.md).

## How it works

```text
Coding agents
      ↓
Local files and, for some agents, their own usage APIs
      ↓
Source-specific adapters
      ↓
Normalized usage data
      ↓
CLI / Dashboard / JSON
```

whereToken discovers usage information from supported coding agents, normalizes source-specific records into a common representation, and exposes the result through the CLI, dashboard, and JSON output. When macOS Profile refresh is on, an ordinary report reads that normalized index instead of parsing every source again. The output is marked cached and is not a live cloud total. `wheretoken scan` is the full read. `wheretoken rebuild` deletes the index and reads the agents again. See [`docs/performance.md`](docs/performance.md).

It distinguishes the **coding agent** you use from the **provider** that served the model.

A request made through Claude Code using a MiniMax model is reported as:

- **Agent:** Claude Code
- **Provider:** MiniMax

## Privacy & Security

### Local-first

whereToken is designed to operate locally and does not require a whereToken cloud service. Local-first remains the core.

### Data collection

Local analytics stay on this machine. Community Rank runs only when `WHERETOKEN_COMMUNITY_URL` is set; there is no public whereToken rank URL (a remote deploy blocker). When configured, it uploads **anonymous daily totals** only (participant UUID, local calendar day, token count, optional API-equivalent estimated cost, client version). A missing price is omitted, never sent as $0. It does not upload prompts, sessions, paths, request ids, credentials, raw events, or the SQLite index. Participation is on by default in that mode; `wheretoken community off`, `WHERETOKEN_COMMUNITY=0`, or `DO_NOT_TRACK=1` turns it off. Rank **累计** is the sum of days this client uploaded, not the kiln 全部 ledger. This is not a global, worldwide, or all-AI-users rank. See [`docs/community.md`](docs/community.md).

### Data sources

Usage information is read from data made available by supported coding agents. Most sources are local application data.

Cursor and Trae may call those applications' own usage APIs only when a readable session is already stored in the application's database. A sealed Cursor session stays unread unless `wheretoken cursor connect` has recorded an explicit choice. whereToken does not ask the user to paste a key.

### Credentials

whereToken does not ask users to paste API keys into the application. When an integration requires authentication, it uses local data or credentials already managed by that application.

### Security policy

For security issues and the project's security policy, see [`SECURITY.md`](SECURITY.md). Do not include API keys, session tokens, or other secrets in bug reports.

## Limitations

whereToken is currently in **alpha**.

- Release binaries are currently **unsigned** ([`docs/macos-signing.md`](docs/macos-signing.md))
- An npm package is not currently published
- Some agents expose only partial usage information
- Some integrations require the corresponding application to be signed in
- The dashboard UI is currently Chinese-first

## Documentation

- CLI reference: [`docs/wheretoken.1`](docs/wheretoken.1)
- Performance: [`docs/performance.md`](docs/performance.md)
- Data sources: [`docs/data-sources.md`](docs/data-sources.md)
- Token accounting: [`docs/token-accounting.md`](docs/token-accounting.md)
- Cost estimate: [`docs/cost.md`](docs/cost.md)
- Community Rank: [`docs/community.md`](docs/community.md)
- Public deployment: [`docs/deployment.md`](docs/deployment.md)
- Adding an adapter: [`docs/adding-an-adapter.md`](docs/adding-an-adapter.md)
- JSON output format: [`docs/cli-json.schema.json`](docs/cli-json.schema.json)
- Completions: [`completions/`](completions/)
- Security policy: [`SECURITY.md`](SECURITY.md)
- Changelog: [`CHANGELOG.md`](CHANGELOG.md)

For the complete CLI reference, environment variables, exit codes, and JSON output format, see the project documentation.

## Development

```bash
go test ./...
make test
make ci
```

```bash
cd web && npm install && npm test && npm run build
go run ./cmd/wheretoken serve
```

## Toolkit

| 工具 | 状态 | 简介 | GitHub |
| --- | --- | --- | --- |
| PlainList | 稳定发布 (v3.0.0) | 计划清单 | <https://github.com/rainhuang0220/PlainList> |
| Flow | 🔨 进行中 (30%) | 在线会议 | <https://github.com/rainhuang0220/Flow> |
| Untitled | 🔨 幻想中 (0%) | 私人网盘 | <https://github.com/rainhuang0220/Untitled> |
| DocxEditor | 🔨 进行中 (35%) | 文档编辑器 | <https://github.com/rainhuang0220/docxeditor> |
| ***whereToken*** | 🔨 进行中 (75%) | Token usage dashboard | <https://github.com/rainhuang0220/whereToken> |

## License

[MIT](LICENSE).
