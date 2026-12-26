# LiveMesh

**分布式实时互动直播应用**　目标是用 Go 处理直播间、场次、权限、长连接和高并发互动，用 C/C++ 开发 Windows 主播端与观众端。客户端直接连接外部媒体服务，音视频数据不经过业务后台。

> **M2.6c 单实例重启恢复已于 2026-12-24 验收。** 后台强杀重启后自动从 PostgreSQL 单事务收敛旧在线观看与麦位、装载未决操作并接续原场次（不重发发布、不恢复旧在线名单），`LIVE` 场次自动重绑互动与新榜单实例。详见[正式规格](openspec/specs/single-instance-restart-recovery/spec.md)与[归档记录](openspec/changes/archive/2026-12-24-recover-single-instance-restart/tasks.md)。

> **M2.6b 关键业务状态持久化已于 2026-12-23 验收。** 场次、授权、麦位、媒体引用与写命令结果原子落库 PostgreSQL，支持 `result <command_id>` 跨会话核对与启动门禁。详见[正式规格](openspec/specs/live-control-persistence/spec.md)与[归档记录](openspec/changes/archive/2026-12-23-persist-live-control-state/tasks.md)。

> **M2.6a [客户端断线恢复](#客户端断线恢复)已于 2026-12-21 验收。** 原交互窗口可恢复登录、重新进房并追上公开变化。详见[会话规格](openspec/specs/websocket-session/spec.md)、[房间恢复规格](openspec/specs/room-control-recovery/spec.md)和[验证记录](openspec/changes/archive/2026-12-21-add-client-session-recovery/tasks.md#验证记录)。

> **M2.4b [场次热度榜](#场次热度榜)与 M2.5 [热点房间保护](#热点房间保护)已于 2026-12-20 验收。** 登录后输入 `hot 10` 查看当前自然分钟的直播热度。过载时先限制重复查榜，再暂停新点赞，最后暂停新弹幕。见[热度榜验证记录](openspec/changes/archive/2026-12-20-add-live-heat-rank/tasks.md#验证记录)和[热点房间验证记录](openspec/changes/archive/2026-12-20-protect-hot-rooms/tasks.md#验证记录)。

> **M2.4a [本场互动榜](#本场互动榜)已于 2026-12-20 验收。** 在房成员输入 `rank` 或 `rank 1` 可看本场排名和本人名次。见[正式规格](openspec/specs/live-interaction-rank/spec.md)。[验证记录](openspec/changes/archive/2026-12-20-add-live-interaction-rank/tasks.md#验证记录)包含双端重启、三端反超与存储中断演练。

> **M2.3b [直播点赞](#直播点赞)已于 2026-12-20 验收。** 获准观众可输入 `like`。三个窗口显示本批增量和本场总数，后台按人核对贡献。详见[正式规格](openspec/specs/live-likes/spec.md)和[验证与验收记录](openspec/changes/archive/2026-12-20-add-live-likes/tasks.md#验证记录)。

> **M2.3a [实时弹幕](#实时弹幕)已于 2026-12-20 验收。** 三个窗口可在同一场直播中收发中文弹幕。详见[正式规格](openspec/specs/live-chat/spec.md)和[验证与验收记录](openspec/changes/archive/2026-12-20-add-live-chat/tasks.md#验证记录)。

> **M2.2 [房间查询与多级缓存](openspec/specs/room-profile-query/spec.md)已验收。** 登录后输入 `get-room 1001` 即可[查询房间资料](#查询房间资料)。[验证记录](openspec/changes/archive/2026-12-20-add-room-profile-query-cache/tasks.md#验证记录)包含两端演示、查库次数与故障实测。

> **M2.1 已于 2026-12-20 验收**　后台启动需要 PostgreSQL。请先[初始化房间资料](#初始化房间资料)，再启动服务。[停服改名](#停服改名)后重新进房能看到新标题。详见[正式规格](openspec/specs/room-profile/spec.md)及[验证与验收记录](openspec/changes/archive/2026-12-20-persist-room-profile/tasks.md#验证记录)。

> **M1 验收范围**　M1.4 [观看授权与撤权](#观看授权与撤权)已于 2026-12-19 验收。[正式规格](openspec/specs/media-authorization/spec.md) · [验证与验收记录](openspec/changes/archive/2026-12-19-add-media-authorization/tasks.md#验证记录)。M1.5 [模拟嘉宾麦位](#模拟嘉宾麦位)与 M1 本机业务联合演示已于 2026-12-19 验收。[麦位规格](openspec/specs/mic-seats/spec.md) · [验证与验收记录](openspec/changes/archive/2026-12-19-add-mic-seats/tasks.md#验证记录)。可使用一个本机后台和最多三个独立 Windows 控制台，尚未接入真实音视频。请使用同批构建的 Go 后台和 Windows 客户端，旧客户端不能识别新增推送。

M1.3 [模拟开关播](#开播与关播演示)已于 2026-12-19 验收。[24 个验收场景](openspec/specs/live-lifecycle/spec.md) · [验证记录](openspec/changes/archive/2026-12-19-add-live-lifecycle/tasks.md#验证记录)。

[工程基线](docs/baseline.md) · [开发制度](docs/development.md) · [系统架构与交互时序](ARCHITECTURE.md) · [目标目录](ARCHITECTURE.md#目标目录) · [业务信令](ARCHITECTURE.md#协议清单) · [分阶段路线图](ROADMAP.md)

[M1.1 本机登录与心跳](openspec/specs/websocket-session/spec.md)已于 2026-12-19 验收，详见[验证记录](openspec/changes/archive/2026-12-19-add-websocket-session/tasks.md#验证记录)。已有 RTP 包头读写、H.264/AAC RTP 分包与组帧库和[离线业务信令互通测试](#单独运行离线互通测试)。

M1.2 [双人同房](#进入预置房间)已于 2026-12-19 验收。[验收场景](openspec/specs/room-membership/spec.md) · [验证记录](openspec/changes/archive/2026-12-19-add-room-membership/tasks.md#验证记录)。[Windows 客户端](ROADMAP.md#windows-客户端)的本机预览可独立推进。[产品交付节点](ROADMAP.md#产品交付节点)分别列出模拟业务与真实音视频的验收条件。

**学习资料**　[我的学习问答](docs/qa/README.md) · [Protobuf 与跨语言通信](docs/protobuf-notes.md) · [C++ 语法](docs/cpp-notes.md)

## 从哪里看代码

按职责找代码。Go 后台和 Windows 客户端分别构建，两端共用一份信令定义。

```text
live-mesh/
├── client/              Windows C++ 客户端
├── server/              Go 业务后台
│   ├── main.go          后台启动入口
│   └── internal/        仅供后台导入的业务实现
├── shared/protobuf/     两端共用的协议源文件
├── generated/go/        自动生成的 Go 类型
├── docs/                项目文档与学习笔记
├── openspec/            规格与变更记录
└── go.mod               Go 模块定义
```

| 想了解什么 | 从这里看 |
| --- | --- |
| Go 后台怎么启动 | [server/main.go](server/main.go) 读取配置、创建网关并开始监听 |
| 资料查询为何不改变名单 | [reader.go](server/internal/roomquery/reader.go) 独立读取资料，[redis.go](server/internal/roomquery/redis.go) 管理共享缓存 |
| 谁能开播，场次如何变化 | [server/internal/room/actor.go](server/internal/room/actor.go) 检查身份与权限，[live.go](server/internal/room/live.go) 管理开关播 |
| 谁能观看，断线后如何换发 | [watch.go](server/internal/room/watch.go) 管理当前观看资格与历史，[mock.go](server/internal/adapters/mock.go) 模拟接入与撤权 |
| 上麦如何避免超占 | [mic.go](server/internal/room/mic.go) 管理申请、预占、确认和释放，[mic_test.go](server/internal/room/mic_test.go) 核对并发与超时 |
| 本场如何计分和查榜 | [board.go](server/internal/ranking/board.go) 独立合批与核对，[store.lua](server/internal/ranking/store.lua) 原子写入与查询，[rank.go](server/internal/gateway/rank.go) 返回本人和前 K 名 |
| 弹幕与点赞如何从发送到显示 | [hub.go](server/internal/interaction/hub.go) 核对资格、限流和计数，[batch.go](server/internal/interaction/batch.go) 分批推送，[interaction.cpp](client/libs/session/src/interaction.cpp) 区分回执、正文与点赞总数 |
| 连接和心跳怎么处理 | [server/internal/gateway/session.go](server/internal/gateway/session.go) 管理会话并分发请求 |
| Go 与 C++ 约定了哪些消息 | [shared/protobuf/client/v1/signaling.proto](shared/protobuf/client/v1/signaling.proto) 是双方共用的消息定义 |
| 消息在 Go 里对应什么类型 | [generated/go/client/v1/signaling.pb.go](generated/go/client/v1/signaling.pb.go) 由工具生成，修改字段时从上面的协议定义入手 |
| Windows 客户端怎么处理输入 | [client/src/console.cpp](client/src/console.cpp) 读取命令，[session.cpp](client/libs/session/src/session.cpp) 生成请求并处理回复 |

[新旧目录对照](docs/qa/project-layout.md#新旧目录对照) · [跟着一次开播请求走](docs/qa/project-layout.md#跟着一次开播请求走)

## Go 后台

本机预置主播 A、观众 B，可选增加观众 C。使用同一身份再次普通登录会收到 `SESSION_IN_USE`，原连接保留。已认证的连接再次发出建连请求会收到 `ALREADY_CONNECTED`，身份不变。原会话释放后可重新登录。有效凭据接管见[客户端断线恢复](#客户端断线恢复)。

按 `go.mod` 使用 Go 1.27.0 或更高版本（支持 `GOTOOLCHAIN=auto`）。在仓库根目录执行以下命令；本机手动构建可先在 PowerShell 中执行 `. E:\env.ps1`，使用 E 盘的工具链模块和构建缓存。`go.mod` 保留在根目录，后台入口为 `./server`。单独构建 Go 后台无需 CMake、MinGW 或 StreamRelay。

```sh
go build ./...
go test ./...
```

[后台入口](server/main.go)启动前需要[初始化房间资料](#初始化房间资料)，另备两份临时凭据，见下方演示。[业务信令测试](server/internal/signaling/)使用已生成的 Go 类型，普通构建与单测无需运行 protoc 或启动 C++ 程序。

### 查询房间资料

Windows 登录后输入 `get-room 1001`，无需进房。预期输出类似 `ROOM_PROFILE profile-1 room=1001 title="晚间直播" owner=A profile_version=1`。查询不会订阅名单或更新在房视图。一次只等待一个查询，等待期间可以关播。满 5 秒无回复仅报告 `PROFILE_QUERY_TIMEOUT`，不会重试或断开。

后台可设置 `LIVEMESH_REDIS_URL` 和 `LIVEMESH_CACHE_NAMESPACE`。前者指向支持 `PEXPIRETIME` 的 Redis 7 实例，例如 `redis://127.0.0.1:6379/0`，后者用 1 至 64 个英文字母、数字、下划线或短横线标识独立资料库。所有读取与维护进程必须使用同一组设置。不同库和 schema 分配不同前缀，客户端不接收这些变量。缺少或无法使用 Redis 时会记录原因并限制直接读库的并发与频率。

互动榜沿用这两个 Redis 环境变量，连接池、访问预算和键前缀与资料缓存独立。未配置 Redis 时仍可启动，查榜提示 `RANK_UNAVAILABLE`。

维护进程沿用相同的缓存配置。只有实际新建和成功改名才清除旧记录，发布版本变化。若输出 `CACHE_INVALIDATION_UNCONFIRMED`，数据库修改已提交，先用 `room show` 确认资料并检查缓存配置，避免重复修改。收到 `UPDATE_UNKNOWN` 时仍按下方停服改名步骤确认提交结果。

| 查询结果 | 处理方式 |
| --- | --- |
| `ROOM_NOT_FOUND` | 核对房号。明确无记录的结果最多缓存 1 秒。 |
| `ROOM_BUSY` | 同一连接已有待答查询，或已达到进程并发或频率上限。稍后用新请求重查。 |
| `PROFILE_UNAVAILABLE` | 检查 PostgreSQL 可用性、表结构和资料合法性。存储异常不写入负缓存。 |
| `PROFILE_QUERY_PENDING` | 控制台尚有一次查询未完成，可继续操作直播。 |

Redis 失效时仍可按预算查库。两个存储都不可读时只使用未过期的本机缓存，现有进房和开关播沿用启动资料。重新启动仍须成功读取数据库。

### 场次热度榜

登录后直接输入 `hot` 或 `hot K`。默认 10 场，K 为 1 至 50 的整数。无需进房。只有当前仍在直播且在本分钟获得观众积分的场次上榜。同一观众发两条有效弹幕并点两次赞，本场增加 8 分。整分钟重新计分，个人榜 `rank` 仍整场累计。下例为演示格式，时间为 Unix 毫秒。

```text
hot 1
HOT start_ms=1800000000000 end_ms=1800000060000 as_of_ms=1800000020000 count=1
1 room=1001 live=L1 score=8
```

每个连接可同时查询一次个人榜和一次热度榜。重复热度查询提示 `HEAT_QUERY_PENDING`。后台读取限 1 秒，客户端等待 5 秒后提示 `HEAT_QUERY_TIMEOUT`。不会自动重试。离房不取消热度查询。

房间持续拥堵时，每个登录身份对 `rank` 与 `hot` 各有一次独立的首查机会。随后同一榜每隔 1 秒可再查一次，修改 K 或重登不重置。冷却内回复 `ROOM_BUSY` 并给出剩余毫秒数。恢复正常或换场后解除。

### 热度榜存储

热度榜单独使用一个 Redis 连接池，窗口键为 `<namespace>:heat:v1:{<run>:<start_ms>}:scores` 和同前缀的 `:meta`。每次启动更换运行标识，旧键无需清空。两键在该分钟结束 120 秒后同时过期。已初始化的数据缺失、未完成写入或存储不可用时返回 `RANK_UNAVAILABLE`。同分按房号的数值升序排列，先筛选仍在直播的场次再截取前 K 名。

热度与个人分数分别入队，首笔满 200 毫秒或攒满 32 笔刷新。窗口切换和关播也会刷新热度。两榜只重试尚未确认的批次，单次写入预算 100 毫秒，最多 5 次，总计不超过 2 秒。隔离实验中分别阻断读写后恢复，比较 `rank_summary` 和 `heat_summary` 的 `expected`、`confirmed_points`、`dropped_points`、`unconfirmed_points`、`actual` 和 `shortfall`。丢确认时先看实际读回，无法读回时差额为 `unknown`。

### 本机接入限速

回环后台每秒至多尝试升级 20 条连接，同时最多 8 条等待认证。超过任一限制返回 HTTP 429，建议 1 秒后手动连接。认证完成或失败、关闭、升级失败和认证超时均归还待认证名额。

新入房按最近 1 秒计数，每个测试身份最多 10 次，房间合计最多 20 次。断线重登沿用同一身份的记录。合法重复加入当前房间不计费。超额保留会话，返回 `ROOM_BUSY` 和 `retry_after_ms`，等建议间隔后手动重试。心跳、离房、审批和关播不使用入房额度。

### 热点房间保护

`DEGRADED level=1` 表示两榜各自每秒最多查一次。第 2 档多显示 `like=paused`，第 3 档再显示 `chat=paused`。已接受的互动继续计分，忙拒绝不计。逐级恢复后显示 `RESUMED level=0`。入房或查榜收到 `REJECTED ROOM_BUSY action=... retry_after_ms=...` 时，按提示等待后手动重试。握手返回 429 时客户端显示 `UPGRADE_RATE_LIMITED` 并退出。

#### 复验热点房间

先按下文[房间缓存测试环境](#房间缓存测试环境)设置独立测试实例和两个可执行文件的路径。在根目录执行

```powershell
go test -count=1 -v ./server/internal/gateway ./server/internal/interaction -run 'Hot|DeliveryAC|BudgetAC'
go test -count=1 -tags cachetest -v ./server/internal/interaction -run TestHotBoth
go test -count=1 -tags 'sessiontest,cachetest' -timeout 120s -v ./server/acceptance/rank -run '^TestHot'
```

- **单端停读**　A、B 每人各发两条弹幕，B 再点三次赞，每次等前一批送达。C 入房取得授权后停止读回环连接。另两场用测试装配拦住 C 的第一批，分别在写满 2 秒前放行和等到超时。弹幕和点赞各留 2 批，分别限 4096、1024 字节。队首等待 500 毫秒起停止追加同类新批。
- **公共积压**　A 发两条弹幕，第一批送达 A、B 后暂停公共消费，第二条在入口等待。每 50 毫秒采样，入口达到 16 笔或等待满 200 毫秒为高水位，每持续 300 毫秒升一档，最后一档要求弹幕积压。恢复要求至多 8 笔且等待不超过 100 毫秒，先检查弹幕，再检查两种入口，每持续 1 秒退一档。逐档测试单独暂停采样，恢复实验全程连续采样。测试装配只在同时启用两项测试标签时编入。
- **读证据**　`timing` 分列心跳和四项控制耗时。心跳输出如 `PONG ping-1 rtt_us=320`，单位为微秒。`room_pressure` 记录档位次数，`ingress_summary` 查入口峰值和拒绝，`source_summary` 查源合批数，`delivery_summary` 按连接查队列峰值、丢弃、清理及余额。检查 `STOPPED` 的连接、会话、成员和待认证计数均为 0。参见[控制样本与验证记录](openspec/changes/archive/2026-12-20-protect-hot-rooms/tasks.md#验证记录)。

### 房间缓存测试环境

只在隔离的回环实例上运行缓存集成测试。除下方的 `LIVEMESH_TEST_DATABASE_URL` 外，另设 `LIVEMESH_TEST_REDIS_URL`，例如 `redis://127.0.0.1:56192/0`。本机验证使用 PostgreSQL 17.12 和 Redis 7.0.15。测试按用例创建独立 schema 与随机缓存前缀，仅清理本例数据。普通 Go 单测不启动这两个服务。

在仓库根目录运行 `go test -tags cachetest -count=1 -v ./server/...`。`TestProcessReadsAC10AC11AC23` 让两个独立读取进程各查 1001 八次，等两者都未命中后再放行。预期两边各产生一次 SQL，数据库侧计数为 2。第三个进程命中共享记录，新增 SQL 为 0。另查 1002 的计数单列。服务日志可按 `pid`、`room_id`、`flight` 核对读取来源、耗时、合并等待、SQL 尝试和并发。启动和维护访问不计入查询。

准备好下文的两个可执行文件后，可单独验证维护命令和双窗口演示。以下命令也覆盖旧缓存跨重启保留、查询中关播、三端查榜、同名场次重启、断开与恢复 Redis、双故障下点赞与弹幕及停机。

```powershell
go test -tags 'dbtest,cachetest' -count=1 -v -run TestCommandCache ./server/acceptance/admin
go test -tags 'sessiontest,cachetest' -count=1 -v -run 'TestConcurrentWindows|TestFailureAndShutdown|TestStartupNever|TestInteractionStorage|TestRank|TestHeat' -timeout 240s ./server/acceptance/...
```

在同一隔离环境中执行 `go test -count=1 -tags cachetest -v ./server/internal/ranking`，核对榜单同分顺序、写入重试、快照一致性和键过期。测试创建独立前缀，不清空整个 Redis。

关播时按 `room_id`、`live_id` 和 `instance` 找到 `rank_summary`。存储可读时 `shortfall` 等于 `expected` 减 `actual`。分别检查 `dropped_points` 与 `unconfirmed_points`，后者可能已入账。无法读回时实际分和差额为 `unknown`。正常关播后记录保留 24 小时，关播时存储中断则依赖原有过期时间。

### 初始化房间资料

在专用 PostgreSQL 数据库中首次初始化。使用 PowerShell 7，配置保留在后台终端。管理命令不需要 A、B 的登录凭据，也不监听网络。

```powershell
go build -o E:/Cache/Build/live-mesh/out/livemesh.exe ./server
$env:LIVEMESH_DATABASE_URL = Read-Host '演示库 PostgreSQL URL' -MaskInput
E:/Cache/Build/live-mesh/out/livemesh.exe room init
E:/Cache/Build/live-mesh/out/livemesh.exe room show
```

初次输出 `CREATED`，查看得到 `room=1001 title="晚间直播" owner=A version=1`。再次初始化输出 `EXISTS`，已有资料不变。初始化需要在目标 schema 建表和读写权限，查看与服务启动只需要读权限。

数据库连接与操作共享 5 秒预算。错误只输出类别。遇到 `INVALID_DATABASE_CONFIG` 检查环境变量和 URL 格式。遇到 `STORAGE_UNAVAILABLE` 检查实例、认证、权限和锁等待。缺表为 `PROFILE_NOT_INITIALIZED`，缺行是 `ROOM_NOT_FOUND`，仅在确定目标库正确后显式初始化。资料异常为 `INVALID_PROFILE`，先检查记录，启动和初始化均不会强行修复。

### 停服改名

先退出后台，在原后台终端查看资料，用当前版本号提交新标题。下面的例子假设资料版本为 1。

```powershell
E:/Cache/Build/live-mesh/out/livemesh.exe room show
E:/Cache/Build/live-mesh/out/livemesh.exe room rename --expected-version 1 --title "周末直播"
E:/Cache/Build/live-mesh/out/livemesh.exe room show
```

成功后版本变为 2。重新启动后台、重新登录进房才能看到新标题。停服是操作约定，命令不检测其他进程，也不推送。标题最多 128 个 UTF-8 字节，不能全为空白或带控制字符、行段分隔符。当前版本提交同名标题返回 `UNCHANGED`，版本不变。

- `INVALID_VERSION` 或 `INVALID_TITLE` 表示参数无效。版本必须为正整数。
- `VERSION_CONFLICT` 表示版本已不匹配。先用 `room show` 核对当前记录，再决定是否重新编辑。
- `UPDATE_FAILED` 表示更新失败。`UPDATE_UNKNOWN` 或 `INIT_UNKNOWN` 表示未能确认提交结果，恢复连接后先查询，切勿自动覆盖。

**两个窗口复验**　在下方[本机会话演示](#本机会话演示)启动两个 Windows 客户端。进房前用 `get-room 1001` 核对「晚间直播」、主播 A 和版本 1，重复查询后首次进房核对相同标题，开播并让 B 上麦。停服改名后可再次执行 `room init`，应返回 `EXISTS`。用同一库重新启动，两人先查询并核对「周末直播」和版本 2，再由 B 先加入，A 随后加入。核对两端标题「周末直播」、名单版本从 1 到 2、B 开播被拒、A 能开播。旧会话、场次、观看接入和麦位均不恢复。

### PostgreSQL 测试环境

普通 `go test ./...` 无需数据库。集成测试使用独立的本机 PostgreSQL 实例，本次用 17.12。仅监听 `127.0.0.1`，为测试单独准备已存在的 UTF-8 数据库和有建 schema 权限的用户，启用口令认证（例如 SCRAM），便于验证错误凭据会被拒绝。用 PowerShell 7 输入完整的 PostgreSQL URL，包含用户名、口令、回环地址、端口和库名。不要将口令写进命令历史或仓库。

```powershell
$env:LIVEMESH_TEST_DATABASE_URL = Read-Host '独立测试库 URL' -MaskInput
go test -tags dbtest -count=1 ./server/...
```

每个测试创建唯一 schema，结束时只清理自己创建的 schema。连接配置缺失或无效时集成测试应失败。测试结束后移除当前终端的测试变量并停止专用实例。日常演示与测试使用不同的数据库。

## 系统边界

| 组成 | 职责 |
| --- | --- |
| Go 业务后台 | WebSocket 会话、房间与麦位、开关播、业务权限、互动、榜单、跨实例路由 |
| Windows 客户端 | 采集、编解码、推拉流、播放和渲染 |
| 外部媒体服务 | 媒体接入与鉴权执行、节点调度、转发和分发。按需选用 RTC 服务 |

**独立开发**　模拟适配器提供确定的授权、拒绝、超时和断流结果。房间与互动验证无需安装媒体服务器。模拟模式不传输真实音视频。

**可选联调**　StreamRelay 是可替换的媒体服务。先按其实际能力验证单路直播。实时连麦要求外部 RTC 支持，媒体服务器内部协议与节点拓扑不进入业务逻辑。

以下构建说明适用于独立的 C++ 工程。服务端转发练习已移出构建。

## Windows 客户端（C++20）

- **编辑器**：Visual Studio Code，安装 C/C++（`ms-vscode.cpptools`）与 CMake Tools（`ms-vscode.cmake-tools`）扩展。
- **编译器** 使用 MSYS2 MINGW64 的 GCC，`g++` 需支持 C++20。
- **构建工具**：CMake >= 3.20、Ninja 或 MinGW Makefiles（CMake Tools 中选择 GCC 工具链）。
- [vcpkg](https://github.com/microsoft/vcpkg) 使用 `x64-mingw-dynamic`。准备好清单所需的 Git 基线及 vcpkg 可执行文件。

### 安装构建工具（MSYS2）

`cmake` 与 `ninja` 装到 MSYS2 的 `mingw64` 仓库，与 `g++` 同源：

```bash
pacman -S --needed mingw-w64-x86_64-gcc mingw-w64-x86_64-cmake mingw-w64-x86_64-ninja
```

验证：`cmake --version`（>= 3.20）、`ninja --version`。两者应位于 `D:\Dev\Toolchains\MSYS2\mingw64\bin\`。

### 构建与测试

在仓库根目录的 PowerShell 中运行。下文以本机的 `E:\Cache` 为缓存根；外置客户端、Go 二进制及诊断结果分别存放在 `Build/live-mesh/client`、`Build/live-mesh/out` 和 `TestResults/live-mesh`。在其他环境按实际安装位置和缓存根调整。首次配置使用空的构建目录，不复用其他工作区的 CMake 缓存。

```powershell
. E:\env.ps1  # 本机缓存变量，不设置 CMake 的 -B
$env:VCPKG_ROOT = 'D:\Dev\Toolchains\vcpkg'
$mingw = 'D:/Dev/Toolchains/MSYS2/mingw64/bin'
$env:Path = "$mingw;$env:Path"
cmake -S client -B E:/Cache/Build/live-mesh/client -G Ninja "-DCMAKE_CXX_COMPILER=$mingw/g++.exe" -DCMAKE_BUILD_TYPE=Debug
cmake --build E:/Cache/Build/live-mesh/client
ctest --test-dir E:/Cache/Build/live-mesh/client --no-tests=error --output-on-failure
```

[`client/CMakeLists.txt`](client/CMakeLists.txt) 首次配置从 `VCPKG_ROOT` 选择工具链。宿主工具和目标库默认都用 `x64-mingw-dynamic`。当前 CTest 共 136 项，覆盖构建冒烟、RTP 头与 H.264/AAC RTP 分包组帧、信令、会话、房间、开关播、观看授权、麦位与主播订阅私发、互动、C2 本机预览、C3 单路推拉流和 C1×C3 桥接测试。客户端的 WebSocket 传输使用系统 WinHTTP。目录索引见 [AGENTS.md](AGENTS.md)。

## 本机一键开发与集成测试脚本

完成上面的首次 CMake 配置后，在 PowerShell 7 中执行（或从 Git Bash 调 `pwsh -NoProfile -File ...`）。脚本共用 `scripts/paths.ps1`，使用进程级 `CACHE_ROOT`（默认 `E:\Cache`）。RTC 联调另需先在 WSL 构建 StreamRelay 的 `debug` 预设；脚本将同级 `StreamRelay` 与 `Build/StreamRelay/debug/streamrelay` 分别转换为 Linux 路径，也可以用 `-StreamRelayDir` 和 `-StreamRelayBin` 显式指定。手动运行 `rtc_it` 需同时设置 `LIVEMESH_SR_WSL_DIR`、`LIVEMESH_SR_WSL_BIN` 与下文的 Windows 进程和测试库变量。

```powershell
# 环境体检：Go、MinGW、可用 protoc、StreamRelay 与 pg_virtualenv 是否就绪
pwsh -NoProfile -File scripts/dev.ps1 doctor

# 构建后台、压测工具、客户端和互通程序
pwsh -NoProfile -File scripts/dev.ps1 build

# 常规全量门禁：Go build/vet/test + 客户端 CTest（加 -Race 同时跑网关/房间/适配器竞争检测）
pwsh -NoProfile -File scripts/dev.ps1 test
pwsh -NoProfile -File scripts/dev.ps1 test -Race

# 重生成 Go Protobuf 类型（自动选可用 protoc，不经 Git Bash 改写参数）
pwsh -NoProfile -File scripts/dev.ps1 gen-proto

# 8 项 Go/C++ 离线互通（自动处理临时目录长度和 helper 绝对路径）
pwsh -NoProfile -File scripts/dev.ps1 interop

# 集成测试：自动起一次性 PostgreSQL（默认先重新构建后台与客户端），测完自动销毁
pwsh -NoProfile -File scripts/itest.ps1 -Package ./server/acceptance/mic -Run '^TestMic'
pwsh -NoProfile -File scripts/itest.ps1 -Tags 'dbtest,cachetest' -WithRedis
pwsh -NoProfile -File scripts/itest.ps1 -Tags 'sessiontest,cachetest' -WithRedis -Timeout 360s
pwsh -NoProfile -File scripts/itest.ps1 -Tags rtc_it -VerboseGo   # StreamRelay 真实联调
pwsh -NoProfile -File scripts/itest.ps1 -Tags sessiontest -WithRedis -Package ./server/acceptance/recovery -Run TestMultiInstanceCrossGatewayFlow
```

`itest.ps1` 需要 WSL 中已安装 PostgreSQL 16 和 `pg_virtualenv`。它创建一次性集群，设置 `LIVEMESH_TEST_DATABASE_URL` 和 MinGW DLL 路径，并将 `-Run` 正则和 `-Package` 路径作为独立参数交给 Windows `go.exe`。`-WithRedis` 另需 WSL 中的 `python3`、`redis-server` 和 `redis-cli`，测试成功或失败都会清理本次启动的临时 Redis，不停止已有服务。只有确认二进制已是最新时才用 `-SkipBuild` 跳过构建。

## 本机会话演示

在仓库根目录打开两个 PowerShell 7.1 或更高版本的终端。只用临时测试值，别复用实际账号或密钥。传输为本机明文 WebSocket，服务端只绑定 `127.0.0.1`，拒绝浏览器 Origin。Go 启动时须能读取已初始化的 PostgreSQL 房间资料，客户端只连接 Go。无需外部媒体服务。

**终端一 · Go 后台**　先按[初始化房间资料](#初始化房间资料)设置演示库并保留这个终端。输入两个不同的临时测试值，分别绑定身份 A 和 B。下面的 `Read-Host` 在当前终端读取输入，不把凭据放进命令行。

```powershell
$env:LIVEMESH_TOKEN_A = Read-Host '临时测试值 A' -MaskInput
$env:LIVEMESH_TOKEN_B = Read-Host '临时测试值 B' -MaskInput
go build -o E:/Cache/Build/live-mesh/out/livemesh.exe ./server
if ($LASTEXITCODE) { throw '后台构建失败' }
E:/Cache/Build/live-mesh/out/livemesh.exe -listen 127.0.0.1:8787
```

看到 `READY ws://127.0.0.1:8787/ws` 后再启动客户端。端口被占用时可改用 `-listen 127.0.0.1:0`，把实际输出的端点传给客户端。缺少凭据、凭据相同、地址非法或监听失败会以 `START_FAILED` 非零退出。

### C1 × C3 自动推拉流（隔离单路联调）

默认情况下客户端只跑业务控制面，推流/拉流需另开进程用 `--publish` / `--play` 手动启动。加上 `--auto-publish-base` / `--auto-play-base` 后，客户端根据会话事件自动启停对应媒体流：

- 主播端传 `--auto-publish-base rtmp://127.0.0.1:1935/live`：场次进入 `PREPARING`/`LIVE` 时按 `<base>/<live_id>` 幂等启动 RTMP 推流，关播或离房立即停流。配合 `--video synthetic --audio synthetic` 可在无摄像头/麦克风环境下推送内置测试源。
- 观众端传 `--auto-play-base http://127.0.0.1:8080/live`：收到观看授权后按 `<base>/<live_id>.flv` 自动拉流，同一 `(live_id, generation)` 不重复拉流；收到撤权、过期、关播或离房事件立即停止。可加 `--headless` 使用无窗口渲染并观察 `PLAY_STATS`（含 `auth_to_ready_ms`、`auth_to_first_frame_ms`）。

对接真实 `StreamRelay` Origin 时，Go 后台需显式传入 `--media-provider=streamrelay`（默认仍为 `mock`），并可用 `--publish-base` / `--play-base`（或环境变量 `LIVEMESH_PUBLISH_BASE` / `LIVEMESH_PLAY_BASE`）覆盖默认的 `rtmp://127.0.0.1:1935/live` 与 `http://127.0.0.1:8080/live`。客户端传 `--auto-access` 时严格使用服务端私发的 `PublishAccess.access` / `WatchChanged.access` 建流，不自行拼接地址。

**真实媒体授权与撤权（对接 StreamRelay 访问控制）**：StreamRelay 以 `--control-port <port> --control-token <secret>`（或环境变量 `STREAMRELAY_CONTROL_TOKEN`）启动后，Go 后台传入 `--media-control-url http://127.0.0.1:<port>` 与 `--media-control-token <secret>`（或 `LIVEMESH_MEDIA_CONTROL_URL` / `LIVEMESH_MEDIA_CONTROL_TOKEN`），即可启用真实业务授权：

- 发布：`Publish` 由适配器生成 32 字节随机票据并登记到 StreamRelay（15 分钟有效），仅向主播私发 `PublishAccess.access`（`rtmp://.../live/<live_id>?token=...`），此时场次仍为 `PREPARING`；客户端推流产生视频配置与 IDR 后，适配器轮询到 `ready=true` 才发 `Ready` 进入 `LIVE`（默认 5 秒超时或上游失败发 `PublishDenied` 结束本场）。
- 观看：`RequestWatch` / `RenewWatch` 生成 10 分钟有效的 `watch` 票据并私发带票据的 HTTP-FLV URL；换发时先签发新票据再撤销旧票据。
- 撤权：`RevokeWatch` 撤销单个观看票据，仅断开目标观众；关播派发单个 `RevokeLive`，撤销本场发布票据与全部观看票据并由 StreamRelay 主动断开对应连接，按上游结果回 `Revoked` / `RevokeDenied`。批次内票据逐张尝试，单张失败不跳过其余；未全部确认回报 `RevokeDenied` 并在内存保留失败票据的待重试记录，由适配器按固定间隔（默认 1 秒）在票据有效期内重试，成功或到期后移除，重试不改变已记录的操作结果。重复撤权会连同待重试票据一起重试，未确认前仍回报 `RevokeDenied`；待重试记录不持久化，进程重启后未撤销票据依赖自身 TTL 过期。客户端 HTTP-FLV 播放器收到 `401`/`403` 时停止自动重连并输出 `PLAY_AUTH_FAILED`。
- RTC 麦位：未配置 `--rtc-url` 时不支持（`MicDenied`）；配置 `--rtc-url rtc://127.0.0.1:<rtc-port>`（或 `LIVEMESH_RTC_URL`）并具备控制面后，`streamrelay` 适配器为同一麦位登记两枚独立票据。按 [C4.2 前置规格](openspec/specs/rtc-subscription-access/spec.md)，确认 `ACTIVE` 后只有获批嘉宾收到 `MicUpdated.access`（`{"publish_url":"..."}`），只有主播收到 `MicUpdated.subscribe_access`（`{"listen_url":"..."}`）。普通观众只能看到公开席位。下麦或关播撤销两票；主播暂离取消未投递订阅，已发票据不单独撤销，最迟自签发起 15 分钟过期。主播回房只收到席位与管理状态，不自动恢复订阅。
- 升级：Protobuf v1 新增字段 4，原字段 3 的真实 RTC JSON 不再含 `listen_url`。使用同批构建的后台和客户端，旧版双 URL 取值方式不再适用；StreamRelay 接口与数据库不变。Windows 客户端默认只处理 RTC 授权事件；显式 `--auto-rtc` 才启用收发。未提供控制参数时保留无鉴权隔离单路行为；`mock` 仍只给嘉宾模拟接入。终端输出的单路媒体 URL 不含查询参数，RTC 接入、票据与控制令牌不进入日志。

### C4.2 双 Windows 客户端单嘉宾连麦

C4.2 已于 2026-12-26 验收，见[现行规格](openspec/specs/client-rtc-media/spec.md)与[验收记录](openspec/changes/archive/2026-12-26-add-client-rtc-media/tasks.md)。本阶段不含多麦位或双向 RTC。主播用 RTMP 正常开播，嘉宾保持 HTTP-FLV 观看；获批后额外从嘉宾发布 H.264/AAC RTP 到 StreamRelay，主播在独立窗口订阅。Go、Protobuf 与 StreamRelay 不需升级协议，本轮使用含 C4.0 的 StreamRelay `c68c8f3`。RTC 票据和媒体均为明文，只在本机可信回环联调，不向公网开放。

**合成源自动验证**　按[一键脚本](#本机一键开发与集成测试脚本)准备 WSL 构建后，从仓库根运行：

```powershell
pwsh -NoProfile -File scripts/itest.ps1 -Tags rtc_it -Run AC158 -VerboseGo
```

用独立 PG、Go 和 StreamRelay 启动两个新构建的 Windows 客户端，不需要实机设备或脚本媒体对端。通过同一套 `rtc_it` 起旧用例，可另外核对真实转发、旧票拒绝和撤权重试。

**实机验证（AC-159）**　按上节配置回环媒体控制面与 `--rtc-url`，StreamRelay 开启 `--rtc-port`。Windows 与 WSL 须互通回环 UDP，不修改防火墙或向局域网/公网开放端口。用 `--list-devices` 获取设备索引。按正常登录流程在不同终端各自输入临时凭据，从仓库根运行（端口非默认时给两端传实际 `--endpoint`）：

```powershell
# A 主播：保持合成源 RTMP；显式开启来宾音频输出
E:/Cache/Build/live-mesh/client/live_mesh_client.exe --auto-access --auto-rtc --video synthetic --audio synthetic --monitor on
# B 嘉宾：保留 HTTP-FLV；使用实际设备，不开本地回放
E:/Cache/Build/live-mesh/client/live_mesh_client.exe --auto-access --auto-rtc --video camera:0 --audio mic:0
```

1. A、B 分别 `join 1001`。A 输入 `start`，等当前场次进入 `LIVE`、B 播放正常。
2. B 输入 `mic-apply <live_id>`，A 输入 `mic-approve <live_id> <application_id>`。A 用耳机听 B 说话，并在 `LiveMesh RTC Guest` 窗口确认摄像头动作。摄像头拍计时器，与 A 显示的时间对照，记录估算的单向视频延迟，不保存媒体。
3. B 输入 `mic-leave <live_id> <application_id>`；确认两端 `RTC_STOP`，`vpool=0 apool=0`，且 B 的 `PLAY_STATS` 帧计数仍增长。再次申请与审批，验证摄像头/麦克风能重开、A 再次见画闻声。最后 A `stop <live_id>`，双方 `quit`。

`--auto-rtc` 默认关闭，独立于 `--auto-access`。`--headless` 使用无头渲染；没有 `--monitor on` 不向设备放音。`RTC_READY` 只表示 UDP 就绪；`RTC_STATS` 的 `vren`/`fps` 按无头渲染或 Win32 新帧绘制计数；启动时间按本端收到私发授权到首帧/PCM 计算，不是媒体单向延迟。`drop` 记录本地丢弃；分轨 RTP 缺口计数的当前口径见下节。`RTC_STOP` 只表示本地已停止，不证明上游已撤权。主播回房不重听旧流。合成源计数不替代实机听音。

### C4.3 RTC 弱网与音画同步

[AC-161～168](openspec/specs/client-rtc-media/spec.md) 在原单端口和 PT 96/97 上复用精简 RTCP。StreamRelay 只转发 SR、RR、NACK 和视频 PLI；嘉宾发布端做原包补发、请求 IDR 和反馈调码，主播订阅端做 60～200 ms 重排、短缺补静音和音频消费时钟同步。仍是一位嘉宾，不改票据、Go/Protobuf 或 RTMP/HTTP-FLV。先升级到支持 C4.3 RTCP 的 StreamRelay，再升级两个 Windows 客户端；旧端仍可 RTP 互通，不能把通流当作反馈可用。

```powershell
# 快测：已构建客户端，且 MinGW bin 在 PATH 中
ctest --test-dir E:/Cache/Build/live-mesh/client -R '^RtcPipelineSim\.' --no-tests=error --output-on-failure
# 真实小闭环：上行一个视频包被丢弃，验证反馈及发布者补包
pwsh -NoProfile -File scripts/itest.ps1 -Tags rtc_it -Run 'TestStreamRelayWindowsRTCWeakNetworkAC167/single-video-drop-up' -VerboseGo
# 完整验证：先独立构建 StreamRelay debug，再由脚本构建本端并运行
pwsh -NoProfile -File scripts/itest.ps1 -Tags rtc_it -VerboseGo -Timeout 600s
```

`RTC_STATS` 保留原字段。`gaps` 是首次观察到的缺口，`vgap`/`agap` 在 C4.3 是播放截止后的残余丢失，`repair` 含期限内自然重排和补包，`rtx` 是发布端成功原包补发。`played` 只计真实 PCM 完整消费，不计 `conceal`；`audio_clock` 区分 `device`、`virtual`、`monotonic`。`av_hist` 为真正呈现时的绝对 A/V 偏移毫秒分布，`-` 表示无样本；`buffer_ms` 是目标，`queue_peak_ms` 是实际压缩包等待峰值，二者不能混作链路延迟。目标、编码器应用和视频原负载实发分别看 `target_kbps`、`applied_kbps`、`video_kbps`，补发开销另看 `rtx_kbps`。

**隔离局域网与设备人工清单（未测）**：只在开发者明确授权的隔离网络验证，不开放公网或将控制接口暴露给客户端；先记录两台 Windows、StreamRelay 版本、链路和编解码配置。在本机先按 [C4.2 实机步骤](#c42-双-windows-客户端单嘉宾连麦) 显式启用摄像头、麦克风、Win32 窗口和耳机输出，再在隔离网络复现同样的授权、观看和播放。用可见拍手／计时器核对口型、声音与画面，分别记录干净链路、受控丢包、延迟、限带和短断时的播放与 `audio_clock=device` 指标；核对下麦、再次授权、关播后资源释放。只留脱敏统计，不保存票据、完整地址或媒体。回环工具只支持 127.0.0.1，不用于改系统网络；没有现场条件就保留未测状态。

完整矩阵、失败复盘与证据目录见[验证记录](openspec/changes/archive/2026-12-26-add-client-rtc-weak-network-sync/tasks.md#验证记录)。自动化使用合成源、真实编解码和无头虚拟消费，不代表真实听看或局域网性能。

### 普通会话客户端

**终端二 · Windows 客户端**　完成上面的 CMake 构建后，输入和 A 相同的测试值。

```powershell
$env:Path = "D:/Dev/Toolchains/MSYS2/mingw64/bin;$env:Path"
$env:LIVEMESH_TOKEN = Read-Host '临时测试值 A' -MaskInput
E:/Cache/Build/live-mesh/client/live_mesh_client.exe --endpoint ws://127.0.0.1:8787/ws --heartbeats 4
```

正常输出依次是 `CONNECTED connect-1`、`PONG ping-1 rtt_us=...` 至 `PONG ping-4 rtt_us=...` 和 `CLOSED`，约 20 秒。省略 `--heartbeats` 会持续运行，设为 0 则登录后退出。

在各自的前台终端按 Ctrl+C 退出。如果启动器屏蔽了 Ctrl+C，Windows 下可用 Ctrl+Break。自动化测试用后台参数 `-stdin-stop`，向标准输入写入一个字节或关闭输入即可请求停机。

- 复现重复登录时，让 A 持续运行。在第三个终端重复客户端步骤，填入同一测试值。第二个进程非零退出并显示 `DISCONNECTED SESSION_IN_USE connect-1`。原客户端继续收到心跳。改填 B 的值可以同时在线。等后台记录 A 已释放后，A 可重新登录并获得新会话。
- 后台每行输出一条 JSON 事件。用 `connection` 区分连接，在同一连接内用 `request_id` 对应请求。下面是拒绝第二条连接后的字段节选，仍有一条连接和一个会话。停机时 `STOPPED` 的连接、会话和房间人数均为零。日志省略凭据、完整会话 ID、原始数据及过长或包含敏感字段的请求 ID。

```json
{"connection":2,"request_id":"connect-1","result":"SESSION_IN_USE","connections":1,"sessions":1}
```

| 结果 | 触发条件与处理 |
| --- | --- |
| `AUTH_FAILED`、`UNAUTHENTICATED` | 凭据无效或认证前请求其他操作，拒绝后断开 |
| `SESSION_IN_USE`、`ALREADY_CONNECTED` | 普通登录争用身份时拒绝新连接。原连接再次认证只返回错误，不切换身份或续期 |
| `AUTH_TIMEOUT`、`HEARTBEAT_TIMEOUT` | 认证等待满 5 秒或已登录后 15 秒没有有效业务保活，关闭连接。客户端每 5 秒发一次 Ping，传输层控制帧不续期 |
| `INVALID_SESSION`、`CORRELATION_MISMATCH` | 心跳缺少或串用会话，或回复与待答请求不匹配，断开后需重新登录 |
| `UNSUPPORTED_DATA`、`MESSAGE_TOO_LARGE`、`MALFORMED_MESSAGE` | 只接收完整的二进制消息，含全部分片最多 65,536 字节，拒绝文本、超限或损坏的消息 |
| `UNSUPPORTED_VERSION`、`INVALID_ENVELOPE`、`UNEXPECTED_PAYLOAD` | 拒绝非 v1、空请求 ID、会话消息携带房间号、首次请求自带会话、载荷缺失或方向错误，只关闭出错连接 |

### 客户端断线恢复

使用同一批构建的客户端和后台。启动时用普通凭据登录。后台发给当前连接一份只在内存使用的恢复凭据。只有持有匹配凭据的新连接能接管尚未超时的旧连接。接管先终止旧会话并移除旧成员，认证成功就换发凭据。后台日志以连接号和结果核对恢复认证，省略客户端提供的恢复请求标签。

交互窗口在传输中断或心跳超时后显示 `RECONNECTING`。最多尝试 3 次，从本地发现故障起共用 20 秒。仅在恢复请求还没发出的临时连接失败时继续重试。输入 `quit` 可以取消。主动退出、业务命令超时、协议错误和 `--heartbeats` 探测不自动恢复。

| 看到的结果 | 含义和后续操作 |
| --- | --- |
| `SESSION_RESUMED` | 身份已恢复。此前已确认进房且没有主动离开的用户会用原昵称重新申请一次进房，另有 5 秒请求时限 |
| `RECOVERED mode=REPLAY from=7 to=10 count=4` | 同场公开变化已按顺序核对至第 10 号。只显示最终名单、场次、麦位与总赞 |
| `RECOVERED mode=SNAPSHOT seq=6` | 已用完整快照恢复至第 6 号。随后从第 7 号开始接收增量 |
| `REJECTED RESULT_UNKNOWN` | 断线时写操作尚未收到回执，结果不明。不会自动重发。已知操作号可用 `op` 查询 |
| `REJECTED ROOM_BUSY` | 自动回房受限，登录保留。按提示等待后手动执行 `join 1001` |
| `UPGRADE_RATE_LIMITED` | 握手受限，按提示等待后重新登录 |
| `DISCONNECTED REAUTH_REQUIRED` | 恢复凭据失效、已用、恢复结果无法确认或重试耗尽。待旧会话释放后重新启动客户端登录 |

后台判定掉线后，**10 秒**内受理同场回房才保留观看资格并换发接入，满 10 秒重新申请。嘉宾掉线立即释放麦位，回房需重新申请。**60 秒**是恢复凭据的有效期。房间内每条公开变化从产生起满 **30 秒**过期，每房最多保留 128 条。事件不全、切场、缺少基线或补发超出消息上限时用完整快照。私有接入、审批、弹幕、点赞增量及榜单不补发。后台重启或客户端退出后都需重新登录。

#### 复验断线恢复

完成[构建与测试](#构建与测试)、[测试库配置](#postgresql-测试环境)和[本机会话测试准备](#自动验证本机会话)后运行以下命令。最后一行还需要[隔离 Redis](#房间缓存测试环境)。

```powershell
go test -count=1 -run TestRecover ./server/internal/gateway ./server/internal/room ./server/internal/signaling
ctest --test-dir E:/Cache/Build/live-mesh/client -R 'Recover|Resume|Reconnect|GapDuringLeave|LeaveIntent' --output-on-failure
go test -tags sessiontest -count=1 -v -run '^TestRecovery' ./server/acceptance/recovery
go test -tags 'sessiontest,cachetest' -count=1 -v -run '^TestRecoveryRank' ./server/acceptance/recovery
```

[回环代理](server/acceptance/recovery/recovery_test.go)只切断 B 的传输，保留窗口进程。真实时钟下让 B 上麦后断开，C 接替，B 回来看到 C 仍在麦。另一次只断客户端一侧，验证旧连接尚在时也能安全接管。对照后台 `recovery_mode`、`event_seq`、`replay_count` 和客户端的恢复行。

12、35、60 秒场景在测试装配中推进后台业务时钟，分别验证重新申请观看、快照和凭据过期。网络与业务心跳都走真实时间。测试时钟和代理不进入正式构建。所有观看和麦位演练仅使用模拟媒体。

### 进入预置房间

保留后台终端。在另外两个 PowerShell 终端分别用临时身份 A 和 B 执行上面的客户端步骤，省略 `--heartbeats 4`。等到显示 `CONNECTED connect-1` 后再输入命令。房间 `1001` 的初始标题是「晚间直播」，改名后以最近一次启动时加载的标题为准，A 是预置主播，B 是观众。未入房的用户只能看到自己的会话状态。

在 B 窗口输入 `join 1001 小林`，首次加入空房的结果如下。

```text
JOINED room-1 room=1001 revision=1 count=1 title="晚间直播" self=B [B VIEWER "小林"]
```

用户标识和角色由服务端决定。同名不影响身份。省略昵称时使用用户标识。非空昵称最多 64 个 UTF-8 字节，禁止控制字符及行、段分隔符。中文通常占多个字节。未知房间、昵称非法会显示 `ROOM_NOT_FOUND`、`INVALID_NICKNAME`，可保留当前登录继续操作。

### 双窗口核对

从刚启动的后台开始，接着 B 先入房的例子，按顺序操作。两个终端的心跳会穿插显示。

| 操作 | A 窗口 | B 窗口 |
| --- | --- | --- |
| A 输入 `join 1001 阿明` | `JOINED`，版本 2，自己是主播 | 自动出现 `SNAPSHOT`，版本 2，自己是观众。两边都能看见阿明和小林 |
| B 输入 `join 1001 换名` | 没有新通知 | 新请求得到版本 2，昵称仍为小林 |
| A 输入 `leave 1002` | `REJECTED ROOM_NOT_FOUND`，留在原房 | 名单保持不变 |
| A 输入 `leave 1001` | `LEFT`，版本 3，清空本地名单，心跳继续 | 版本 3，只剩小林，仍是观众 |
| A 再输入 `leave 1001`，随后 B 输入 `leave 1001` | 重复离房仍为版本 3，之后收不到名单 | `LEFT`，版本 4 |
| A 输入 `join 1001`，随后输入 `quit` | 版本 5，昵称 A，随后关闭连接 | 保持登录，可输入 `quit` 关闭 |

B 主动离房或正常退出立即失去观看资格。异常中断、写失败、慢连接清理或心跳超时时，已获准的 B 可以从后台判定断开起 10 秒内重新登录并进同一场。交互窗口会尝试恢复登录并按原意愿回房。

离房保留登录。直接退出、断线或超时会释放在线身份并退出房间。重新启动客户端后需重新登录、手动进房。版本从后台进程启动起累计，房间变空后继续递增。

| 诊断 | 处理 |
| --- | --- |
| `ROOM_BUSY` | 房间队列已满，操作未受理，可稍后重新输入 |
| `ROOM_REQUEST_PENDING` | 已有进退房、场次、观看或麦位请求在等待结果，后续操作没有发出 |
| `ROOM_REQUEST_TIMEOUT` | 进退房等待满 5 秒仍未确认，客户端断开。重新登录后手动操作 |
| `SLOW_CONSUMER`、`WRITE_FAILED` | 控制消息待发队列已满或写入失败（含 2 秒超时），后台清理该连接 |
| `INVALID_ENVELOPE`、`CORRELATION_MISMATCH` | 名单无效或回复与请求不符，客户端断开，不展示异常名单 |

以下为 A 离房时的后台字段节选。两个会话仍在线，一人在房内。跨窗口核对时使用版本和人数，后台不会打印昵称。

```json
{"connection":1,"request_id":"room-3","result":"LEFT","connections":2,"sessions":2,"room_id":1001,"revision":3,"members":1}
```

### 开播与关播演示

本机模拟只验证业务状态。按[会话演示](#本机会话演示)启动一个后台和两个持续运行的客户端。A、B 各自输入 `join 1001`，A 输入 `start`。下例来自全新进程，实际操作请使用本次返回的编号。

```text
OP start L1 P1 PROCESSING live-1
LIVE id=L1 phase=PREPARING revision=1 room=1001
```

`L1` 是场次，`P1` 是开播操作，`live-1` 是客户端发出的请求号。默认模式下，接着只有 A 显示 `MOCK_ACCESS_GRANTED`，随后两人都看到 `LIVE id=L1 phase=LIVE revision=2 room=1001`。B 在直播中进房或已在房时等到开播，都会自动申请观看。场次、名单和观看结果分别计数。

### 观看授权与撤权

默认模式下，只有 B 看到以下两行。只显示办理结果，不显示模拟地址。

```text
WATCH W1 L1 REQUESTING generation=1
WATCH W1 L1 GRANTED generation=1
```

B 输入 `watch-status W1` 可查看本人的结果。A 查询同一编号收到 `WATCH_NOT_FOUND`。在同一场直播中，可分别验证以下行为。

| B 的操作 | 预期结果 |
| --- | --- |
| 主动执行 `leave 1001` 后重新 `join 1001` | 旧记录变为 `EXPIRED`，新记录分配新编号 |
| 正常 `quit` 后重启并进房 | 原资格立即失效，重新申请 |
| 强制结束 B 的演示进程，在后台判定异常后的 10 秒内重新登录并进房 | 先显示 `RENEWING`，再显示 `GRANTED`，沿用原 W 编号，代次加一 |
| 仅登录，满 10 秒再进房 | 原编号失效，按新编号申请 |
| 窗口中 A 关播 | 原资格失效，未开新场时再次进房不会自动申请 |

| 接着操作 | 需要核对的结果 |
| --- | --- |
| B 输入 `stop L1` | B 收到 `HOST_REQUIRED`，L1 继续直播 |
| A 再输入 `start` 或 `op P1` | 返回同一个 L1、P1 和最新结果，不重复发放接入 |
| A 输入 `leave 1001` 后重新 `join 1001` | A 仍能管理 L1。退出后重新登录也要再次进房，空房不会结束场次 |
| A 输入 `stop L1` | A 拿到关播操作号 S1，两人看到 L1 的 `ENDED`，仍在房间内 |
| A 输入 `op S1` | 查看这次模拟撤权结果。默认模式收到确认后为 `SUCCEEDED` |
| A 输入 `start`，再输入 `stop L1` | 新场为 L2，旧命令只返回 S1，L2 继续直播 |

**复现未决操作**　在已设置临时凭据的后台终端退出旧进程，以以下命令重新启动。两个客户端重新登录、进房，重复上述流程。重启保留房间资料，清空会话和业务内存记录，编号从头开始。

```powershell
E:/Cache/Build/live-mesh/out/livemesh.exe -listen 127.0.0.1:8787 -mock-media hold-revoke
```

| `-mock-media` | 如何核对 |
| --- | --- |
| `normal`（默认） | 依次发放模拟接入、通知就绪，关播后确认撤权 |
| `hold-ready` | A 收到模拟接入，两端停在准备中。等满 5 秒查 `op P1` 得到 `PENDING`。此时仍可 `stop L1`，随后 P1 为 `CANCELLED` |
| `hold-revoke` | `stop L1` 后立即 `start`，两端看到 L2 直播中。自关播起满 5 秒查 `op S1`，结果仍为 L1 的 `PENDING` |
| `deny-watch` | B 只看到 `FAILED` 和 `WATCH_DENIED`，主播继续直播。离房后重新进房可触发新申请 |
| `deny-revoke` | 关播后 A 查 `op S1`，B 查 `watch-status W1`，两者均显示撤权失败 `REVOKE_DENIED`，原资格仍失效 |

加上 `-mock-address path`（默认）或 `-mock-address query` 可切换两种模拟地址格式。两者都不发真实网络请求。

B 重新入房后可输入 `watch-status W1` 核对本人旧记录。个人撤权和整场撤权均显示处理进度。资格已失效时，`PENDING` 表示等满 5 秒仍没有模拟器的最终确认，`FAILED` 表示明确失败，均不恢复观看资格。A 仍使用 `op S1` 查询整场结果。

未知模式或地址格式会以 `START_FAILED` 退出。模拟接入值不会显示在终端。演示不采集、发布或播放音视频，模拟就绪和撤权成功均不能证明真实媒体已开始或停止传输。

| 输出 | 含义与处理 |
| --- | --- |
| `PROCESSING` / `PENDING` | 后台已受理，等待模拟结果。满 5 秒仍无结果时显示未决，可继续按操作号查询，查询不会延长等待时间 |
| `SUCCEEDED` / `FAILED` / `CANCELLED` | 操作完成、明确失败或准备中被取消。发布和撤权明确失败的原因分别为 `PUBLISH_DENIED`、`REVOKE_DENIED` |
| `NOT_IN_ROOM` / `HOST_REQUIRED` | 先用主播身份 A 进入房间。昵称不会改变角色 |
| `LIVE_NOT_FOUND` / `OPERATION_NOT_FOUND` | 场次号或操作号不存在，核对当前后台进程返回的编号 |
| `LIVE_ENDED` / `REQUEST_CONFLICT` | 场次已结束且没有可复用的关播操作，或已受理的请求号被用于不同命令 |
| `ROOM_REQUEST_PENDING` | 正等待前一条进退房或场次命令的回复，后续命令没有发出 |
| `LIVE_REQUEST_TIMEOUT` | 客户端等满 5 秒仍未收到场次命令回执，断开且不自动重发。重新登录并入房核对状态 |
| `HEARTBEAT_TIMEOUT` | 15 秒没有有效业务保活。场次推送不延长心跳期限 |

### 模拟嘉宾麦位

本机演示使用一个后台、三个独立 Windows 客户端。先停止上个演示后台。在同一终端保留上方设置的 A、B 临时凭据，另设可选的 C。A 不占嘉宾席。使用全新后台时下表的编号从 1 开始，重试时请用窗口实际显示的编号。

```powershell
$env:LIVEMESH_TOKEN_C = Read-Host '临时测试值 C' -MaskInput
E:/Cache/Build/live-mesh/out/livemesh.exe -listen 127.0.0.1:8787 -mock-rtc normal -mock-address path
```

分别在三个客户端窗口设置 `LIVEMESH_TOKEN`，输入对应的 A、B、C 测试值。按上文运行客户端，省略 `--heartbeats`。每步等到出现预期结果再继续。

| 窗口与操作 | 核对结果 |
| --- | --- |
| A 输入 `join 1001`，再输入 `start` | L1 先准备，再进入 LIVE |
| B 和 C 依次输入 `join 1001` | 两人各自看到自己的 WATCH GRANTED，首次快照显示 `mock_seat=empty` |
| B 输入 `mic-apply L1`，再由 C 输入同一命令 | A 收到两条 WAITING，B 只看见 Q1，C 只看见 Q2 |
| A 输入 `mic-approve L1 Q1` | A、B 看到 RESERVED，再看到 ACTIVE。三个窗口都只在确认后显示 `MOCK_SEAT L1 guest=B` |
| A 输入 `mic-approve L1 Q2` | A 和 C 看到 MIC_FULL，C 仍能观看 |
| B 输入 `mic-leave L1 Q1`，再输入 `mic-status Q1` | 三端显示空席。A 和 B 可查询该笔撤权，C 查询会收到 MIC_NOT_FOUND |
| C 再申请，A 输入 `mic-approve L1 Q3` | C 成为嘉宾。A 输入 `mic-leave L1 Q3` 移除。B 再申请后，A 输入 `mic-reject L1 Q4` 拒绝 |
| A 输入 `stop L1`，再输入 `start` | 新场从空席开始。上场申请只可查询历史 |

观众可以用 `mic-leave` 撤回待审批申请。30 秒无人审批会过期。主播暂离取消待批与预占，保留已确认嘉宾。观众异常断开立即释放麦位，10 秒内重新登录、进入同一场次并换发观看接入后，仍需重新申请上麦。主动离房同时撤销观看。

默认 `-mock-rtc off` 返回 `RTC_UNSUPPORTED`。模拟模式 `deny-grant` 和 `hold-grant` 分别验证拒绝与等满 5 秒释放预占。个人下麦使用 `deny-revoke` 或 `hold-revoke` 验证撤权失败或 5 秒后未决。整场撤权沿用 `-mock-media`。更换为 `-mock-address query` 后重复流程，角色与决策相同。MOCK_MIC 和 MOCK_SEAT 只代表本机模拟结果，真实媒体接入与音视频播放另验。

### 实时弹幕

按[模拟嘉宾麦位](#模拟嘉宾麦位)准备 A、B、C 三个窗口，重启后台并使用同批构建的客户端。只验弹幕时无需申请麦位。以下示例从新后台的 L1 开始，按实际场次号操作。

| 操作 | 窗口里应看到的结果 |
| --- | --- |
| A 输入 `join 1001` 和 `start`，等到 LIVE。B、C 分别输入 `join 1001` | 三端看到 3 人。B、C 各自等到本场 `WATCH … GRANTED` |
| B 输入 `chat 大家好！`，无需再敲键盘 | 只有 B 收到 `CHAT_ACCEPTED chat-1`。A、B、C 各显示一行 `CHAT live=L1 batch=1 user=B text="大家好！"` |
| C 输入 `leave 1001`，等到 LEFT。B 输入 `chat 第二条` | 只有 A、B 显示第二条。C 再次进房时看不到这条历史消息 |
| C 重新进房，A 输入 `stop L1`，等到 ENDED。B 再输入 `chat 旧场` | B 收到 `LIVE_NOT_ACTIVE`。A 重新开播，C 获得新场授权后输入 `chat 新场`，三端从 `live=L2 batch=1` 开始 |

**谁能发和收**　直播期间，在房的主播可以直接发言。观众需要本次进房、本场直播的观看授权，否则返回 `WATCH_REQUIRED`。上麦和下麦不影响发言。所有在房者都可收看，包括正在等待观看授权的观众。离房或关播会取消尚未投递的旧批次。

**输入和限额**　输入 `chat <正文>`，正文为 1 至 300 个 UTF-8 字节，100 个「好」恰好到上限。禁止全空白、控制字符和换行，非法输入提示 `INVALID_CHAT_TEXT`。每人每场连续 5 秒内最多受理 3 条，超限提示 `CHAT_RATE_LIMITED`。每次输入都会生成新的 16 字节事件号，相同文字也算新发言。同一用户在同一场内重放已受理事件，60 秒内相同正文只返回 `CHAT_DUPLICATE`，改动正文返回 `CHAT_EVENT_CONFLICT`。重进房不会重置额度和记录。

**回执与显示**　`CHAT_ACCEPTED` 仅表明后台已受理。正文来自批次推送，两者到达顺序不限。最多同时等 4 条回执，第 5 条提示 `CHAT_PENDING_LIMIT`。满 5 秒未收到回执提示 `CHAT_RESULT_UNKNOWN`，不自动重发，迟到回执不再提示。互动入口满时返回 `CHAT_BUSY`，这次发言不会稍后生效。

**核对诊断**　自首条受理起满 50 毫秒、满 4 条或正文共 768 字节即发一批。下一条会超出字节上限时先发送已有内容。后台按连接、场次和批次记录 `chat_batch`，不记录正文。每条连接优先写控制消息，独立保留 16 条控制消息、1 条共享互动回执和两类互动各 2 个待发批次。慢端批次已满时仅丢该端新批，按连接统计 `chat_dropped`。资格失效的批次计入 `chat_expired`，写前取消可见 `chat_skip`。缺批不阻塞后续显示，也不补发历史。弹幕不能替代心跳。

### 直播点赞

使用同一版本构建的后台与 Windows 客户端。直播中的进房结果必须携带点赞初值，互动回执必须标明种类。升级后重启并重新进房，旧版两端不能混用。

1. 按[模拟嘉宾麦位](#模拟嘉宾麦位)配置 A、B、C。三人进入 1001，A 输入 `start`。假设是新进程的 L1，各窗口应在开播信息行看到 `LIKES live=L1 total=0`。B、C 等待各自的 `WATCH ... GRANTED`。不需要申请麦位。
2. B 连续输入三次 `like`，C 输入两次。每次单独回车，不带数量。发送者分别收到 3 条、2 条 `LIKE_ACCEPTED`。主播 A 尝试自赞会收到 `VIEWER_REQUIRED`，未获本场观看授权的观众收到 `WATCH_REQUIRED`。
3. 逐个核对 A、B、C 的输出。五笔在同一批时，每个窗口各显示一行 `LIKES live=L1 batch=1 delta=5 total=5`。手动输入可能分多批，每个窗口的 `delta` 相加应为 5，最后的 `total` 也是 5。私有回执不加数，公开消息不列出谁点了赞。
4. C 输入 `leave 1001`，再输入 `join 1001`。进房信息应含 `LIKES live=L1 total=5`，不显示历史增量。A 输入 `stop L1`。核对后台同场的两条 `like_contribution`，B 为 3、C 为 2，`like_summary` 总数为 5。再开播时新场从 0 开始，批号从 1 开始。

**计数与限流**　每次有效点赞加 1，每人每场任意连续 5 秒最多 10 次，超限返回 `LIKE_RATE_LIMITED`。同一用户同场 60 秒内重放同一事件只得到 `LIKE_DUPLICATE`。后台受理队列满时返回 `LIKE_BUSY`，不扣额度。弹幕单独计数和限流。客户端最多等待 10 笔点赞和 4 条弹幕，点赞等待已满时提示 `LIKE_PENDING_LIMIT`。满 5 秒未收到结果会提示 `LIKE_RESULT_UNKNOWN`，后台可能已计数，客户端不会自动补发。

**合批与恢复**　从首笔起满 100 毫秒、满 10 笔或已知载荷达到 256 字节就发一批。下一笔会超限时先发已有批次。慢端漏收时只丢该端新批，后续批次或再次进房用本场总数校正。例如已看到 3，漏收 2，又收到 1，显示 `delta=1 total=6`。离房不扣减已计贡献。总数与贡献只保留在本进程当前场次内。

**核对后台**　按 `room_id`、`live_id` 和 `user` 统计 `result=LIKE_ACCEPTED`，与关播贡献和总数核对。每个接收端各有 `like_batch` 投递记录，不能把这些投递次数相加当成点赞数。查看 `like_dropped` 和 `like_expired` 可区分慢端丢批与订阅失效。验证范围见[三端进程测试](server/acceptance/mic/likes_session_test.go)和[受控连接测试](server/internal/gateway/likes_test.go)。

### 本场互动榜

按[房间资料的缓存配置](#查询房间资料)为后台设置 `LIVEMESH_REDIS_URL` 和 `LIVEMESH_CACHE_NAMESPACE`。配套更新两端并重新进房。直播中所有在房成员都可输入 `rank`（默认前 10）或 `rank 1`（前 1），K 为 1 至 50 的整数。未进房提示 `NOT_IN_ROOM`，未直播提示 `LIVE_NOT_ACTIVE`，错误参数只显示命令帮助。

1. A 开播，B、C 获准观看。C 先输入五次 `like`，B 发送一次 `chat 大家好` 并输入两次 `like`。首次受理的观众弹幕加 3 分，点赞加 1 分，重复、拒绝和主播发言不加分。
2. 等待本批写入后，C 输入 `rank 1`。下例中的版本和时间随实际批次变化。每行依次为名次、用户 ID 和累计分。同分按 ID 升序，榜外本人仍能查到名次。A 和零分观众看到 `SELF UNRANKED`。

   ```text
   RANK live=L1 version=3 as_of_ms=1797768000123 lag_ms=240 count=1
   1 B 5
   SELF 2 C 5
   ```

3. C 再点一次赞，输入 `rank`，应看到 C 6 分领先 B 5 分。同场离房再进仍保留得分。关播后不可查，下一场从空榜开始。未配置 C 时可用 A、B 验证空榜和单人上榜。

后台按 200 毫秒或 32 笔合批，正常本机目标为受理后 1 秒内可读。`as_of_ms` 是最后已写批次的受理截止时间（Unix 毫秒），空榜取开播时间。`lag_ms` 是读取时距该时间的间隔，空闲时也增长。查询按需发起，等待中再次输入提示 `RANK_QUERY_PENDING`，满 5 秒超时提示 `RANK_QUERY_TIMEOUT`，不会自动重发。

Redis 不可读时提示 `RANK_UNAVAILABLE`。互动不等写榜，短时故障会重试同一批，长时间中断可能少计。关播后按 `rank_summary` 核对期望分、实际分、差额、队列丢弃和未确认分，无法核对时显示 `unknown`。正常封存后保留 24 小时。仅供本场展示，不用于结算。见[真实进程演示](server/acceptance/rank/rank_session_test.go)。

### 自动验证本机会话

若用脚本启动后台并将标准错误重定向到管道，脚本应持续读取日志。管道写满会阻塞同步日志输出，可能导致客户端等不到回复。

在已配置 MinGW 路径的终端按[PostgreSQL 测试环境](#postgresql-测试环境)设置 `LIVEMESH_TEST_DATABASE_URL`。测试自备临时凭据和随机回环端口，启动真实进程及受控对端，普通 Go 测试和 CTest 不启动对端。全量套件需要后台、客户端和 M4 压测工具三个可执行文件。`sessiontest` 覆盖登录、房间资料、升级限速、场次、观看、麦位、互动及断线恢复。三客户端场景按两种地址规则分别验证满席、断开换人、观看恢复和立即重开。观看测试分别用 `path` 和 `query` 核对换发、到期、明确拒绝和未决撤权。覆盖双客户端演示、受控对端、异常断开与单侧心跳超时。

```powershell
# 全量会话套件还需按「房间缓存测试环境」提供独立的 LIVEMESH_TEST_REDIS_URL。
# 也可直接用 pwsh -NoProfile -File scripts/itest.ps1 -Tags sessiontest -WithRedis 代替本段。
pwsh -NoProfile -File scripts/dev.ps1 build
if ($LASTEXITCODE) { throw '构建失败' }
$env:LIVEMESH_SERVER = (Resolve-Path 'E:/Cache/Build/live-mesh/out/livemesh.exe' -ErrorAction Stop).Path
$env:LIVEMESH_LOADGEN = (Resolve-Path 'E:/Cache/Build/live-mesh/out/loadgen.exe' -ErrorAction Stop).Path
$env:LIVEMESH_CLIENT = (Resolve-Path 'E:/Cache/Build/live-mesh/client/live_mesh_client.exe' -ErrorAction Stop).Path
$env:LIVEMESH_TEST_RESULTS = 'E:/Cache/TestResults/live-mesh'
[IO.Directory]::CreateDirectory($env:LIVEMESH_TEST_RESULTS) | Out-Null
go test -tags sessiontest -count=1 -timeout 240s -v ./server/acceptance/...
if ($LASTEXITCODE) { throw '本机会话验证失败' }
```

## Protobuf 业务信令

M0 已于 2026-12-19 验收。[现行规格](openspec/specs/signaling/spec.md)与[归档证据](openspec/changes/archive/2026-12-19-add-signaling-protobuf/tasks.md#验证记录)覆盖离线互读、请求关联和拒绝条件。

两端使用同一份 [signaling.proto](shared/protobuf/client/v1/signaling.proto)。CMake 通过 vcpkg 基线中的 Protobuf `6.33.4#2` 自动生成 C++ 文件到 `E:/Cache/Build/live-mesh/client/`，无需 Go。Go 生成文件 [signaling.pb.go](generated/go/client/v1/signaling.pb.go) 随源码维护。

在线场次命令使用 `StartLive`、`StopLive` 和 `GetOperation`。`OperationStatus` 单独回复发起者，`LiveSnapshot` 向在房成员同步公开状态，`PublishAccess` 只送达首次申请时的主播入房记录。`Joined.live` 携带最新场次，首次开播前该字段为空。

以下规则适用于离线进房样例。每条消息是一个原始二进制 `Envelope`。Go 接收 `JoinRoom`，C++ 接收 `Joined`。两端只交付通过全部检查的消息，按下表顺序返回首个错误。已知载荷可与合法的未知普通字段共存。

| 顺序 | 拒绝条件 | 结果 |
| --- | --- | --- |
| 1 | 无法完整解析 | `MALFORMED_MESSAGE` |
| 2 | 版本缺失或不为 1 | `UNSUPPORTED_VERSION` |
| 3 | 请求 ID 为空或房间 ID 为零，包括缺失 | `INVALID_ENVELOPE` |
| 4 | 没有本方向预期的载荷 | `UNEXPECTED_PAYLOAD` |

两条合法消息之间的 ID 比对仅用于互通测试。任一 ID 不匹配时报告 `CORRELATION_MISMATCH`。

### 重生成 Go 类型

仅在修改协议或核对生成结果时需要。完成上面的客户端配置后，在仓库根目录的 PowerShell 终端运行。以下命令只为当前终端设置插件路径。核对 protoc 为 `libprotoc 33.4`，插件和 Go 运行库均为 `v1.36.12`。

```powershell
$env:GOBIN = Join-Path $PWD '.agents/bin'
$env:Path = "$env:GOBIN;$env:Path"
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
$protoc = 'E:/Cache/Build/live-mesh/client/vcpkg_installed/x64-mingw-dynamic/tools/protobuf/protoc.exe'
& $protoc --version
protoc-gen-go --version
go list -m google.golang.org/protobuf
& $protoc -I shared/protobuf --go_out=. '--go_opt=module=github.com/Hex4C59/live-mesh' shared/protobuf/client/v1/signaling.proto
go test -count=1 ./server/internal/signaling
```

核对生成差异，连同协议源文件一起维护。单独修改生成文件会在下次生成时被覆盖。

### 单独运行离线互通测试

在同一终端完成客户端配置后，从仓库根目录执行。每次使用新的临时目录，C++ 写出 `JoinRoom`，Go 读取并回写合成的 `Joined`，C++ 读回并检查标题、请求 ID 和房间 ID。测试辅助程序只在显式构建时生成。

```powershell
cmake --build E:/Cache/Build/live-mesh/client --target signaling_interop
if ($LASTEXITCODE) { throw '互通辅助程序构建失败' }
$env:LIVEMESH_INTEROP_HELPER = (Resolve-Path 'E:/Cache/Build/live-mesh/client/signaling_interop.exe').Path
$results = go test -tags interop -count=1 -v -run '^TestInterop' ./server/internal/signaling
$results
if ($LASTEXITCODE -or ($results -match '^--- PASS: TestInteropAC0[1-8] ').Count -ne 8) { throw '互通用例失败或未执行完整' }
```

普通 Go 单测和 CTest 分别在各自语言内运行。上述互通测试通过临时文件交换两端的进房样例。它不连接网络、不创建房间，也不代表媒体联调。
