# Tasks

**M2.3b · Accepted 已验收。** 依据[提案](proposal.md)、[编号场景](specs/live-likes/spec.md)和[关键设计](design.md)执行。每项新行为先写最小失败测试并记录实际失败原因，完成最小实现后复跑该用例，重构后回归同组场景。既有行为先建立通过基线。随各项维护相关目录的 `AGENTS.md`，记录测试名、命令、条件与结果。

## 1. 同批升级两端信令

- [x] 1.1 AC-06、AC-11、AC-25 检查工作区和各级约定，复跑 Go 及 C++ 原信令、弹幕、会话与离线样例。记录原字段编号、合批边界与三端演示基线。
- [x] 1.2 AC-05、AC-06、AC-07 先在 Go 描述符和 C++ `Signaling.PayloadContract` 断言新增字段、种类、类型与初值存在性。更新[协议源](../../../../shared/protobuf/client/v1/signaling.proto)，按 [README](../../../../README.md#重生成-go-类型) 生成 Go 类型，以 CMake 生成 C++ 类型。复验二次生成、保留编号并更新架构协议表。
- [x] 1.3 AC-04、AC-06 用 Go 解码及回环测试先覆盖分片、已知字段与未知扩展、请求方向、错误版本、空标识、15／17 字节事件号和 65,536／65,537 字节边界。实现协议判定，核对错误种类与违规连接隔离。
- [x] 1.4 AC-06、AC-07、AC-16、AC-25 先用 C++ 编解码测试覆盖两种合法批次、错误混装、缺种类和直播中缺初值。同步迁移原弹幕回执及在线进房消息的构造与测试样例，复验非法批次整体拒绝和原离线互通，不增加旧消息兜底。

## 2. 发起资格与单次计数

- [x] 2.1 AC-02、AC-03、AC-04 用房间和网关测试覆盖冒用、主播自赞、未进房、旧版本、非直播场次和拒绝顺序。把单一发言标志改为角色与观看状态，验证主播仍能发弹幕，未知字段不能指定点赞人或次数，更新权限说明。
- [x] 2.2 AC-02、AC-10、AC-15 以模拟观看事件验证申请、拒绝、换发、迟到授权、主动离房、上下麦、主播暂离和关播。接入资格切换，核对重连只恢复观看机会，未再获准不能用旧回执绕过权限。
- [x] 2.3 AC-01、AC-09、AC-11 用固定事件号和同步起点验证重复、换请求号、跨用户、跨互动种类与并发重放。接入独立查重与首次计数，核对十次并发只计一次，B 与 C 贡献之和等于本场总数。
- [x] 2.4 AC-08、AC-10、AC-11 用可控时钟验证最后一份额度竞争、滑动 5 秒和 60 秒到期前后、空闲回收、同场重进及跨场清零。实现独立限流，核对每人至多 120 条点赞历史、到期不减贡献，补充限额说明。
- [x] 2.5 AC-20、AC-23 暂停消费并缩小容量，分别填满点赞、弹幕、普通命令入口。验证满载不记账、不扣次数，恢复后可首次受理，保留心跳和关播容量。另核对两类默认受理容量各为 32。

## 3. 合批、进房与出站顺序

- [x] 3.1 AC-01、AC-12、AC-13 先用固定时钟和规定长度样例检查 99／100 毫秒、10 笔、恰好 256 字节和将超限的分批。完成独立合批。暂停再恢复消费，验证每批只反映本批末尾总数，重放不会触发额外刷批。
- [x] 3.2 AC-11、AC-12、AC-17 交错发送两类互动，验证各自批号与时钟互不影响。复用订阅筛选和投递逻辑，回归原 `TestFlushAC10`、`TestAudienceAC11AC12AC13` 以及正文限制。
- [x] 3.3 AC-14、AC-16 在建立订阅、取初值、排入进房结果和通知名单处控制先后。让一笔点赞分别落在加入前后，接入同一时刻的总数与订阅，核对 C 初值 2、随后增加 1、累计 3。复验开播首批和新人欢迎语时序，更新架构说明。
- [x] 3.4 AC-15、AC-23 使同一场分别存在未刷、排队、已开写的点赞，离房重进并立即关播重开。验证失效取消、旧场关播汇总、迟到请求和批次隔离，新场计数及批号独立。
- [x] 3.5 AC-20、AC-21、AC-22 扩展[受控连接](../../../../server/internal/gateway/isolation_test.go)单独阻塞 C 点赞写入。先复现积压，再实现有界分队列和控制优先。核对 16 个控制位置、1 个私有回复位置、每类 2 个批次位置、只丢 C 新批及恢复后校正。复验两端心跳、麦位、关播、2 秒写超时、15 秒保活与 5 秒停机。
- [x] 3.6 AC-01、AC-21、AC-23 用已知临时凭据和事件序列交叉检查日志。验证分类计数和按人贡献，拒绝、重放及多端投递不增加总数，公开消息无个人点赞明细，诊断无凭据、会话原文或接入值。记录核对方法。

## 4. Windows 命令、回执和显示

- [x] 4.1 AC-05、AC-18 先测 `like`、带参数、无房间、未直播和随机源失败。接通控制台与会话库，复用系统随机源。解析真实请求核对每笔有独立事件号，输入错误不发包，更新命令帮助。
- [x] 4.2 AC-07、AC-18、AC-19 注入交错回执、错种类、错事件号和从未发出的请求号。分别填满 10 个点赞与 4 个弹幕等待位置，验证 5 秒前后、迟到与重复、未自动重试。迁移通用等待逻辑后复验心跳、查询与关播不被占用。
- [x] 4.3 AC-07、AC-14、AC-15、AC-16、AC-17 先测直播进房初值、重复进房和旧订阅、漏批、同号弹幕、重复与乱序批次。验证 3 → 漏掉 2 → 收到 1 时窗口显示 `delta=1 total=6`，旧场迟到不改新场。更新 README 操作与限制。
- [x] 4.4 AC-01、AC-02、AC-23、AC-25 在 `sessiontest` 启动真实 Windows 三端，B 点 3 次、C 点 2 次，分别核对每端增量之和、累计数和私有回执，另验晚入、重进和重开。固定时钟用例单独核对恰好一批及重放。把三窗口复验步骤写入 README。
- [x] 4.5 AC-24、AC-25 参考[故障测试](../../../../server/cache_session_test.go)，以不配置 C 的双端模式阻断 Redis 和数据库读取。核对缓存到期后查房失败、点赞和弹幕仍可用、主播能关播、重启仍校验资料。更新组合标签命令。

## 5. 跨工程回归与自审

- [x] 5.1 AC-01 至 AC-25 在根目录执行 `go build ./...`、`go test -count=1 ./...`、`cmake --build client/build` 和 `ctest --test-dir client/build --no-tests=error --output-on-failure`。按 README 重建后台、客户端及互通程序，分别运行 `interop`、`sessiontest`、`dbtest`、`cachetest` 和组合标签，记录实际通过、失败与跳过数。
- [x] 5.2 AC-08、AC-09、AC-14、AC-15、AC-20、AC-21、AC-22 运行 `go test -race -count=1 ./server/internal/interaction ./server/internal/room ./server/internal/gateway`，复跑临界顺序测试，核对无重复记账、数据竞争或遗留任务。
- [x] 5.3 AC-01 至 AC-25 检索旧的共享资格、单类批次分派、回执构造与调用点，确认迁移完整。复核生成物、文档索引和日志，执行 `git diff --check` 与 OpenSpec 严格校验。按编号汇总失败原因、实测证据、模拟边界及未验证项。

## 验证记录

2026-12-20 在 Windows 本机、基线 `546151d` 上验证。使用配套的 Go 后台、MinGW C++20 客户端、回环 WebSocket、专用 PostgreSQL 17.12 和 Redis 7.0.15 测试实例。模拟媒体只产生业务状态。日志留在本机忽略目录 `test-results/_likes-20261220/`，下文提供可独立核对的结论和复跑入口。

**三端结果**　按[操作步骤](../../../../README.md#直播点赞)验证。真实进程通过标准输入输出操作，B 在上麦前、上麦中和下麦后各点 1 次，C 点 2 次。逐笔等待时三端各收到 5 批，最后一行均为 `LIKES live=L1 batch=5 delta=1 total=5`。C 重新进房看到 `LIKES live=L1 total=5`，没有历史增量。关播日志中 B 为 3、C 为 2、L1 为 5。L2 开播时三端均为 0，C 再点一次，首批为 1。另用受控时钟在同一窗口输入五笔并重放 B 第一笔，三端各收到一批，增量和总数均为 5。

### 测试先行与修复

| 阶段 | 首次失败或回归问题 | 修复与复验 |
| :--- | :--- | :--- |
| 基线与信令 | 基线 Go 111、CTest 70、互通 8、选定进程 5 组通过。扩展契约测试后缺少互动枚举，C++ 只识别原 32 个分支。合法点赞和 65,536 字节分片被拒，C++ 未识别缺失种类及混合批次 | 保留 70、71、72，新增 73，明确种类、批次互斥和初值存在性。Go 重生成前后 SHA-256 相同，CMake 生成 C++ 类型。同步迁移在线进房和回执构造 |
| 受理与订阅 | 新接口缺失，随后收满 32 笔后一直忙，进房初值为空，首批投递为 0 | 分开处理角色和授权，两类独立限流、查重与消费。取初值与创建订阅同步完成。先排入进房控制消息再允许投递 |
| 合批与慢端 | 共享队列挤掉弹幕，缺少点赞丢批、过期和关播贡献证据。延迟消费曾将同窗 10 笔拆成 5 批。回执写超时时未留下首次受理日志 | 分开排队并轮流写，控制优先。按受理时间处理积压，延迟消费用例连续 100 次通过。记录受理结果不依赖回执送达，关播在锁外交付汇总 |
| Windows 与回归 | 无点赞命令、视图总数或独立等待位置。旧后台没有进房初值。初版控制台把总数插在场次和人数之间，原重开测试失败 | 两端配套构建。共用事件号生成和超时逻辑，按种类独立跟踪。初值移到原信息行末尾，保留重开断言。全量会话复跑通过 |

### 验收场景证据

下表测试名可用作过滤前缀。后台证据见[受理](../../../../server/internal/interaction/likes_test.go)、[合批](../../../../server/internal/interaction/batch_test.go)、[房间](../../../../server/internal/room/likes_test.go)、[网关](../../../../server/internal/gateway/likes_test.go)及[慢端流程](../../../../server/internal/gateway/chat_test.go)。客户端证据见[编解码](../../../../client/tests/signaling_test.cpp)、[会话](../../../../client/tests/interaction_test.cpp)、[三端进程](../../../../server/likes_session_test.go)和[故障进程](../../../../server/cache_session_test.go)。

| 场景 | 证据与观察 |
| :--- | :--- |
| AC-01 | `TestLikeWindows`、`TestLikeDelivery` 核对上述五笔、私有回执、重复事件和各窗口总数。 |
| AC-02 | `TestLikeAccess`、`TestLikeAudience`、`TestLikeWindows` 验证主播自赞、申请中、拒绝、换发中均不受理，未获准成员仍收批，麦位不改变点赞资格。 |
| AC-03 | `TestLikeSession`、`TestLikeAccess` 验证房号、成员、旧进房版本、未开播、准备中、场次不符、关播及主播暂离。拒绝后仍能使用会话。 |
| AC-04 | `TestLikeSession`、`TestLikeDelivery` 分别拒绝未认证与冒用会话，未知扩展不改变身份、计数或公开内容。 |
| AC-05 | `LikeLocal`、`Independent`、`TestLikeWindows` 验证带参数只显示帮助、无房间、未直播、随机源失败，以及两次请求使用不同的 16 字节事件号。 |
| AC-06 | `TestLikeAC06`、`TestLikeFragment` 和两端字段契约验证版本、方向、标识长度、分片、畸形与 65,536／65,537 字节界限。 |
| AC-07 | `Signaling.Likes`、`LikeConfirm` 拒绝错种类、错关联、未知错误、初值错配、空批、混装及非法增量。 |
| AC-08 | `TestLikeWindow` 最后一份额度有 10 个并发请求，1 次成功、9 次限流。5 秒边界前、恰满与紧接着分别拒绝、受理、拒绝。 |
| AC-09 | `TestLikeReplay`、`TestLikeWindow`、`TestLikeDelivery` 同一事件并发 10 次只计 1 次，重放不受剩余额度影响，跨用户独立。 |
| AC-10 | `TestLikeAccess`、`TestLikeWindow`、`TestLikeHistory` 换发前拒绝，恢复后同场查重。60 秒前重复、恰满可再计。空闲清掉 240 条记录，B、C 各 120 的贡献不减。 |
| AC-11 | `TestLikeReplay`、`TestLikeWindow`、`TestFlushAC10` 同号跨类可分别受理。弹幕仍每 5 秒 3 条，同号改正文仍冲突。 |
| AC-12 | `TestLikeFlush`、`TestLikeDelayedFlush` 覆盖 99／100 毫秒、满 10 笔、延迟消费与尾批。 |
| AC-13 | `TestLikeFlush` 分别构造恰好 256 字节和再加一笔将超限，首批分别为 9 和 8 笔，末批总数均为 10。 |
| AC-14 | `TestLikeJoin`、`TestLikeAudience` 固定进房两侧的先后，C 先看到 2，再看到增量 1 和总数 3。 |
| AC-15 | `TestLikeDelivery`、`TestLikeJoin`、`LikeTotals` 旧订阅排队批失效，迟到回执和已在写的旧场批次不影响新场。 |
| AC-16 | `LikeTotals`、`TestLikeWindows` 开播为 0，重进取新初值，重复进房已覆盖前 2 笔时三笔批次只显示 1。 |
| AC-17 | `LikeTotals` 漏收第 2 批后直接显示 `delta=1 total=6`，乱序、重放不回退，同号弹幕可显示。 |
| AC-18 | `Independent`、`LikeConfirm` 交错心跳、查询、关播、两类推送和反序回执，推送不结束等待，回执不加数。 |
| AC-19 | `LikeLimits` 分别占满 10 与 4 个等待位置。4,999 毫秒未过期，满 5 秒逐笔只报一次，旧回复不影响新请求。 |
| AC-20 | `TestLikeBusy`、`TestChatUnderPressure` 核对两类入口各 32 个位置，缩容填满后忙拒绝无副作用。恢复后可用原事件号。普通房间队列满时仍可互动。 |
| AC-21 | `TestLikeQueues`、`TestLikeDelivery` 验证 16 个控制、1 个私有回复和每类 2 个批次位置。C 漏第 4 批，恢复后先收到控制消息，后续第 5 批校正为 13。麦位和关播可继续。 |
| AC-22 | `TestLikeDelivery`、`LikeLimits` 分别核对 2 秒写超时、15 秒缺 Ping／Pong 和 5 秒内停机，虚拟时钟退出时无残留工作。 |
| AC-23 | `TestLikeBusy`、`TestLikeDelivery`、`TestLikeWindows` 逐项区分忙拒绝、重放、限频、丢批、失效。受控关播含 1 笔未刷贡献，B 10 加 C 3 等于 13。回执写失败仍有受理记录，日志未发现测试凭据、完整会话、正文或接入值。 |
| AC-24 | `TestInteractionStorageFailure` 仅配置 A、B，Redis 不可达且数据库读被锁，等待本机缓存到期。两端收到 1 赞和同一条弹幕，查房报 `PROFILE_UNAVAILABLE`，关播成功。`TestStartupNeverUsesRedis` 复验启动依赖。 |
| AC-25 | 配套构建运行离线互通、原会话功能、弹幕回归、三端点赞与双端故障演示。实测数量见下表。 |

### 回归命令与结果

Go 按顶层测试计，CTest 按测试条目计。各组有重叠，不能相加当作独立用例数。环境变量和构建步骤见 [README](../../../../README.md#自动验证本机会话)，涉及数据库和缓存的测试使用专用实例。下表记录最终复跑结果，每组均为 0 失败、0 跳过。

| 命令或标签 | 通过数 | 本地日志 |
| :--- | ---: | :--- |
| `go test -count=1 -v ./...` | 125 | `finalgo.log` |
| `ctest --test-dir client/build --no-tests=error --output-on-failure` | 75 | `finalbuild.log` |
| `go test -tags interop -count=1 -v -run "^TestInterop" ./server/internal/signaling` | 8 | `finalinterop.log` |
| `go test -tags sessiontest -count=1 -timeout 180s -v ./server` | 31 | `finalsession.log` |
| `go test -tags dbtest -count=1 -v ./server/...` | 140 | `finaldb.log` |
| `go test -tags cachetest -count=1 -v ./server/...` | 136 | `finalcache.log` |
| `dbtest,cachetest` 筛选 `TestCommandCache` | 1 | `finalmaint.log` |
| `sessiontest,cachetest` 筛选 `TestConcurrentWindows`、`TestFailureAndShutdown`、`TestStartupNever`、`TestInteractionStorage` | 4 | `finalboth.log` |
| `go test -race -count=1 -v ./server/internal/interaction ./server/internal/room ./server/internal/gateway` | 101 | `finalrace.log` |
| 同三包使用 `-race -count=4` 筛选 Like、Chat、Flush | 84 次 | `finalrepeat.log` |

- 构建通过。执行 `go build ./...`、`go build -o ./out/livemesh.exe ./server`、`cmake --build client/build -j 6` 及 `cmake --build client/build --target signaling_interop -j 6`。
- 常规和四个测试标签合用的 `go vet` 以及 `go mod verify` 通过。Go 生成文件的 SHA-256 为 `3A396DECD68EDF77559F7959A528C57616B80C59C1F5A86FCB7A1689EC40F8E5`。
- 自审核对了两端 v1 字段、所有回执构造、连接和订阅失效顺序。房间资格、Windows 会话及其测试迁移至 `interaction` 命名，原弹幕专用入口仅负责正文。未保留旧的单类分派或兼容别名。目录索引、文档链接、`git diff --check` 与 OpenSpec 严格校验通过。

**范围与限制**　只验证单机、固定身份、模拟媒体和受控故障。未做真实推拉流、RTC、生产压测、分布式计数或崩溃恢复。进程退出后不恢复点赞。窗口漏掉最后一批时，在下一批或重新进房前总数可能暂时落后。两端须成对升级。

## 开发者验收

**2026-12-20 · Accepted**　开发者已验证并验收 M2.3b 本机直播点赞。23 项任务完成，7 项要求覆盖 AC-01 至 AC-25。验收范围包括观看授权、去重与限流、三端合批与总数校正、关播贡献核对、慢连接和存储故障隔离。媒体使用模拟适配器，未验证真实音视频、分布式计数或重启恢复。

已将 7 项要求及 25 个场景同步至[直播点赞正式规格](../../../specs/live-likes/spec.md)。
