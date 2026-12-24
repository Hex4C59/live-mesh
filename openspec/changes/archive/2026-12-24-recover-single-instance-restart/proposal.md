# Proposal

## Why

[M2.6b](../archive/2026-12-23-persist-live-control-state/proposal.md) 已将场次、版本、观看授权、麦位、媒体引用、命令结果与媒体调用意图原子写入 PostgreSQL，但为避免重启后盲目重开或遗留幽灵状态，M2.6b 在启动检查中对存在活动场次或未决操作的控制库统一返回 `CONTROL_RECOVERY_REQUIRED` 并拒绝就绪。当单个 Go 后台进程意外退出时，房间无法自动接续原有场次与未决撤权，也无法完成进入 M3 前的三次进程终止重启演练。

## What Changes

**M2.6c · Draft 待确认**　在 M2.6b 既有 PostgreSQL 控制表结构与 M2.6a 快照协议基础上，实现单个 Go 后台实例意外退出后的启动恢复与状态核对，使后台能在安全清理失效在线态后直接就绪并接续原场次。

| 后台终止时的状态 | 重启后的预期行为 |
| --- | --- |
| 发布结果未回（`PREPARING`，`P1` 在途/未决） | 正常就绪，保留原 `L1`、`P1` 与已提交的 `media_ref`；**不自动重新发布**；未知结果保持未决；匹配的迟到就绪通知仍可推进 `L1` 进入 `LIVE`（不重发私有发布接入）；主播重新登录进房可查 `op P1`/`result K` 或执行 `stop L1` |
| 直播中（`LIVE`） | 正常就绪，恢复原 `L1`、`revision` 与 `media_ref`；在线名单为空，不恢复旧在线成员；自动终止重启前的旧观看授权和旧麦位（登记必要的撤权意图）；主播和观众重新登录进房收到含 `L1 LIVE` 的完整快照，观众自动申请全新观看编号并可继续互动、查榜与申请上麦 |
| 已关播但撤权未确认（`ENDED`，`S1` 未决） | 正常就绪，`L1` 保持 `ENDED` 并拒绝任何新观看、上麦或发布授权；已派发 `S1` 保持未决不盲目重发，仅未派发 `INTENT` 的 `S1` 可补发一次；主播可直接开新场 `L2`，迟到的 `S1` 确认只更新 `S1` 且不影响 `L2` |
| 控制库未初始化或状态损坏 | 继续拒绝就绪（`CONTROL_NOT_INITIALIZED` / `INVALID_CONTROL_STATE`），非零退出、不监听、不删改数据、不派发任务 |
| 客户端感知后台重启 | 旧会话恢复凭据与 `event_seq` 游标被新进程拒绝；客户端停止自动恢复并提示重新认证；普通登录加 `JoinRoom` 后获得完整快照与新基线，后续本进程内短暂断线继续复用 M2.6a 补发与快照流程 |

- 在 `server/internal/controlstore` 新增事务化启动恢复接口（`RecoverRoom`），在 5 秒启动预算内校验结构不变量、装载活动场次及未决操作，并在同一事务中将重启前失效的在线观看与麦位状态核对收敛、按需登记 `REVOKE_WATCH` / `REVOKE_MIC` 意图。
- 在 `server/internal/room` 与 `server/internal/gateway` 装配恢复后的场次、历史操作、命令结果、互动资格快照与榜单新实例绑定，并向本机模拟适配器回填恢复场次的 `media_ref`（不触发新的 `Publish` 调用），支持迟到通知回填与未派发撤权意图的单次派发。
- 本次**无破坏性协议变更、无破坏性数据库表结构变更**，沿用 M2.6b 已升级的 PostgreSQL schema 与业务信令 v1。

## Capabilities

### New Capabilities

- [`single-instance-restart-recovery`](specs/single-instance-restart-recovery/spec.md) 定义单实例重启时的场次恢复、失效观看与麦位核对、未决操作处理、客户端快照衔接及三次真实进程终止重启演练。

### Modified Capabilities

- [`live-control-persistence`](specs/live-control-persistence/spec.md) 将 AC-54 的启动门禁更新为允许合法的活动或未决控制库进入单实例重启恢复，仅对未初始化和损坏库拒绝就绪。
- [`room-control-recovery`](specs/room-control-recovery/spec.md) 更新 AC-41，明确后台重启恢复活动或未决场次后仍拒绝旧恢复凭据与旧游标，须普通认证并通过 `JoinRoom` 完整快照接续。
- [`live-lifecycle`](specs/live-lifecycle/spec.md) 补充主播在后台重启后重新进房接管原 `PREPARING` / `LIVE` 场次的边界（AC-74）。

## Impact

影响 [Go 控制存储](../../../server/internal/controlstore/AGENTS.md)、[房间 Actor 与媒体适配](../../../server/internal/room/AGENTS.md)、[网关与启动入口](../../../server/internal/gateway/AGENTS.md)、`server/main.go`、`server/internal/adapters/mock.go` 以及 `dbtest` / `sessiontest` 回归测试。Windows 客户端沿用 M2.6a/M2.6b 已验收的重连拒绝与普通登录快照流程，无需协议升级。

**待集中确认**　请重点确认以下三项边界设计，以及全部编号场景（`AC-64`～`AC-74` + 修订 `AC-41`、`AC-54`）与[任务清单](tasks.md)：
1. **重启不自动发布**：`PREPARING` 场次重启后无论 `P1` 是 `INTENT` 还是 `DISPATCHED`/`UNCERTAIN`，均不自动触发新的 `Publish` 调用，统一保留 `L1` 与 `P1` 等待迟到通知或由主播显式 `stop L1`。
2. **重启统一收敛旧观看与旧麦位**：服务端重启意味着旧连接全部消失，启动恢复直接终止崩溃前所有在途/已获准的观看授权和麦位申请（不再跨重启延续 10 秒观看恢复窗口），按需登记撤权意图；观众重启后重新进房直接申请新观看编号。
3. **仅未派发的撤权意图可补发一次**：已派发的 `REVOKE_LIVE`/`REVOKE_WATCH`/`REVOKE_MIC` 跨重启保持 `UNCERTAIN`/`PENDING`，等待迟到确认而不盲目重发；仅已提交但从未取得派发资格（`INTENT`）的撤权操作可在启动后安全派发一次。
