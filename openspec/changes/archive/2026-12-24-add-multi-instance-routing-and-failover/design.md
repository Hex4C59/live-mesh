# Design: 多实例业务路由、持久租约与故障接管（M3）

## 1. 总体拓扑与职责边界

M3 在 M2 已验收的单实例架构上引入水平可扩展的**无状态接入网关 + 单房单持有者（Room Owner）Actor** 混合节点模型：每个 Go 进程同时具备**网关（Gateway）**角色和潜在的**房间持有者（Room Owner）**能力，通过 PostgreSQL 租约决定某个房间当前由哪个实例持有。

```mermaid
flowchart LR
    C1["C++ 客户端 A (主播)"] -->|WS v1| GW1["Go 实例 I1 (Gateway + Room 1001 Owner, epoch=E)"]
    C2["C++ 客户端 B (观众)"] -->|WS v1| GW2["Go 实例 I2 (Gateway)"]
    GW2 <-->|"NATS 定向请求 / 事件分发"| GW1
    GW1 <-->|"租约抢占/续期 + Fencing 事务写入"| PG[("PostgreSQL (控制库 v3)")]
    GW2 -.->|"路由 miss 时读取/尝试抢占租约"| PG
    GW1 <-->|"房间路由缓存 + 跨网关会话互斥 + 榜单"| RD[("Redis")]
    GW2 <-->|"路由查询 + 跨网关会话互斥 + 榜单"| RD
    GW1 <-->|"模拟媒体适配器 (带 owner_epoch)"| MA["Media Adapter"]
```

核心设计原则：
1. **PostgreSQL 是租约与控制态的唯一权威**：房间归属 `(owner_id, owner_epoch, lease_until)` 与 `control_version` 位于同一行 `room_controls`，所有关键写操作在单事务内同时校验三元组 `(owner_id, owner_epoch, control_version)`。
2. **Redis 是易失路由与会话互斥层**：保存房间路由缓存与跨网关活跃会话锁；Redis 不可用或陈旧时，路由自动回退 PostgreSQL 查权威持有者，绝不因 Redis 过期造成双主。
3. **NATS 是低延迟实例间消息总线**：承担跨网关命令转发（Request-Reply）与房间事件分发（Pub-Sub）；不作为持久化消息队列，消息丢失由控制态持久化（命令号去重）与事件序号缺口（快照恢复）兜底。
4. **客户端零感知**：外部 WebSocket + Protobuf v1 协议保持不变。客户端连向任意网关实例，均看到一致的已提交房间状态。

## 2. PostgreSQL Schema v3 与 Fencing 写入

### 2.1 表结构增量（`room_controls`）

在 M2.6b 的 Schema v2 基础上，经幂等命令 `livemesh room init` 升级至 Schema v3，为 `room_controls` 表新增三列（带安全默认值，不破坏已有行）：

| 列名 | 类型 | 约束与默认值 | 说明 |
| --- | --- | --- | --- |
| `owner_id` | `TEXT` | `NOT NULL DEFAULT ''` | 当前房间持有者实例标识（空串表示无主） |
| `owner_epoch` | `BIGINT` | `NOT NULL DEFAULT 0` | 严格单调递增的持有者代次，每次新主接管或同实例失租后重新抢占均 `+1` |
| `lease_until` | `TIMESTAMPTZ` | `NOT NULL DEFAULT TIMESTAMPTZ 'epoch'` | 租约到期时间（以数据库服务端 `NOW()` 为准，避免跨机时钟漂移） |

### 2.2 租约操作原语

所有租约时间判定均以 PostgreSQL 服务端 `NOW()` 为统一时钟基准：

- **抢占/接管（`AcquireRoomLease`）**：
  ```sql
  UPDATE room_controls
  SET owner_id = $2,
      owner_epoch = owner_epoch + 1,
      lease_until = NOW() + ($3 * INTERVAL '1 millisecond'),
      updated_at = NOW()
  WHERE room_id = $1
    AND (owner_id = '' OR lease_until <= NOW())
  RETURNING owner_id, owner_epoch, lease_until, control_version;
  ```
  仅当房间无主或租约已过期时抢占成功，并将 `owner_epoch` 原子递增 1。若当前仍有有效持有者，返回现有 `(owner_id, owner_epoch, lease_until)` 供调用方转发。
- **续租（`RenewRoomLease`）**：
  ```sql
  UPDATE room_controls
  SET lease_until = NOW() + ($4 * INTERVAL '1 millisecond'),
      updated_at = NOW()
  WHERE room_id = $1
    AND owner_id = $2
    AND owner_epoch = $3
    AND lease_until > NOW()
  RETURNING lease_until;
  ```
  若影响行数为 0（租约已过期或已被新主接管），判定为**失租（`ErrLeaseLost`）**。
- **主动释放（`ReleaseRoomLease`）**：优雅停机时校验 `owner_id` + `owner_epoch`，将 `owner_id = ''`、`lease_until = TIMESTAMPTZ 'epoch'`（保留 `owner_epoch` 不回退），加速存活实例接管。

### 2.3 条件写 Fencing

多实例模式下，所有控制写事务（开关播、观看授权、麦位审批、媒体回调写回、意图登记、恢复收敛）在 `WHERE` 条件中增加：
```sql
WHERE room_id = $1
  AND control_version = $expected_version
  AND owner_id = $owner_id
  AND owner_epoch = $owner_epoch
  AND lease_until > NOW()
```
任何来自旧 `owner_epoch` 的事务都会因 0 行更新返回 `ErrLeaseLost`，立即中止提交且不递增 `control_version`、不发射外部调用。

## 3. Owner 看门狗、媒体回调代次隔离与接管流程

### 3.1 旧 Owner 失租自裁（Self-Fencing）

Owner 持有房间期间，后台协程按 `leaseTTL / 3`（默认 `2s`）周期调用 `RenewRoomLease`。一旦发生以下任一情况：
- `RenewRoomLease` 返回 `ErrLeaseLost`；
- 连续续租失败且本地剩余安全时间（`lease_until - safetyMargin`）耗尽；
- 任意控制写事务返回 `ErrLeaseLost`；

旧 Owner 必须立即：
1. 标记本地房间 Actor 为 `FENCED`，停止受理所有写命令与互动广播；
2. 停止派发新的媒体操作意图，拒绝采纳任何后续到达的媒体回调；
3. 向挂在本机网关的客户端发送控制级断线/需重连信号，并从内存卸载该房间 Actor。

### 3.2 媒体回调与操作代次绑定

- 每次派发给媒体适配器的操作上下文携带 `(room_id, live_id, op_id, owner_epoch)`。
- 适配器回调回到实例时，先校验本地 Actor 是否仍持有相同 `owner_epoch`；若本地已失租或代次不匹配，直接丢弃并记录脱敏日志 `stale_media_callback_ignored`。
- 即便旧实例进程因暂停恢复后尝试将迟到回调写入 PostgreSQL，数据库层的 `owner_epoch` Fencing 条件也会强制拒绝，防止旧代次污染新主已接管的场次或状态。

### 3.3 新 Owner 接管重建

新实例 `I2` 抢占租约获得 `owner_epoch = E + 1` 后：
1. 在租约保护下调用复用的 `RecoverRoom(roomID, ownerID, ownerEpoch)` 事务，读取 PostgreSQL 中已提交的 `room_controls`、`live_sessions`、`watch_grants`、`mic_seats`、`live_ops` 与 `command_results`；
2. 复用 M2.6c 既定收敛规则：
   - 不自动重新触发 `Publish`；
   - 收敛崩溃前已失联的旧在线观看授权与旧麦位，按需登记 `REVOKE_WATCH` / `REVOKE_MIC` 意图；
   - 已派发但未决的 `P1` / `S1` 保持 `UNCERTAIN`/`PENDING`，仅未派发 `INTENT` 的撤权操作补发一次；
   - 同步刷新 Redis 路由索引与互动榜新实例绑定；
3. 接管完成后对外开放 NATS 主题 `livemesh.room.<room_id>.cmd.<owner_epoch>` 接收跨网关请求，并广播新代次事件流。

## 4. Redis 路由索引与跨网关会话互斥

| 键模式 | 数据结构 | TTL | 用途与回退策略 |
| --- | --- | --- | --- |
| `livemesh:route:room:<room_id>` | Hash (`owner_id`, `owner_epoch`, `lease_until_ms`) | `lease_ttl` | 房间 Owner 快速路由缓存；miss 或转发返回 `NOT_OWNER` 时查 PostgreSQL 租约表并刷新缓存 |
| `livemesh:session:user:<user_id>` | Hash (`instance_id`, `session_id`, `updated_ms`) | `session_ttl` (默认 `15s`, 心跳续期) | 跨网关单会话互斥；登录认证时用 Lua 脚本原子检查是否存在未过期活跃会话，存在则拒绝第二条连接（`SESSION_IN_USE`） |
| `livemesh:gw:alive:<instance_id>` | String (`ts`) | `gw_ttl` (默认 `6s`, `2s` 续期) | 网关存活心跳；Owner 定期或按通知检测失联网关，批量清理该网关上的在线成员 |

**Redis 异常降级**：
- 路由查询时 Redis 不可用 → 直接查 PostgreSQL 房间租约表完成路由定位；
- 跨网关会话互斥校验时 Redis 不可用 → 记录降级告警，安全拒绝新建并发会话或回退保守策略（见 `AC-79` 验收边界，确保不放行静默双登）。

## 5. NATS 消息总线与主题设计

| 主题 | 模式 | 方向 | 负载与语义 |
| --- | --- | --- | --- |
| `livemesh.room.<room_id>.cmd` | Request-Reply | Gateway → Owner | 携带 `request_id`, `command_id`, `user_id`, `gateway_id`, `session_id`, `target_epoch` 及业务请求体；若接收方非当前 Owner 或代次过旧，返回 `NOT_OWNER(current_owner, current_epoch)` 触发网关刷新路由重试一次（带总截止时间约束） |
| `livemesh.room.<room_id>.events` | Pub-Sub | Owner → 订阅该房间的 Gateways | 房间公共控制事件（成员变更、开关播、麦位广播）及互动批次（弹幕/点赞），附带 `owner_epoch` 与单调 `room_event_seq`；网关校验 `owner_epoch`（忽略旧代次事件）并检测 `room_event_seq` 缺口，发生缺口时向 Owner 拉取最新房间快照下发客户端 |
| `livemesh.gw.<gateway_id>.direct` | Pub-Sub | Owner → 指定 Gateway | 私发定向控制消息（观看接入授权、个人操作回执、强制踢出/重连提示），仅路由至指定 `session_id`，严禁跨连接泄露私有接入值 |

**跨网关事件缺口与快照恢复**：
- 网关为每条本地连接维护最后投递的 `(owner_epoch, room_event_seq)`。
- 若因 NATS 短暂抖动或 Owner 切换导致 `owner_epoch` 变化或 `room_event_seq` 出现跳号，网关立即向当前 Owner 请求一次最新 `RoomSnapshot`，按 M2.6a 既有快照帧下发给客户端，客户端无需感知底层多实例切换。

## 6. 网关与外部媒体故障隔离

- **网关实例崩溃（非 Owner）**：挂在该网关上的客户端断线；Owner 在 `gw_ttl` 到期（或收到网关优雅下线通知）后批量清理该网关成员、释放其麦位并登记撤权意图；存活网关上的用户全程无感知，继续互动和开关播。受影响客户端重连至存活网关后走普通登录 + `JoinRoom` 快照恢复。
- **房间 Owner 崩溃**：客户端所在存活网关检测到转发超时/`NOT_OWNER` 后，参与或等待租约到期（`lease_until <= NOW()`）；存活实例抢占租约递增 `owner_epoch` 并执行 `RecoverRoom`；接管后旧连接重新同步快照，房间继续正常开播/关播与互动。
- **外部媒体适配器失联**：延续 M2 边界——媒体调用失败或超时保持操作 `UNCERTAIN`/`PENDING`，绝不阻塞跨网关弹幕/点赞互动，也不阻止主播提交业务 `StopLive` 并推进场次至 `ENDED`。

## 7. 全链路关联与脱敏

所有跨网关 RPC 信封与结构化日志统一携带以下关联字段：
- `request_id`（客户端传输请求号）
- `command_id`（写命令稳定幂等号，若有）
- `instance_id`（处理节点 ID）
- `owner_epoch`（当前房间代次）
- `room_id` / `live_id` / `op_id`

脱敏要求与 M2.6b `AC-55` 保持一致：日志与 NATS 诊断输出禁止包含用户凭据、私有接入地址/令牌、完整 `session_id`、数据库/Redis/NATS 连接串或原始 Protobuf 信封。
