# AGENTS.md (`server/internal/cluster/`)

多实例集群协调模块（M3）：Redis 房间路由缓存、跨网关单会话互斥、网关存活心跳与 NATS 请求转发/事件总线。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `redis.go` | 文件 | Redis 房间路由索引、Lua 跨网关会话互斥锁与网关存活心跳 |
| `router.go` | 文件 | Redis + PostgreSQL 权威租约兜底的房间持有者定位器 |
| `nats_bus.go` | 文件 | NATS 定向命令转发、房间事件分发、私发通道与 `EventCursor` 缺口追踪 |
| `nats_testserver.go` | 文件 | 测试用内嵌 `nats-server/v2` 回环启动辅助 |
| `redis_test.go` | 文件 | `cachetest` 回归测试，覆盖 `AC-78`、`AC-79` 与网关存活检查 |
| `nats_test.go` | 文件 | 离线单元测试，覆盖 `AC-80` 与 `AC-81` 转发/代次过滤/定向隔离 |

## 模块约束

- PostgreSQL `room_controls` 始终是房间租约与 `owner_epoch` 的唯一真相源；Redis 路由仅作加速缓存，任何失配或不可用均须回源 PostgreSQL。
- 日志输出严禁包含 Redis/NATS 连接串、凭据、私有接入或完整 `session_id`。
