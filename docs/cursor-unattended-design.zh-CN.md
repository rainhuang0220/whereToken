# Cursor 独立授权和自动补采方案评审

2026-12-16，基于 v0.7.22。本文是设计提案。未注册应用，未使用真实账号测试新的授权，也没有变更现有采集权限。

## 用户能期待什么

| 模式 | 关闭浏览器和终端后 | 证据范围 |
| --- | --- | --- |
| 0.7.22 浏览器扩展 | 浏览器进程退出后暂停。启动时重试最近 31 个 UTC 日期 | 个人 CSV 中有计量的行，无法证明空白日为零 |
| 拟议的个人只读授权 | 用户会话可运行、系统允许取用本应用授权时按计划采集。关机、睡眠、离线后追补 | 取决于个人用量权限、分页完整性及服务端留存期限 |
| 有报告权限的团队 | 可在团队控制的主机上独立运行 | 管理接口许可范围内的成员用量。不能直接认领同一人的个人账本 |
| 本地日志、SDK 钩子 | 系统恢复后扫描已保存的计量事件 | 仅包含留下计量数据的调用，不能据此宣称覆盖所有云端 Bot |

## 授权的验收条件

1. 提供方允许 whereToken 作为原生公共客户端注册，明确允许发布。外部浏览器授权，使用 PKCE、一次性 state 和严格匹配的回调。客户端不分发共享密钥。
2. 用测试账号确认授权能取得稳定账号标识、个人历史事件、输入、输出、缓存读写、模型、时间及分页终止证明。单独验证套餐、Bot 额度的可用性。用户可拒绝额外权限。只有百分比时只能展示额度。
3. 验证授权范围不含启动 Agent、修改账号、访问代码等无关操作。验证撤销与刷新语义。没有个人历史权限时，授权成功也不能标为“用量已连接”。
4. 需要在仓库中明确划分应用自有授权与外部应用凭据的边界。当前规则禁止访问钥匙串和其他凭据源。后续若准许自有授权存储，限制到本应用独立服务名与账号，macOS 用 Keychain，Windows 用 Credential Manager，Linux 用 Secret Service。不可用时暂停，不明文降级。原有桌面密封会话仍限前台。
5. 只支持保密客户端时，单独评估自托管服务或可选后端的权限与数据处理。若提供方没有个人用量权限，中转服务无法补足。

依据见 [Cursor 个人版答复](https://forum.cursor.com/t/usage-api-cli-command/160967)、[Grok Build OAuth](https://docs.grok.com/build/agents-window/security/oauth-applications)、[权限表](https://docs.grok.com/build/agents-window/security/api-keys)、[团队 Admin API](https://docs.grok.com/build/agents-window/account/teams/admin-api)、[原生应用授权规范](https://www.rfc-editor.org/rfc/rfc8252.html#section-8.5)。Grok Build 的文档不能证明 Cursor 桌面登录的有效期。

## 本地采集与恢复

- 将用量采集与公开主页发布分开。建议使用 macOS LaunchAgent、Windows 任务计划、Linux systemd 用户定时器执行同一个短任务。关闭公开主页不应禁用本地采集。
- 每个账号只允许一次刷新。按授权返回的过期时间提前续期，凭据轮换时先确认新授权已持久化。旧授权已作废而新授权未能保存时，明确报告需要恢复，禁止并发重试。
- 分别记录最近尝试、最近成功、最后完整覆盖日期和已知缺口。先补近期，再按缺口回查。分页中断、总数变化、格式变化或旧数据回退时保留旧值，不推进完整覆盖日期。按 UTC 采集，按用户时区汇总。
- 网络错误退避重试，限流尊重 Retry-After。401 在有自有授权时只续期一次。403 单独识别权限或策略问题。只有明确撤销、不可恢复的授权失效才提示重新连接。未验证的跳转不直接判定失效。
- Cursor 总量内含 Grok Bot。Grok CLI 独立统计。额度有单独的来源和时间。没有稳定事件 ID 时，不能把本地、SDK、CSV 和账号接口的同一批数据直接相加。

## 0.7.22 中已复现的拒绝合并

使用临时 Go 测试和独立账本，调用 ImportBrowserExport，未访问真实凭据。首次明确点击，后续自动同步，输入为同一组合成事件的前缀。

| 初次已入账 | 下次拿到 | 0.7.22 结果 |
| --- | --- | --- |
| 1 或 2 条 | 包含全部旧行的 4 条 | 重叠不足 3 条，拒绝合并 |
| 3 条 | 包含全部旧行的 4 条 | 匹配 3 条，增加 1 条 |
| 1、2 或 3 条 | 间隔 60 天以上，完全不重叠 | 拒绝合并 |

原因见[导入条件](../internal/ledger/cursor_export.go#L163)和[浏览器窗口](../internal/cli/cursorbrowser/worker.js#L31)。浏览器 CSV 没有账号 ID。不能仅通过降低行数门槛处理这个问题。

0.7.23 候选版继续隔离浏览器专属账本。只有 1 或 2 条计量记录时，要求单次导出完整重现每一条历史才接受后续记录。已关联账号和手动导入仍需至少 3 条匹配。断档时按第三条最近记录（不足三条时按最早一条）扩大查询，最多 366 个 UTC 日期。遇到账号切换、无重叠或历史不可重取时保留原账本，单独提示核对。长期以提供方可验证的账号身份分账。

发布前覆盖首次只有 1 条、长期离线、账号切换、手动撤销、锁屏、双进程刷新、轮换写入失败、缺页、限流、跨时区、重复运行和升级。验收标准是可验证的覆盖范围和账本一致性。

参见[七个项目的固定版本源码](cursor-usage-research.md)。OpenUsage 的[登录流程](https://github.com/robinebers/openusage/blob/cfe5f9439bffc8ebfc9b0bbac7e840c7c1b39438/Sources/OpenUsage/Services/DeviceProviderLogins.swift#L173)、[续期调度](https://github.com/robinebers/openusage/blob/cfe5f9439bffc8ebfc9b0bbac7e840c7c1b39438/Sources/OpenUsage/Providers/AccountProviderRuntime.swift#L329)和[历史分页](https://github.com/robinebers/openusage/blob/cfe5f9439bffc8ebfc9b0bbac7e840c7c1b39438/Sources/OpenUsage/Providers/Cursor/CursorHistorySource.swift#L71)分别支持三项不同能力。前两项无法证明第三方只读权限已经开放。
