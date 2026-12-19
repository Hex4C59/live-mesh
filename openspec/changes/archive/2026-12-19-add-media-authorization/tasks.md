# Tasks

**2026-12-19 · Accepted 已验收本机模拟授权与撤权。** [验证记录](#验证记录)涵盖以下全部场景。 AC-01 至 AC-21 见[观看授权](specs/media-authorization/spec.md)，AC-22 至 AC-24 见[场次隔离与回归](specs/live-lifecycle/spec.md)。两端使用相同编号，测试名带观看功能前缀，以免与历史变更重名。

按[开发制度](../../../../docs/development.md#每次只验证一个行为)逐项执行。每个新行为先写测试，运行并核实失败原因，再完成最小实现、重构和相关回归。对已通过的约束先核对覆盖，保留断言。每项记录命令、用例、失败原因、通过证据与未验证项。涉及目录或职责变更时同步更新对应层级的 AGENTS.md。

## 1. 共享信令与模拟接口

- [x] 1.1 AC-19、AC-24 用 Go、C++ 描述符测试锁定[三种观看消息](design.md#5-新增三种观看消息保持主播操作私有)和旧字段编号。扩展 v1，按 README 生成两端类型，复生成 Go 无差异，核对 12、100 仍未占用及 8 项离线互通通过。同步架构协议清单。
- [x] 1.2 AC-01、AC-02、AC-13 用房间与适配器测试核对发布、非本人发布结果、重复关播及通知用途错配。把布尔撤权标志替换为明确动作，一次迁移生产代码、模拟器、桩和断言。检索旧字段引用为零，原发布就绪和整场撤权回归通过。
- [x] 1.3 AC-06、AC-12、AC-20 先用适配器测试核对两种格式、同一 W 换发后旧值失效及取消后迟到发放。实现格式选择、观看拒绝、撤权拒绝与延迟模式。检查错误配置启动失败、原三种模式仍通过，同步 README 参数表。

## 2. 自动申请与私发

- [x] 2.1 AC-03、AC-04 分别在已有直播和已有成员两条路径记录模拟调用与通知顺序。实现真实进房、首次就绪两个触发点，断言失败进房、准备中和准备失败都未申请。更新架构中的模拟时序。
- [x] 2.2 AC-05、AC-15 用同步屏障交换进房与就绪的顺序，重放进房和模拟回执，再让主播离开。核对每次有效进房和场次组合只申请一次，A 离开不撤销 B。跑房间竞态测试。
- [x] 2.3 AC-02、AC-19、AC-23 先扩展[网关私发测试](../../../../server/internal/gateway/live_test.go)，逐帧核对 A、B 收到的消息。实现定向通知、原成员复核和发送前失效检查。阻塞发送再离房或关播，确认未开始写入的旧值被丢弃，公开快照无私有字段。
- [x] 2.4 AC-06、AC-07 用受控时钟和模拟器验证拒绝、等待满 5 秒、离开及迟到成功。实现申请终态和取消，核对重复进房不重试、实际重进才产生新 W，撤权没有重复调用。

## 3. 退出、恢复与关播

- [x] 3.1 AC-08、AC-09 分别验证离房、正常关闭、中断、写失败、慢连接和心跳超时。统一迁移网关清理、房间入口和测试调用方，传递首次判定时间与原因。核对成员版本、登录占用、重复清理及 15 秒心跳规则，更新断开说明。
- [x] 3.2 AC-09、AC-11 用可控时钟验证无人进房也会到期、只登录不延长、恰好 10 秒及超过 10 秒的进房先撤旧再申请。核对清理一次并分配新编号，测试不依赖实际休眠。
- [x] 3.3 AC-10、AC-12 在 9.999 秒受理同场进房，跨过原截止点完成换发。分别测试成功、拒绝、5 秒无回复和再次断线。核对 W 编号、代次、接收连接、旧值失效、旧定时器和失败清理。
- [x] 3.4 AC-13、AC-14 对申请中、已授权、窗口内、换发中分别关播两次并立即重开。实现整场撤权覆盖和晚到结果隔离，断言整场只提交一次、旧场不能发放、L2 权限与版本不受影响。
- [x] 3.5 AC-21、AC-22 先使媒体任务、普通命令和单连接发送队列分别饱和。实现预留与释放，核对 `WATCH_BUSY`、`ROOM_BUSY`、在途清理、关播、健康连接心跳及 5 秒内停机。对拥塞用例重复运行竞态检测。

## 4. 查询与 Windows 双窗口

- [x] 4.1 AC-16、AC-17 用网关测试覆盖本人旧 W、他人 W、未知 W、错误会话、房外查询及 B 查询 P1 和 S1。实现观看查询，检查拒绝无明细、历史不带接入、原主播操作权限不变。
- [x] 4.2 AC-16、AC-18 分别注入个人与整场撤权成功、拒绝、5 秒未决、迟到或重复确认。核对 W 与 S1 所示结果、不可逆的业务失效及终态保护，更新撤权查询说明。
- [x] 4.3 AC-02、AC-10、AC-19 用 C++ 会话测试覆盖申请、换发、过期推送、空值、错配、重放及离房后重进。实现私有状态校验和清空，确认当前代次只提示一次，状态历史与本地视图均无接入值。
- [x] 4.4 AC-16、AC-17、AC-19、AC-24 用受控对端交错发送查询、推送和心跳。实现 `watch-status W1` 与控制台结果，验证错误请求号不能结束等待、5 秒命令超时、推送不续期心跳。更新 README 双窗口命令和预期输出。
- [x] 4.5 AC-03、AC-04、AC-08、AC-10、AC-11、AC-13 扩展[进程测试](../../../../server/live_test.go)，用本机 Go 后台和两个 Windows 客户端复核两种入房顺序、正常离开、异常恢复、到期重进和关播。按 W 编号与代次核对结果，记录脱敏输出。
- [x] 4.6 AC-06、AC-14、AC-18、AC-20、AC-23 用两种地址格式分别跑成功和故障流程。对照归一化轨迹，扫描两端日志、终端和原始连接，核对无跨用户交付，日志及终端无敏感值。补齐 README 故障演示与路线图验证边界。

## 5. 跨工程回归与自审

- [x] 5.1 AC-05、AC-09、AC-14、AC-21、AC-22、AC-24 从根目录执行 `go mod verify`、`go build ./...`、`go vet ./...`、`go vet -tags 'interop,sessiontest' ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./...` 和 `go test -race -count=100 ./server/internal/room`。核对无泄漏、竞态或遗留阻塞。
- [x] 5.2 AC-02、AC-19、AC-20、AC-23、AC-24 按 [README](../../../../README.md#构建与测试)在常规目录及空目录配置构建并运行 `ctest --test-dir client/build --no-tests=error --output-on-failure` 和对应空目录套件。按说明运行[互通](../../../../README.md#单独运行离线互通测试)与[本机会话](../../../../README.md#自动验证本机会话)套件，对照 [M1.3 基线](../2026-12-19-add-live-lifecycle/tasks.md#完整回归)逐名核查原 44 项客户端、8 项互通、15 组进程测试与新增用例。
- [x] 5.3 AC-01 至 AC-24 逐项关联验证证据，复核两端差异、协议清单、目录索引、旧布尔分派和清理入口的残留引用。检查无旧协议回退或弱化断言。运行 `git diff --check` 和本地 OpenSpec `validate --all --strict`，记录实际结果与缺口。

## Workflow follow-up

- 技术检查完成后仅记录 Verified，保留本地修改。人工核对 B 自动申请、主动离房、10 秒内换发、到期重新申请、窗口中关播、拒绝和撤权未决。真实音视频与外部服务联调独立验收。
- 开发者明确验收后才同步两份规格增量并归档。Git 提交、推送另行授权。

## 验证记录

**2026-12-19 · Verified 本机模拟技术验证通过。** 基线为本地 `87ec8c2` 和已验收的 M1.3。两份增量共 24 个场景，新增 21 个，调整 AC-23，保留 AC-22 和 AC-24。证据位于 Git 忽略的 `test-results/_watch-20261219/`。运行方法见 [README](../../../../README.md#观看授权与撤权)。

### 按场景复核

主测试入口为[房间](../../../../server/internal/room/watch_test.go)、[网关](../../../../server/internal/gateway/live_test.go)、[网关时钟与发送队列](../../../../server/internal/gateway/isolation_test.go)、[模拟器](../../../../server/internal/adapters/mock_test.go)、[客户端](../../../../client/tests/watch_test.cpp)和[双进程测试](../../../../server/watch_test.go)。带有原场次编号的旧用例按下表映射到本次场景。

| 编号 | 关键测试 | 观察结果 |
| --- | --- | --- |
| AC-01 | `TestLiveHostAC01`、`TestLiveReturnAC16AC17AC18`、`TestWatchUnknownActionAC01AC02AC13` | 房外、冒充主播或用途不明均无发布接入。重进的主播收不到原接入 |
| AC-02 | `TestLivePrivateAC06AC07AC23`、`TestWatchQueuedAC02AC19AC23` | 核对原始信封，两端只获本人接入。离房或关播后，排队中尚未写出的接入被丢弃 |
| AC-03、AC-04 | `TestWatchTriggersAC03AC04`、`TestLiveNormalAC03AC06AC07`、`TestWatchReentryAC03AC08AC10AC11AC13AC20` | 先入房和后入房均在看到直播状态后收到申请。准备时不发放观看接入 |
| AC-05、AC-15 | `TestWatchConcurrentAC05AC15`、`TestLiveReconnectAC16AC17` | 并发进房和就绪只提交一次，重复通知不多发，主播离开不改变 B 的资格 |
| AC-06、AC-07 | `TestWatchFailureAC06AC07` | 拒绝有原因，等待满 5 秒或离开后迟到成功无效，真实重进才能再次申请 |
| AC-08 | `TestWatchExitAC08AC09`、双进程 leave 与 quit | 主动离开立即撤权，再进房由 W1 变为 W2 |
| AC-09、AC-11 | `TestWatchHeartbeatWindowAC09AC10AC11`、`TestWatchExpireAC09AC11` | 写失败或心跳超时后清理原成员，登录不续期。无请求也能到期，满 10 秒先撤 W1 再申请 W2 |
| AC-10、AC-12 | `TestWatchRenewAC10AC12`、`WatchTest.ReentryAC10AC19` | 9.999 秒受理，10.001 秒成功仍为 W1 第 2 代。失败、超时和换发中断均触发清理 |
| AC-13、AC-14 | `TestWatchStopAC13AC14`、`TestWatchFaultsAC06AC14AC18AC20AC23` | 申请、获准、断线、换发四种状态同样只发一次整场撤权。重开后旧回执不改变 L2 |
| AC-16、AC-17 | `TestWatchQueryAC16AC17`、`TestLivePrivateAC06AC07AC23`、`WatchTest.HistoryAC16AC17AC19` | 查询验证会话和成员，A 无法枚举 B 的记录，B 不能查询 P1 或 S1。旧结果不覆盖当前授权 |
| AC-18 | `TestWatchRevokeAC16AC18` | 个人与整场撤权分别核对处理中、未决、拒绝、成功、迟到及重复确认。明确失败不被覆盖 |
| AC-19 | `WatchTest` 全部 6 项、`TestWatchQueuedAC02AC19AC23` | 错误目标、旧版本、空接入及重复通知无法完成无关请求。命令和保活各自超时 |
| AC-20 | `TestWatchMockRulesAC06AC12AC20` 与两组观看进程测试 | 两种格式产生不同接入值。每种格式跑 5 种离开与重进流程、3 种故障流程，共 16 项，业务结果与接收方一致 |
| AC-21、AC-22 | `TestWatchReserveAC21AC22`、`TestLiveReservedStopAC22`、`TestLiveSlowViewerAC22` | 容量不足明确拒绝，保留个人和整场清理位置。慢连接隔离，停机计数归零 |
| AC-23 | 网关私发与双进程日志检查 | 保留原公开快照逐字段断言，新增 B 私有结果逐帧检查，未发现跨用户接入、完整会话、临时凭据或接入地址泄露 |
| AC-24 | 描述符、离线互通、`WatchTest.NoHeartbeatAC19AC24` 及原基线 | 原字段号不变。新增 50–52，12 与 100 未占用。私有消息不续期心跳，历史测试清单无缺失 |

### 从失败到通过

| 复核入口 | 首次发现与修复 | 本机日志 |
| --- | --- | --- |
| Go、C++ 契约和模拟器 | 缺观看类型，C++ 只有 16 个分支，空用途任务误发发布接入，观看无结果。扩展为 19 个分支并按动作分派。请求字段定为 `watch_query`，避免 Go 生成的同名方法冲突 | `contract-red`、`cpp-contract-red`、`purpose-red`、`mock-red`，复验见 `contract-green`、`cpp-contract-green`、`purpose`、`mock-final` |
| 自动申请与私发 | 最初只有公开快照，授权未交付，随后网关等不到私有消息。打通通知和出队取消，验证迟到授权不会生效 | `trigger-red`、`duplicate-red`、`private-red`、`failure-red` 与对应 green 日志 |
| 时间与撤权 | 离开未清理、窗口内误建新编号、关播又重复个人撤权、观看挤占清理位置。修复后到期边界测试首次即通过 | `exit-red`、`renew-red`、`stop-red`、`busy-red`，复验见 `exit-green`、`renewal`、`expiry`、`stop-green`、`pressure`、`transport-boundary` |
| 查询与客户端 | 查询被关闭、撤权结果缺失、合法推送报 `UNEXPECTED_PAYLOAD`、历史回复报关联错误。扩展查询与推送处理，旧进程测试改为显式核对新消息后再核对原回复 | `lookup-red`、`revoke-red`、`watch-cpp-red`、`cpp-query-red`、`process-red`，复验见 `lookup-green`、`revoke-green`、`grants`、`query-cpp-green`、`process-watch`、`process-faults` |

表中日志文件名均加 `.log`。编译期间修正了模拟器桩、发送队列参数、重复声明和命令枚举分派等问题。编译错误与测试夹具退出顺序问题均未作为行为红灯。

### 完整回归

从仓库根目录执行，环境变量及工具路径按 [README 构建步骤](../../../../README.md#构建与测试)设置。

| 实际检查 | 结果 |
| --- | --- |
| `go mod verify`、`go mod tidy -diff`、`go build ./...`、`go vet ./...`、`go vet -tags 'interop,sessiontest' ./...` | 通过，无模块差异 |
| `go test -count=1 ./...`、`go test -race -count=1 ./...`、`go test -race -count=100 ./server/internal/room` | 通过。另用 `go test -race -count=10 -timeout 30s -run 'AC22|WatchReserve|WatchQueued' ./server/internal/...` 和 `go test -race -run WatchHeartbeatWindow -count=10 ./server/internal/gateway` 复验 |
| `cmake --build client/build` 和 `ctest --test-dir client/build --no-tests=error --output-on-failure` | 50/50，通过原 44 项及新增 6 项 |
| 在 `test-results/_watch-20261219/fresh` 空目录用 Ninja、MinGW、Debug 配置，构建 `live_mesh_client unit_tests signaling_interop`，对该目录执行相同 CTest 检查 | 50/50，逐名比对无缺失 |
| 重新生成 Go 类型并核对哈希，使用两个构建目录的助手分别执行 `go test -tags interop -count=1 -v -run '^TestInterop' ./server/internal/signaling` | 复生成无差异，均 8/8 |
| `go build -o ./out/livemesh.exe ./server` 后执行 `go test -tags sessiontest -count=1 -timeout 150s -parallel 12 -v ./server`。使用空目录客户端和 `go test -race -count=1 -tags sessiontest -timeout 150s -v -parallel 10 ./server` 复验 | 两套均 17/17，含原 15 组和新 2 组。竞态检测作用于 Go 测试进程，产品子进程使用常规构建 |
| `git diff --check`、本地 OpenSpec `validate --all --strict`、链接与各级索引检查 | 通过。无旧布尔分派、旧清理签名、旧消息别名或静默兼容路径。查询结果中的 `revoke` 是撤权状态枚举 |

### 独立 Windows 控制台复核

在两个隔离的 Windows 控制台进程中注入键盘输入并读取各自屏幕。使用 `query` 地址规则和 `hold-revoke`，A、B 用中文昵称进房。B 首次取得 W1，A 查 W1 被拒。异常结束 B 后重进，沿用 W1 第 2 代。B 主动离房重进得到 W2。A 关播立即重开，B 获得 L2 的 W3。等满 5 秒查询得到以下结果。

```text
OP stop L1 S1 PENDING live-5
WATCH W1 L1 EXPIRED generation=2 revoke=PENDING
WATCH W2 L1 EXPIRED generation=1 revoke=PENDING
WATCH W3 L2 GRANTED generation=1 revoke=NONE
```

首次检查脚本没有持续消费后台标准错误管道，最后一条查询未能及时返回。单独增大屏幕读取范围未解决。改为由独立线程持续读取日志后两次通过，其中一次恢复原屏幕读取上限。见 `windows-drain.log`、`windows-verify.log`。两端退出后连接、会话和成员计数归零。后台仍使用同步诊断输出，脚本重定向时应持续读取。

### 验收边界

限同一台 Windows 机器、单后台进程、房间 1001、两个测试身份和进程内模拟器。重启清空历史。两端需一同更新。未验证真实推拉流、首帧、媒体服务鉴权、真实撤权、生产负载或跨进程恢复。

## 开发者验收

**2026-12-19 · Accepted**　开发者确认本机模拟授权与撤权验收通过。21 项任务已完成，覆盖 24 个场景。正式规格包含[观看授权与撤权](../../../specs/media-authorization/spec.md)和[场次信息隔离](../../../specs/live-lifecycle/spec.md)。本次验收限上文记录的本机范围，真实音视频与外部媒体鉴权另行验收。
