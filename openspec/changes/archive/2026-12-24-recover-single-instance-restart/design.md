# Design

## Context

[M2.6b](../archive/2026-12-23-persist-live-control-state/design.md) 已将 6 张核心控制表（`room_controls`、`live_broadcasts`、`control_operations`、`watch_grants`、`mic_applications`、`control_commands`）纳入 PostgreSQL 原子事务，但 `controlstore.Open` 内部的 `checkStartupConn` 仍将以下三种合法未结清状态一律拦截为 `CONTROL_RECOVERY_REQUIRED`：
1. 存在 `PREPARING` 或 `LIVE` 活动场次；
2. 存在 `status IN ('PROCESSING','PENDING')` 或 `dispatch_state IN ('INTENT','DISPATCHED','UNCERTAIN')` 的未决操作；
3. 存在未终止的 `watch_grants` 或 `mic_applications`。

同时，当前内存模型存在三个重启缺口：
- [房间 Actor](../../../server/internal/room/actor.go) 启动时只从 `RoomState` 读取编号上界与 `control_version`，不加载活动 `live_broadcasts`、未决 `control_operations` 或已归档的 `watch_grants`/`mic_applications` 查询视图；
- [模拟适配器](../../../server/internal/adapters/mock.go) 内部 `simulation.live` 为纯内存映射，重启后若不回填恢复场次的 `media_ref`，新进房观众申请观看或连麦时会因 `s.live[j.LiveID] != j.Reference` 被拒绝；
- [互动与榜单服务](../../../server/internal/gateway/server.go) 仅在运行时 `LIVE` 转换瞬间发布资格快照和绑定实例，重启直接处于 `LIVE` 时需要同步建立新进程的互动资格快照和独立榜单实例绑定。

## Goals / Non-Goals

- **Goals**：
  - 在不改动 PostgreSQL 表结构与 Protobuf 线协议的前提下，实现单实例重启后的事务化控制态恢复。
  - 严格满足「不重复发布、不恢复旧在线名单、已关播拒授、未知结果保持未决、迟到通知只更新原操作」五条 M3 准入红线。
  - 启动恢复受 `StartupBudget`（5 秒）约束，恢复完成后立即对外开放监听并无缝衔接 M2.6a 客户端快照与断线恢复。
- **Non-Goals**：
  - 不做多实例租约、`owner_epoch`、跨实例路由或 NATS 转发（留给 M3）。
  - 不恢复崩溃前的 TCP/WS 连接、恢复凭据、事件补发历史、内存队列、私有接入值或内存点赞/弹幕计数。
  - 不引入外部媒体服务的真实拉取接口（本机仍通过模拟适配器接口和受控测试注入验证迟到通知与撤权）。

## Decisions

### 1. 启动恢复状态机（`controlstore.RecoverRoom`）

将 `controlstore.Open` 的启动路径从「只读门禁」升级为「结构校验 + 事务化恢复」，总预算仍为 5 秒（`StartupBudget`）：

1. **只读结构与不变量检查（沿用并收紧）**：
   - 缺任意控制表或缺失 `room_controls` 行 → 返回 `CONTROL_NOT_INITIALIZED`；
   - 存在超过 1 场活动场次、`active_live_id` 与 `live_broadcasts` 不一致、编号/版本倒挂、外键或非法枚举 → 返回 `INVALID_CONTROL_STATE`，绝不修改任何记录。
2. **单事务收敛与装载（仅当存在活动场次或未决记录时写库）**：
   - 在事务内 `SELECT ... FROM room_controls WHERE room_id = $1 FOR UPDATE` 锁定房间控制头。
   - **收敛过期/失效的在线态（仅因为旧进程已终止，无任何旧连接存活）**：
     - `mic_applications`：将所有 `state IN ('WAITING', 'RESERVED', 'ACTIVE')` 更新为 `ENDED`（`reason = 'SERVER_RESTARTED'`，递增 `revision`）。若原有 `ACTIVE` 公开席位，递增对应 `live_broadcasts.seat_revision`（对外变为空席）。若原状态为 `RESERVED` 且对应 `REQUEST_MIC` 操作已 `DISPATCHED`/`UNCERTAIN`，或原状态为 `ACTIVE`，且尚无撤权操作，则在同事务登记一条 `REVOKE_MIC` 意图（`status = 'PROCESSING'`, `dispatch_state = 'INTENT'`）。
     - `watch_grants`：将所有 `state IN ('REQUESTING', 'GRANTED', 'RECOVERABLE', 'RENEWING')` 更新为 `EXPIRED`（`reason = 'SERVER_RESTARTED'`，递增 `revision`）。若原状态为 `GRANTED`/`RECOVERABLE`，或在途 `REQUEST_WATCH`/`RENEW_WATCH` 已 `DISPATCHED`/`UNCERTAIN`，且尚无撤权操作，则在同事务登记一条 `REVOKE_WATCH` 意图（`status = 'PROCESSING'`, `dispatch_state = 'INTENT'`）。
     - 若上述收敛产生任何写入，按原版本原子递增 `room_controls.control_version`。
   - **核对所有未决 `control_operations`**：
     - `PUBLISH`：
       - 若 `dispatch_state IN ('DISPATCHED', 'UNCERTAIN')`：标记 `dispatch_state = 'UNCERTAIN'`，若 `now >= deadline` 或已跨进程失联则将 `status` 标为 `PENDING`（`reason = 'PUBLISH_UNCONFIRMED'`，保留原 `deadline` 与 `media_ref`），**绝不重新派发**；
       - 若 `dispatch_state = 'INTENT'`（崩溃前从未派发）：同样**不自动派发**，保留 `L1` 在 `PREPARING`，将 `P1` 标为 `PENDING`（`reason = 'PUBLISH_UNCONFIRMED'`），由主播显式 `stop L1` 或核对。
     - `REVOKE_LIVE` / `REVOKE_WATCH` / `REVOKE_MIC`：
       - 若 `dispatch_state IN ('DISPATCHED', 'UNCERTAIN')`：标记 `dispatch_state = 'UNCERTAIN'`、状态保持 `PENDING`（若仍为 `PROCESSING` 且已跨进程则转为 `PENDING`），不盲目重发，允许后续匹配迟到确认完成；
       - 若 `dispatch_state = 'INTENT'`（含刚在本次重启收敛中新登记的撤权意图）：保留为 `INTENT` 返回给 Actor，在启动后通过标准「先条件取得 `DISPATCHED` 再调用媒体适配器」路径安全派发一次。
     - 其余旧 `REQUEST_WATCH` / `RENEW_WATCH` / `REQUEST_MIC` 未决操作：因对应观看/麦位已收敛终止，若原为 `INTENT` 则标为 `CANCELLED`；若已 `DISPATCHED`/`UNCERTAIN` 则标记 `UNCERTAIN` + `CANCELLED`（若收到迟到成功通知，仅触发必要撤权而绝不恢复权限）。
3. **返回 `RecoverySnapshot` 给 `room.Actor`**：
   - 包含最新 `RoomState`、当前活动 `LiveRecord`（如有）、最近一场已结束 `LiveRecord`（当无活动场次时用于 `Joined` 视图与历史查询）、所有需要跟踪的未决/近期 `OperationRecord`、以及可查询的 `WatchRecord`/`MicRecord` 索引（冷历史查询继续按需回查 PostgreSQL，不强求全量常驻内存）。

### 2. 房间 Actor 与网关启动装配

```mermaid
flowchart TD
    S["server 启动"] --> P["roomstore.Load 读取房间资料"]
    P --> R["controlstore.OpenAndRecover (5s 预算)"]
    R -->|缺表/缺行| E1["START_FAILED CONTROL_NOT_INITIALIZED"]
    R -->|不变量破坏| E2["START_FAILED INVALID_CONTROL_STATE"]
    R -->|恢复成功| A["room.NewWithRecovery 装载场次与未决操作"]
    A --> M["模拟适配器回填恢复场次的 media_ref（不触发 Publish）"]
    M --> I["若恢复为 LIVE：初始化互动资格快照 + 新榜单实例绑定"]
    I --> D["派发启动恢复中待执行的 INTENT 撤权任务"]
    D --> L["gateway.Listen 输出 READY"]
```

- **在线名单与序号归零**：`members` 为空，`room_revision = 0`，`event_seq = 0`，`history` 为空，网关恢复凭据表为空。旧客户端携带旧凭据发 `Resume` 时，沿用 M2.6a 规则直接返回 `INVALID_RESUME_TOKEN`；普通登录加 `JoinRoom` 收到完整 `Joined` 快照，包含恢复后的 `live`（`PREPARING` / `LIVE` / `ENDED`、`live_revision`）、空 `mic`（`seat_revision`）、`like_total = 0` 和新的 `event_seq` 基线。
- **跨重启历史查询兜底**：`GetOperation`（`op`）、`GetWatchStatus`（`watch-status`）、`GetMicStatus`（`mic-status`）与 `GetCommandResult`（`result`）在内存缓存未命中时，直接按房间、身份和目标编号回查 PostgreSQL（遵守 2 秒在线预算与权限边界），确保重启前任意历史场次的操作、观看和麦位记录都可核对。
- **迟到通知路由**：Actor 恢复的未决操作表保留 `operation_id -> OperationRecord` 映射及原 `live_id`、`media_ref`、`generation`。当匹配且仍未决的迟到通知到达时：
  - 若是 `PREPARING` 场次 `P1` 收到匹配的 `Ready`（含 `room_id`、`live_id`、`operation_id`、`media_ref` 匹配）：在 PostgreSQL 原子提交 `L1 -> LIVE` 与 `P1 -> SUCCEEDED`，发布公开 `LiveSnapshot(LIVE)`，初始化互动与榜单，为当前在房观众自动发起新观看申请；**绝不向任何连接发送或重发私有发布接入**。
  - 若是 `S1`（`REVOKE_LIVE`）或个人撤权收到匹配的 `Revoked`：仅原子更新该未决操作为 `SUCCEEDED`，绝不改变当前已新开的 `L2` 场次状态或版本。

### 3. 模拟适配器回填（仅本地/测试）

- 为 `room.Media` 定义可选的 `SeededMedia`（或 `SeedLive(liveID, mediaRef string)`）能力接口；`adapters.Mock` 实现该接口，在 `Run` 启动前将恢复出的活动场次 `live_id -> media_ref`（仅当 `media_ref != ""`）预置进 `simulation.live`。
- 该预置**不产生任何 `Publish` 调用或回调事件**，仅使重启后新进房的观众向恢复中的 `L1` 申请观看/连麦以及主播执行 `stop L1` 时，模拟适配器能够识别已存在的 `media_ref` 并正常返回新接入或撤权确认。

### 4. 可替代方案与代价

| 选择 | 理由与代价 |
| --- | --- |
| 启动收敛统一终止旧观看（不跨重启续期 10 秒窗口） | 旧进程崩溃时间不可控且所有连接已断开；统一终止并登记撤权意图，观众重进直接走新申请，彻底消除跨重启时钟漂移和旧私有接入复用风险。代价是崩溃瞬间在线的观众重进后会获得新观看编号 `W_next` 而非沿用 `W1`。 |
| `PREPARING` 重启不自动重发 `Publish` | 满足「绝不重复发布」红线；即便 `P1` 曾停在 `INTENT`，也不在无人值守重启时隐式开播，保持 `PREPARING + PENDING` 等待明确通知或主播关播。 |
| 历史查询按需回查 PostgreSQL | 避免启动时把全量历史 `control_operations`/`watch_grants`/`mic_applications` 全部加载进内存，保持启动时间与内存有界，同时保证历史编号跨重启可查。 |

## Risks / Trade-offs

- **并发启动双实例防护**：M2.6c 仍限定单实例运行（多实例租约与 `owner_epoch` 归 M3）。通过 `room_controls FOR UPDATE` 保证单次恢复事务原子性，并继续在文档与验收中明确单实例边界。
- **重启后点赞与榜单计数**：崩溃前内存中的本场总赞和未刷入 Redis 的计分批不恢复；恢复为 `LIVE` 的 `L1` 在新进程从 `like_total = 0` 与新榜单实例标识开始，确保不重复计分、不污染旧键，并在验收记录中明确标注此边界。
- **撤权意图派发时机**：恢复出的 `INTENT` 撤权在 Actor 启动循环后异步执行，受原有 2 秒单次事务预算和 5 秒停机回收约束；若派发时存储短暂不可用，保持 `INTENT` 供后续核对，不阻塞服务器就绪或健康连接心跳。
