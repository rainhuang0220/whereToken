<p align="center">
  <img src="docs/media/logo.png" width="96" alt="whereToken">
</p>

<h1 align="center">whereToken</h1>

<p align="center">
  <b>本机优先的 coding agent token 用量分析。</b>
</p>

<p align="center">
  汇总 Claude Code、Kimi Code、Codex、Cursor、<br>
  OpenCode、Grok CLI、Trae 及其他已支持工具的 token 用量。
</p>

<p align="center">
  <a href="https://rainhuang0220.github.io/whereToken/demo/"><b>看演示</b></a>
  ·
  <a href="#安装"><b>安装</b></a>
  ·
  <a href="./docs/token-accounting.md"><b>用量怎么算</b></a>
</p>

<p align="center">
  <a href="./README.md">English</a> ·
  <a href="./README.zh-CN.md"><b>简体中文</b></a>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/status-alpha-FFD700?style=flat-square" alt="Status: Alpha">
  <a href="https://github.com/rainhuang0220/whereToken/releases"><img src="https://img.shields.io/github/v/release/rainhuang0220/whereToken?include_prereleases&style=flat-square" alt="release"></a>
  <a href="https://github.com/rainhuang0220/whereToken/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/rainhuang0220/whereToken/ci.yml?branch=main&style=flat-square&label=CI" alt="CI"></a>
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/rainhuang0220/whereToken?style=flat-square" alt="MIT"></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/github/go-mod/go-version/rainhuang0220/whereToken?style=flat-square" alt="Go"></a>
</p>

<p align="center">
  <img src="docs/media/dash-newspaper.jpg" alt="whereToken 仪表盘，来自合成样例账本" width="900">
</p>

<p align="center">
  <sub>合成样例，不是真实账号。<b>墨</b> 是黑白报纸风格的主题。免安装演示用的也是这种虚构账本。用量口径的英文定义在 <a href="./docs/token-accounting.md">docs/token-accounting.md</a>。</sub>
</p>

现在开发者往往会同时使用多个 coding agent。各工具把用量存在不同的地方，很难一眼看到 token 花在哪里。whereToken 发现这些已有数据，归一化之后，用命令行、本机仪表盘和 JSON 给出同一份结果。

它设计为在本机运行。欢迎反馈和缺陷报告。

## 安装

macOS / Linux：

```bash
curl -fsSL https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.sh | bash
```

Windows（PowerShell）：

```powershell
irm https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.ps1 | iex
```

命令提示符（不使用 PowerShell）：

```bat
curl.exe -fsSL -o "%TEMP%\wt-install.cmd" https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.cmd && call "%TEMP%\wt-install.cmd"
```

然后在同一个终端里输入：

```bash
wheretoken
```

Homebrew、`go install` 和源码构建见 [其他安装方式](#其他安装方式)。

## 功能

### 统一用量

在一个界面里查看本机已有数据的各 coding agent 用量。

### 应用、厂家与模型

区分发出请求的应用、提供模型的厂家，以及具体模型。

### 历史用量

当日合计、连烧、缓存命中率。

### 本机仪表盘

在浏览器中查看同一份数据，服务只跑在这台电脑上。2×5 指标行末尾是当前周期的估价——点一下就能看到分厂家、分模型的明细——以及一句确定性的用户画像（高强度使用、多模型探索……），完全由本机数据按确定规则算出：分桶特征加固定短语库，不联网、不调模型，没有数据不会假装「轻量使用」。

### 命令行与 JSON

在终端查询，或导出归一化后的 JSON 供脚本使用。

whereToken 报告 token 数量。有公开标价时会附带 API 等价估价，不是订阅账单；没有标价不会写成 $0。`wheretoken pricing` 打印完整价目卡，含各厂家官方来源页和最近核验日期；`wheretoken pricing --usage` 把本机账本按模型对着同一张价目卡估价——分档 tokens 与单价逐行列出，未定价模型显示不可用，绝不写成 $0。

### 公开画像

把本机用量发布成脱敏快照：GitHub 亮/暗预览 SVG，加上静态交互页。页面在浏览器里是可交互的。数字本身是本机生成的公开快照，不是云端实时同步。不带命令的 `wheretoken` 只打本地报告，不上传。安装脚本也不会打开上传。`wheretoken profile refresh` 是一次明确的 PUT。`wheretoken profile refresh on` 打开开关，并只在 macOS 上安装用户级 launchd agent；`off` 关掉开关并卸掉该 agent。Linux 和 Windows 的公开主页刷新只在前台运行，命令为 `wheretoken profile refresh watch`。关机的机器不会发布；补上是 watch 下次醒来，或图形界面登录后的 RunAtLoad。没有图形会话的 SSH 不会跑这个 agent，`status` 可以显示 `scheduler=dead`。

用 `wheretoken profile refresh status --json` 分别检查采集与发布。`wheretoken profile refresh doctor` 会列出未核实的 UTC 日期和恢复方式。参见[自动刷新运维指南](docs/profile-refresh-reliability.md)。

```bash
wheretoken profile build ./public-profile
wheretoken profile validate ./public-profile --production
```

真实画像请在线生成。`--offline` 只用于测试和明确的本机快照；它会跳过 Cursor/Trae 账号用量。

GitHub Profile README 应链到预览图和 live page（不要把 SVG 本身当跳转目标）。见 `docs/public-profile.md`。

<p align="center">
  <a href="https://rainhuang0220.github.io/whereToken/profile-demo/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/media/public-profile-demo/preview-dark.svg?v=6d43c1f193eff56ffc9e4c18f8f275558417029d172492a574b0fb925ebb09e5-99138cc83121162ba697fedd0e1323fde9b507d536ad5a0e8fff95270f1f85e7">
      <source media="(prefers-color-scheme: light)" srcset="docs/media/public-profile-demo/preview-light.svg?v=6d43c1f193eff56ffc9e4c18f8f275558417029d172492a574b0fb925ebb09e5-99138cc83121162ba697fedd0e1323fde9b507d536ad5a0e8fff95270f1f85e7">
      <img src="docs/media/public-profile-demo/preview-light.svg?v=6d43c1f193eff56ffc9e4c18f8f275558417029d172492a574b0fb925ebb09e5-99138cc83121162ba697fedd0e1323fde9b507d536ad5a0e8fff95270f1f85e7" width="800" alt="whereToken 公开画像合成演示；点击打开交互演示">
    </picture>
  </a>
</p>

<p align="center">
  <sub>合成演示。你的快照来自你自己的机器。</sub>
</p>

#### 兼容：`wheretoken card`

`wheretoken card path.svg` 仍会从同一快照写出 800×576 Vibe Coding Wall。新 README 请优先用 `profile build`。

## 其他安装方式

Homebrew：

```bash
brew tap rainhuang0220/wheretoken
brew install wheretoken
```

如果本机已有 Go：

```bash
go install github.com/rainhuang0220/whereToken/cmd/wheretoken@latest
```

当前源码已内嵌本机仪表盘，直接构建即可运行。开发前端时，可用 `cd web && npm ci && npm run build` 构建，再把 `WHERETOKEN_WEB` 指向生成的 `web/dist` 绝对路径。

`npm/` 包装 **还没上 npm 源**。GitHub Release 二进制目前 **未签名**。

## 快速开始

```bash
wheretoken
```

<p align="center">
  <img src="docs/media/cli-kpi.png" alt="whereToken 命令行合计" width="720">
</p>

<table>
  <tr>
    <td width="50%" valign="top"><img src="docs/media/cli-tools.png" alt="按应用"></td>
    <td width="50%" valign="top"><img src="docs/media/cli-vendors.png" alt="按厂家"></td>
  </tr>
  <tr>
    <td align="center"><sub>按应用</sub></td>
    <td align="center"><sub>按厂家</sub></td>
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

`wheretoken doctor` 说明哪些 agent 被发现、用量是否完整。`wheretoken rebuild` 删除本机扫描缓存并重新读取 agent 数据。完整命令见 `wheretoken --help`。

想核对某天的数字，可以用 `wheretoken --offline --today --explain`。它列出未命中输入、缓存读取、缓存写入和输出，分别标明本机记录、账号明细、保留历史的贡献，并告诉你多少 Token 缺少完整单价。加 `--json` 可读取同一份明细。没有可确认用量时显示“不可用”。[核算与迁移说明](docs/accounting-design.md)

用 `wheretoken corrections` 查看 [Codex 本地重复计数更正](docs/token-accounting.md#mixed-codex-counters-parser-version-4)。如果同步提示历史记录需要核对，运行 `wheretoken sync reconcile --dry-run`，用脱敏后的每日汇总和已配对服务比对。预览不会改写远端数据。确认之前请阅读[迁移与撤销说明](docs/hosted-reconciliation.md)。

## 可选的私有账本同步

查看本机报告、执行 `wheretoken scan` 或打开 `wheretoken serve` 都不会更新 Hosted 用量或公开主页。安装和升级不会新增授权。各工具的采集与社区排行有各自的开关。

批准新的 `wheretoken login` 配对后，客户端会首次同步每日用量汇总，并尝试更新脱敏的公开主页快照。**只想配对**请用 `wheretoken login --no-sync`。手动运行 `wheretoken sync` 也会尝试这两项上传。

首次同步成功后，支持自动同步的客户端会为当前用户添加任务，每 30 分钟检查是否需要核对私有账本。它只读取已经保存在本机的用量，按差异同步汇总，仅在证据充分时纠错。任务不会刷新公开主页，也不会登录各工具。即使两端一致，工具未提供的日期仍可能缺失。提示词、代码、文件路径和原始日志都留在本机。

以前配对的设备可以用 `wheretoken sync auto on` 一次性授权。用 `wheretoken sync auto status` 查看上次结果，用 `wheretoken sync auto off` 停用。删除云端用量后，所有已连接设备的自动写入都会暂停。[自动核对、历史修复与恢复同步](docs/hosted-reconciliation.md#automatic-private-checks)

## 仪表盘

启动本机仪表盘：

```bash
wheretoken serve
```

仪表盘在本机运行，用于查看各 coding agent、厂家和模型的用量。页内刷新才会重新扫描；浏览器重载不会。

**窑** 是 whereToken 的窑炉吉祥物。

<p align="center">
  <img src="docs/media/dash-kiln.png" alt="窑，whereToken 的吉祥物" width="900">
</p>

## 在线演示

**<https://rainhuang0220.github.io/whereToken/>** —— 项目主页与可直接把玩的[仪表盘演示](https://rainhuang0220.github.io/whereToken/demo/)（内置合成样例账本，无需安装，无后端）。

公网站点是 GitHub Pages 纯静态部署，不读取你的机器。仪表盘演示和 `/profile-demo/` 使用虚构数据；`/profile/` 可以展示维护者主动发布的本机脱敏快照。**本机仪表盘**（`wheretoken serve`）只绑定 `127.0.0.1`，读取本机真实账本。另行授权的私有同步任务可以在仪表盘打开期间独立运行。GitHub Actions 不扫描你的本机账本。部署细节见 [`docs/deployment.md`](docs/deployment.md)。

## 支持的 coding agent

whereToken 读取各 coding agent 提供的用量信息。完整程度因工具而异，有时取决于应用是否已登录。

| Coding agent | 用量数据 | 认证 |
|--------------|----------|------|
| Claude Code | 完整 | 不需要 |
| Kimi Code | 完整 | 不需要 |
| Codex | 完整 | 不需要 |
| OpenCode | 完整 | 不需要 |
| Grok CLI | 完整 | 不需要 |
| MiniMax Agent | 完整 | 不需要 |
| OpenClaw | 完整 | 不需要 |
| Gemini CLI | 完整 | 不需要 |
| Qwen Code | 完整 | 不需要 |
| Cline | 完整 | 不需要 |
| Roo Code | 完整 | 不需要 |
| Kilo Code（旧版 VS Code + CLI `kilo.db`） | 完整 | 不需要 |
| ZCode（Z.ai ADE） | 完整 | 不需要 |
| Cursor | 部分；新增账号 Token 可能受上游 API 阻断 | 本地请求无需登录；密封账号会话需要 `cursor connect` |
| Trae / Trae CN / TRAE SOLO | 部分 | 需要 |

Cursor 的零配置采集是本机 `state.vscdb` 里的请求和回合。账号 token 在 Cursor 已经写入可读 JWT 时会直接请求。会话被封在操作系统密钥里时，默认扫描不读取该密钥，账号用量显示为不可用，请求和回合仍然保留。`wheretoken cursor connect` 记下这一次明确选择：macOS 由本进程向系统申请一次授权。Windows 的密封会话解封使用 Cursor 已经保存在当前账户下的 DPAPI 密钥，这一路径是实验性的，真实 Windows 登录尚未验收，不能当作已经全面支持。未签名升级可能再次询问。Linux 的密封会话仍不可用。macOS 密封会话需要在前台采集。后台报告 `AUTH_REQUIRED`，保留之前确认的账本数据。`cursor disconnect` 只删除这个选择，之后的扫描不再读取会话。它不会取消系统已经记住的允许。尚未记录账号主体的历史观测，不会在第一次连接某个账号时被认领、覆盖或合并。在终端里，`cursor connect` 会显示历史 token、日期范围和已记录日数，并说明现有快照是否足够证明账号关联。输入 `yes` 才会绑定并继续过滤用量采集。输入 `no` 则让旧历史保持独立。普通扫描不会认领，也不会询问。程序不要求用户自己创建证书，也不把系统密钥工具设成长期可读取 Cursor 密钥。把 `state.vscdb` 整份重读是文件索引的 full。沿用的历史观测保留原先的账号测量，单独记录，不与本地 `tokenCount` 相加。Trae 的 token 列需要那些应用在本机已登录。加密的 Trae 存储只汇报，不解密。Cline 和 Roo Code 只读 VS Code 系 `ui_messages.json` 里的 metrics，不读 settings 和对话正文。

**Cursor Billing V2 已知限制（v0.7.11）：** Cursor 私有个人账号接口可能返回 `availability: missing_team_id`，而登录账号无法发现任何团队，此时**无法继续刷新新增 Token**。whereToken 会明确报告 `ENDPOINT_UNAVAILABLE`；仅当此前的历史已由用户明确关联到当前账号时，仍展示最近一次验证过的历史用量。**该数字不代表实时同步成功。** `--offline` 不读取 macOS 钥匙串或查询云端。程序不会猜测 `teamId=0` 来跨越账号作用域；干净macOS首次系统授权和Windows密封会话真实采集也尚未完成验收。详见 [Cursor 数据来源说明](docs/data-sources.md#cursor)。

当某个 coding agent 没有提供可靠的用量信息时，whereToken 会标为不可用，而不是记成零。

各 agent 的读取方式见 [`docs/data-sources.md`](docs/data-sources.md)，归一化字段见 [`docs/token-accounting.md`](docs/token-accounting.md)。

### 目前不支持

Windsurf、GitHub Copilot、Continue、Aider、GLM/豆包第一方 CLI、Lingma 目前不受支持：还没有可安全读取的用量账本。发现配置目录不等于发现 usage。见 [`docs/provider-matrix.md`](docs/provider-matrix.md)。

## 工作原理

```text
Coding agents
      ↓
本地文件；部分 agent 还会使用它们自己的用量接口
      ↓
按来源适配
      ↓
归一化后的用量
      ↓
命令行 / 仪表盘 / JSON
```

whereToken 发现各 coding agent 的用量信息，把来源各异的记录归一成同一套表示，再通过命令行、仪表盘和 JSON 输出。再次扫描时只会把本机文件索引当缓存；`wheretoken rebuild` 会删掉该索引并重新读取各 agent。

它区分你使用的 **coding agent** 和实际提供模型的 **厂家**。

通过 Claude Code、由 MiniMax 模型完成的请求记为：

- **应用：** Claude Code
- **厂家：** MiniMax

## 隐私与安全

### 本机优先

whereToken 设计为在本机运行，不依赖 whereToken 云服务。本机优先仍是核心。

### 数据采集

本机分析留在这台电脑上。Community Rank 仅在设置了 `WHERETOKEN_COMMUNITY_URL` 时才会连远程；本仓库没有公开的排名服务地址，这是远程部署阻塞项。配置后只会上传**匿名每日合计**（参与者 UUID、本地日历日、token 数、可选的 API 等价估价、客户端版本）。没有标价会省略，不会写成 $0。不会上传提示词、会话、路径、request id、凭证、原始事件或 SQLite 索引。该模式下默认参加；`wheretoken community off`、`WHERETOKEN_COMMUNITY=0` 或 `DO_NOT_TRACK=1` 可关闭。排名的「累计」是这台客户端上传过的那些天，不是窑墙「全部」。这不是全球、全世界或全体 AI 用户排名。见 [`docs/community.md`](docs/community.md)。

### 数据来源

用量信息来自各 coding agent 提供的数据。大多数来源是本机应用数据。

Cursor 和 Trae 可能使用那些应用已经保存的可读会话，访问它们自己的接口，以获取本地文件中没有的 token 列。Cursor 上被封存的会话保持原样。零配置读到的请求和回合是本机活动，不是一份完整的账号 token 账本。

### 凭证

whereToken 不要求用户把 API key 粘贴进本程序。需要认证时，使用对应应用已经管理的本机数据或凭证。

### 安全策略

安全问题与安全策略见 [`SECURITY.md`](SECURITY.md)。不要在缺陷报告中附带 API key、会话令牌或其他秘密。

## 限制

whereToken 目前处于 **alpha**。

- Release 二进制目前 **未签名**（[`docs/macos-signing.md`](docs/macos-signing.md)）
- 目前未发布 npm 包
- 部分 agent 只提供不完整的用量信息
- 部分接入需要对应应用已登录
- 仪表盘界面目前以中文为主

## 文档

- 命令行参考：[`docs/wheretoken.1`](docs/wheretoken.1)
- 数据源：[`docs/data-sources.md`](docs/data-sources.md)
- Token 账本：[`docs/token-accounting.md`](docs/token-accounting.md)
- 估价：[`docs/cost.md`](docs/cost.md)
- 社区排名：[`docs/community.md`](docs/community.md)
- 公网部署：[`docs/deployment.md`](docs/deployment.md)
- 增加适配器：[`docs/adding-an-adapter.md`](docs/adding-an-adapter.md)
- JSON 输出格式：[`docs/cli-json.schema.json`](docs/cli-json.schema.json)
- 补全：[`completions/`](completions/)
- 安全策略：[`SECURITY.md`](SECURITY.md)
- 变更记录：[`CHANGELOG.md`](CHANGELOG.md)

完整命令行参考、环境变量、退出码和 JSON 输出格式见项目文档。

## 开发

```bash
go test ./...
make test
make ci
```

```bash
cd web && npm install && npm test && npm run build
go run ./cmd/wheretoken serve
```

## 同系列 Toolkit

| 工具 | 状态 | 简介 | GitHub |
| --- | --- | --- | --- |
| PlainList | 稳定发布 (v3.0.0) | 计划清单 | <https://github.com/rainhuang0220/PlainList> |
| Flow | 🔨 进行中 (30%) | 在线会议 | <https://github.com/rainhuang0220/Flow> |
| Untitled | 🔨 幻想中 (0%) | 私人网盘 | <https://github.com/rainhuang0220/Untitled> |
| DocxEditor | 🔨 进行中 (35%) | 文档编辑器 | <https://github.com/rainhuang0220/docxeditor> |
| ***whereToken*** | 🔨 进行中 (75%) | Token 用量看板 | <https://github.com/rainhuang0220/whereToken> |

## 许可证

[MIT](LICENSE)。
