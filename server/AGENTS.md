# AGENTS.md (`server/`)

本目录包含 LiveMesh Go 业务后台的启动入口、内部实现和进程测试。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| [`cache_session_test.go`](cache_session_test.go) | 文件 | 两个 Windows 进程核验冷查、控制命令、重启、弹幕、点赞与查榜隔离和故障停机 |
| [`cache_command_test.go`](cache_command_test.go) | 文件 | 在独立维护进程核对提交后失效、无变化和失败告警 |
| [`query_session_test.go`](query_session_test.go) | 文件 | Windows 查询、进退房与启动快照隔离的进程测试 |
| `profile.go` | 文件 | 本机离线管理命令、提交后缓存失效与脱敏结果输出 |
| `profile_session_test.go` | 文件 | sessiontest 验证非默认标题、启动拒绝、运行期数据库中断与两端重启 |
| `profile_test.go` | 文件 | dbtest 验证独立管理进程、持久资料、版本和故障 |
| `database_test.go` | 文件 | dbtest 与 sessiontest 在独立 PostgreSQL 实例分配隔离测试 schema 并回收 |
| `mic_test.go` | 文件 | sessiontest 验证本机麦位流程、可见范围、故障与联合演示 |
| `watch_test.go` | 文件 | sessiontest 验证双客户端观看、断线换发、撤权、故障模式和地址规则 |
| `AGENTS.md` | 文件 | 目录索引与后台约束 |
| [`internal/`](internal/AGENTS.md) | 目录 | 会话、信令、房间、资料存储、可观测性与模拟媒体适配器，详见其内部 AGENTS.md |
| [`cmd/loadgen/`](cmd/loadgen/AGENTS.md) | 目录 | M4 自研 Go 压测工具（外部 WebSocket + Protobuf v1 协议驱动与 SLO 报告），详见其内部 AGENTS.md |
| `main.go` | 文件 | 选择媒体适配器（默认 `mock`，可选 `--media-provider=streamrelay` 及 `--media-control-url`/`--media-control-token`/`--rtc-url` 真实授权）及模拟地址规则、装配房间查询、缓存订阅和独立的个人榜、场次热度榜存储、读取并校验持久房间资料和测试配置、监听回环地址、输出就绪信号与控制停机 |
| `media_factory.go` | 文件 | 按 `--media-provider` 装配 `adapters.Mock` 或 `adapters.StreamRelay`（含 `--publish-base` / `--play-base` / `--media-control-url` / `--media-control-token` / `--rtc-url` 校验与环境变量回退） |
| `media_factory_test.go` | 文件 | 验证 `selectMediaAdapter` 对 `mock` / `streamrelay` 的选择、非法基础地址、控制参数缺一、RTC URL 能力与未知提供方拒绝（AC-118、AC-131） |
| [`rtc_streamrelay_it_test.go`](rtc_streamrelay_it_test.go) | 文件 | `rtc_it` 标签下的双项目真实联调：真实 RTMP 开播、麦位票据授权、RTP 转发、下麦/关播撤权与旧凭据重放拒绝（AC-135） |
| `process_test.go` | 文件 | 通过 sessiontest 标签显式验证可选身份配置、升级限速提示、两个产品入口的生命周期、日志脱敏与停机计数 |
| `room_test.go` | 文件 | sessiontest 驱动两个独立 Windows 客户端，核对成员变更、异常退出、重登及受控对端下的回复关联与超时 |
| [`live_test.go`](live_test.go) | 文件 | sessiontest 验证双客户端开关播、跨场次隔离、断线重入、脱敏及受控对端下的错误与超时 |
| [`chat_session_test.go`](chat_session_test.go) | 文件 | 真实 Windows 三端弹幕、离房、麦位和换场演示 |
| [`likes_session_test.go`](likes_session_test.go) | 文件 | 真实 Windows 三端点赞、麦位切换、重进初值和按场核对贡献 |
| [`rank_session_test.go`](rank_session_test.go) | 文件 | 隔离 Redis 下 Windows 双榜查询、自然切窗、重名场次、断开恢复、迟到响应与三端进程验证 |
| [`hot_room_test.go`](hot_room_test.go) | 文件 | Windows 实测停读与受控限流、公共入口降级、双榜恢复、控制耗时和过载停机 |
| `cluster_session_test.go` | 文件 | `sessiontest` 多实例真实双网关与 Windows 客户端联调（跨网关互斥、路由转发、非 Owner 崩溃回收与 Owner 故障接管） |
| `loadtest_m4_test.go` | 文件 | `sessiontest` M4 真实双实例可观测性、全场景基准压测与 `pprof` 剖析联调套件（`AC-87`–`AC-95`） |
| `recovery_test.go` | 文件 | 仅在 sessiontest 启用的回环断线代理、真实客户端补发和凭据接管演练 |

## 模块约束

- 使用仓库根目录的 Go 模块。从根目录执行 `go build -o ./out/livemesh.exe ./server`。
- 入口只负责装配和生命周期管理。业务实现放在本目录的 `internal/` 下，仅供 `server/` 内的 Go 包使用。
- 启动只从 `LIVEMESH_DATABASE_URL` 读取预先初始化的房间资料，维护命令不依赖用户凭据。资料查询和本场互动榜选配 `LIVEMESH_REDIS_URL` 和 `LIVEMESH_CACHE_NAMESPACE`。数据库和缓存配置不传给 Windows 客户端。
- A、B 必需、C 可选的临时凭据通过进程环境传入，运行方法见根目录 README。仅提供回环接入。
- Go 构建不依赖客户端工具链和 StreamRelay 源码。
