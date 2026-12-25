# AGENTS.md (`server/internal/`)

Go 后台的内部实现。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与职责 |
| [`startup/`](startup/AGENTS.md) | 目录 | 后台启动参数解析、依赖装配与媒体适配器选择，详见其内部 AGENTS.md |
| [`roomadmin/`](roomadmin/AGENTS.md) | 目录 | 离线房间维护命令（`room init/show/rename`）与提交后缓存失效，详见其内部 AGENTS.md |
| [`processtest/`](processtest/AGENTS.md) | 目录 | 黑盒进程验收测试共享夹具（真实进程、WS 对端与隔离环境），详见其内部 AGENTS.md |
| [`roomquery/`](roomquery/AGENTS.md) | 目录 | 公开资料查询、缓存和回源限制，详见其内部 AGENTS.md |
| `signaling/` | 目录 | 客户端业务信令解析与契约测试，详见其内部 AGENTS.md |
| `gateway/` | 目录 | WebSocket 连接与会话，详见其内部 AGENTS.md |
| [`roomstore/`](roomstore/AGENTS.md) | 目录 | PostgreSQL 房间资料初始化、读取和离线改名，详见其内部 AGENTS.md |
| [`testdb/`](testdb/AGENTS.md) | 目录 | 仅供集成测试使用的 PostgreSQL 与 Redis 隔离环境，详见其内部 AGENTS.md |
| `room/` | 目录 | 预置房间、成员、角色、场次、观看授权与麦位的串行管理，详见其内部 AGENTS.md |
| [`adapters/`](adapters/AGENTS.md) | 目录 | 进程内模拟发布/观看/麦位适配器，以及隔离单路 StreamRelay 联调适配器，详见其内部 AGENTS.md |
| [`interaction/`](interaction/AGENTS.md) | 目录 | 实时弹幕、点赞计数、分批推送、按受理计分和查榜资格，详见其内部 AGENTS.md |
| [`redisconfig/`](redisconfig/AGENTS.md) | 目录 | Redis 连接参数与独立访问预算，详见其内部 AGENTS.md |
| [`ranking/`](ranking/AGENTS.md) | 目录 | 按场个人榜、分钟热度榜、批次去重与分别核账，详见其内部 AGENTS.md |
| [`admission/`](admission/AGENTS.md) | 目录 | 握手和入房共用的滑动窗口，详见其内部 AGENTS.md |
| [`controlstore/`](controlstore/AGENTS.md) | 目录 | 单房间直播控制面、命令账本与媒体派发意图的 PostgreSQL 事务存储与启动检查，详见其内部 AGENTS.md |
| [`cluster/`](cluster/AGENTS.md) | 目录 | 多实例房间路由、跨网关会话互斥、网关健康心跳与 NATS 控制/事件总线，详见其内部 AGENTS.md |
| [`observability/`](observability/AGENTS.md) | 目录 | M4 Prometheus 低基数指标、OpenTelemetry 跨进程追踪、日志关联与回环诊断端口（`/metrics`、`/healthz`、`/debug/pprof/*`），详见其内部 AGENTS.md |
