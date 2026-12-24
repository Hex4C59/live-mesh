# Proposal

## Why

[M2 联合验收](../../../docs/m2-joint-acceptance.md)与 [M2.6c 单实例重启恢复](../archive/2026-12-24-recover-single-instance-restart/proposal.md)已验证单个 Go 后台进程在缓存、互动、榜单、热点保护、客户端断线恢复与进程崩溃重启上的闭环。但单实例仍存在两类单点风险：

1. **接入与状态耦合**：所有客户端必须连到同一个 Go 进程，网关进程故障会同时中断房间状态持有与所有在线连接。
2. **多实例脑裂风险**：在引入两个及以上 Go 实例后，若没有持久租约与单调递增的持有者代次（`owner_epoch`），发生网络分区或 GC 停顿的旧房间持有者可能继续向 PostgreSQL 写入过期决定，或处理迟到的媒体回调，导致同一房间出现双活状态或重复活动场次。

按 [ROADMAP §M3](../../../ROADMAP.md#m3--业务路由与故障恢复) 与 [ARCHITECTURE §业务故障恢复](../../../ARCHITECTURE.md#业务故障恢复)，需要建立至少两个 Go 实例的跨网关路由、持久租约与故障接管能力，并在无破坏性客户端协议变更的前提下，让多个 Windows C++ 客户端可透明接入任意网关实例。

## What Changes

**M3 · Draft 待确认**　引入多实例业务路由与房间持有者故障接管框架，保持业务信令 v1 线协议与 Windows C++ 客户端零破坏性变更。

| 维度 | 核心变更 |
| --- | --- |
| **PostgreSQL 房间租约与代次（Schema v3）** | 在 `room_controls` 新增 `owner_id`、`owner_epoch`（严格单调递增）与 `lease_until`，经幂等 `livemesh room init` 升级；所有房间控制写入和意图提交均须附带条件 `owner_id` + `owner_epoch` + `control_version`（fencing）；旧持有者续租失败立即停止写入并下线本地 Actor |
| **Redis 路由索引与跨网关会话互斥** | 用 Redis 维护 `room -> (owner_id, owner_epoch, lease_until)` 路由缓存与 `user -> (instance_id, session_id)` 跨网关单会话互斥索引（带 TTL 与心跳续期）；同一账号在不同网关建立第二条普通连接时仍拒绝并保留原会话 |
| **NATS 定向转发与事件分发** | 引入 NATS 作为实例间控制请求与房间事件的轻量消息总线（生产连外部 NATS，测试内置嵌入式 `nats-server`）：非持有者网关通过 NATS 定向转发房间控制/互动请求至当前 Owner，Owner 通过 NATS 向各订阅网关广播房间事件与私发定向消息；各网关维持本地 `event_seq` 补发与缺口快照恢复 |
| **故障接管与反例隔离** | 分别覆盖网关实例崩溃、房间 Owner 崩溃/失联接管、旧 Owner 过期写入与迟到媒体回调拦截、外部媒体适配器失联时保留互动与 `StopLive` 入口；新 Owner 复用 M2.6c `RecoverRoom` 从已提交 PostgreSQL 重建 Actor，不盲目重发发布或恢复已失联成员 |
| **跨实例关联日志与观测基础** | 全链路日志与内部信封统一透传 `request_id`、`command_id`、`instance_id`、`owner_epoch`，记录接管耗时、事件缺口与未决操作；严格延续脱敏边界（无凭据、私有接入、完整会话号、DSN/连接串） |

- **依赖引入**：在 `go.mod` 引入 `github.com/nats-io/nats.go`（运行时客户端）与 `github.com/nats-io/nats-server/v2/server`（测试内嵌 NATS 服务器，支持离线可重复多实例回归）。
- **单实例向后兼容**：未配置 NATS/多实例模式时，单实例本机模式（`--instance-id` 可选，默认单机内存租约或本地模式）保持 M1/M2 全部既有测试行为不变。
- **客户端协议零破坏**：Windows C++ 客户端无需修改 v1 Protobuf 字段，可自由连接实例 A 或实例 B，体验一致的房间状态、互动、榜单与断线重连快照流程。

## Capabilities

### New Capabilities

- [`multi-instance-routing`](specs/multi-instance-routing/spec.md) 定义 PostgreSQL 房间租约与代次防脑裂、Redis 路由索引与跨网关会话互斥、NATS 定向转发与事件分发、网关与 Owner 故障接管、旧持有者反例隔离及跨实例关联追踪（`AC-75`～`AC-86`）。

### Modified Capabilities

- [`live-control-persistence`](specs/live-control-persistence/spec.md) 扩展 `AC-44` 与 `AC-53`：在 `room_controls` 升级至 Schema v3（含 `owner_id`、`owner_epoch`、`lease_until`）时保留已有房间资料与业务记录，并要求多实例模式下的所有控制写事务以 `owner_id` + `owner_epoch` + `control_version` 作为原子条件。

## Impact

影响：
- `go.mod` / `go.sum`（新增 NATS 客户端与测试内嵌服务端依赖）
- [Go 控制存储](../../../server/internal/controlstore/AGENTS.md)（Schema v3 租约列、租约抢占/续期/释放、`owner_epoch` 条件写 fencing）
- 新增 `server/internal/cluster/`（Redis 路由索引、跨网关会话互斥、NATS 请求转发与事件总线封装）
- [房间 Actor](../../../server/internal/room/AGENTS.md)（Owner 租约看门狗、失租下线、远端网关代理调用、接管重建）
- [网关与启动入口](../../../server/internal/gateway/AGENTS.md) 与 `server/main.go`（`--instance-id`、`--nats-url`、跨网关转发、事件订阅与全链路关联日志）
- 新增多实例 `dbtest` / `sessiontest` 故障注入演练（2+ 真实 Go 进程 + Windows C++ 客户端跨实例联调）

**待集中确认**　请重点确认以下四项关键边界，以及全部编号场景（`AC-75`～`AC-86` + 修订 `AC-44`、`AC-53`）与[任务清单](tasks.md)：
1. **租约权威与代次来源**：PostgreSQL `room_controls` 作为房间租约与 `owner_epoch` 的唯一真相源；Redis 仅作路由加速缓存与跨网关会话互斥索引，Redis 失效或陈旧时由 PostgreSQL 租约表兜底纠正，不引入独立 ZooKeeper/etcd。
2. **NATS 部署与测试策略**：生产/联调支持通过 `--nats-url` 连接外部 NATS；自动化测试通过内嵌 `nats-server/v2` 在本机回环随机端口启动，确保无需额外手工安装服务即可稳定执行多实例故障回归。
3. **跨网关成员归属与断线清理**：每个在线成员在 Owner Actor 侧记录其所属 `gateway_id`；当某网关实例崩溃或心跳租约超时，Owner 自动批量清理该失联网关上的成员、释放其麦位并按需登记撤权意图，受影响客户端重连至存活网关后走普通登录 + `JoinRoom` 完整快照接续（不跨网关迁移内存级 `resume_token`）。
4. **租约时长与接管预算**：默认租约 TTL 为 `6s`、续期间隔 `2s`（测试可通过可控时钟或短参数覆盖，如 `1.5s` TTL / `500ms` 续期），目标在 Owner 进程终止后租约到期起 `<= 2s` 内由存活实例完成接管并对外恢复服务。
