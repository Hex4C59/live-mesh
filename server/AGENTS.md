# AGENTS.md (`server/`)

本目录包含 LiveMesh Go 业务后台的进程入口、内部实现、黑盒验收测试与压测工具。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与后台约束 |
| `main.go` | 文件 | 进程入口：分发 `room` 离线维护命令到 `internal/roomadmin`，其余参数交给 `internal/startup` 启动网关 |
| [`internal/`](internal/AGENTS.md) | 目录 | 启动装配、房间维护、会话、信令、房间、资料存储、可观测性、模拟媒体适配器与共享验收夹具，详见其内部 AGENTS.md |
| [`acceptance/`](acceptance/AGENTS.md) | 目录 | 按被测能力分组的黑盒进程验收测试（需真实二进制、PostgreSQL、Redis），详见其内部 AGENTS.md |
| [`loadgen/`](loadgen/AGENTS.md) | 目录 | M4 自研 Go 压测工具（外部 WebSocket + Protobuf v1 协议驱动与 SLO 报告），详见其内部 AGENTS.md |

## 模块约束

- 使用仓库根目录的 Go 模块。从根目录执行 `go build -o E:/Cache/Build/live-mesh/out/livemesh.exe ./server`；压测工具执行 `go build -o E:/Cache/Build/live-mesh/out/loadgen.exe ./server/loadgen`。
- 入口只负责分发和生命周期。启动参数解析、依赖装配与媒体适配器选择在 `internal/startup`，离线维护命令在 `internal/roomadmin`；业务实现放在 `internal/` 下，仅供 `server/` 内的 Go 包使用。
- 启动只从 `LIVEMESH_DATABASE_URL` 读取预先初始化的房间资料，维护命令不依赖用户凭据。资料查询和本场互动榜选配 `LIVEMESH_REDIS_URL` 和 `LIVEMESH_CACHE_NAMESPACE`。数据库和缓存配置不传给 Windows 客户端。
- A、B 必需、C 可选的临时凭据通过进程环境传入，运行方法见根目录 README。仅提供回环接入。
- Go 构建不依赖客户端工具链和 StreamRelay 源码。
