# Tasks

**M2.4a · Accepted 已验收。** [业务规则](proposal.md)与[验收场景](specs/live-interaction-rank/spec.md)、[设计](design.md)及以下计划已于 2026-12-20 一起确认。每个新增行为先运行最小失败测试并记录原因，再实现、复跑，重构后回归相关场景。新建或调整文件时同步维护所在目录索引。

## 1. 场次与存储边界

- [x] 1.1 AC-11、AC-12、AC-23 核对工作区和适用规则。先复跑现有场次、互动、两端契约和查房测试，记录基线与可用的隔离环境。用两个后台及同一测试前缀复现首场都叫 L1 的条件。
- [x] 1.2 AC-11、AC-12 先测重名场次共用键时的错误继承，再建立内部场次绑定。验证重复开播、观众重连不换绑定，重开与重启必换。保留旧键复验，核对对外场次号及已有操作回放不变。更新架构中的场次隔离说明。
- [x] 1.3 AC-06、AC-20、AC-22 先测配置缺失、无效、命名空间隔离和连接释放。抽取共用 Redis 配置校验，迁移现有调用点，移除重复解析。验证缓存与榜单的键和访问预算独立、无 Redis 时仍能启动，更新 README 环境说明。

## 2. 只对有效事件计分

- [x] 2.1 AC-01、AC-02、AC-03 在[互动测试](../../../../server/internal/interaction/likes_test.go)旁先用固定事件号和可控时钟核对分值、重复、跨类型同号、60 秒到期、冲突、限流、队列满与主播发言。接通首次受理取分，手算 B 和 C 各 5 分并回归原回执。
- [x] 2.2 AC-04、AC-07、AC-11 用[房间测试](../../../../server/internal/room/likes_test.go)控制观看换发、上下麦、成员离开和关播顺序。验证已受理分不随订阅消失，旧尾批携带原绑定，未获准者只能查榜。补充角色及可见性文档。
- [x] 2.3 AC-04、AC-19、AC-21 先测计分首笔计时、满批、关闭尾批、队列填满与冷却恢复。实现独立聚合与有界交接。用固定时间验证 200 毫秒、32 笔和 128 个位置的建议边界，复跑弹幕与点赞原有合批测试。

## 3. Redis 写入、查询和回收

- [x] 3.1 AC-05、AC-06、AC-10 使用[隔离 Redis](../../../../server/internal/testdb/redis.go)先验证空榜、同分逆序风险、榜内及榜外本人。实现排序和一致快照。并发读取跨越一次双人换位时只出现两种合法结果，记录测试命令。
- [x] 3.2 AC-09、AC-11 先复现普通累加在确认丢失时多算，再按目标、场次和批号实现原子生效。用真实 Redis 写成功后故意丢确认，验证相同批次重试、并发重放、跳号和旧批迟到。核对分数、版本与时间均不重复推进。
- [x] 3.3 AC-09、AC-18、AC-20 注入错误键类型、缺失元数据、写入中断标记、非法成员和超出精确整数范围的分值。验证整批拒绝、读回不可用、无部分展示，合法空榜仍可查询。
- [x] 3.4 AC-11、AC-12、AC-13 先用可控时间验证长直播续期、关播固定到期、孤儿回收和迟到任务。用隔离 Redis 缩短测试时限核对实际过期，另断言生产默认值。验证旧尾批不延长保留期，更新键生命周期说明。
- [x] 3.5 AC-19、AC-20、AC-21、AC-22 用故障注入端验证重试次数、退避和总预算。复验短断补写、长断停止、容量释放、旧场重试不阻塞新场和停机。按单独手算的序列比对应得、读回、丢弃、未确认及少计，补充核对方法。

## 4. 业务协议与查询权限

- [x] 4.1 AC-08、AC-17、AC-18 先在[Go 契约](../../../../server/internal/signaling/contract_test.go)和[C++ 契约](../../../../client/tests/signaling_test.cpp)核对分支、字段与类型。更新[协议源](../../../../shared/protobuf/client/v1/signaling.proto)与架构协议表，生成两端类型。再次生成验证一致，复验原编号与离线互通。
- [x] 4.2 AC-07、AC-08、AC-17 先测试方向、版本、字段缺失、合法分片、未知扩展、消息长度与 K 边界。实现身份、房间、本次成员和场次检查。用存储调用计数证明确认拒绝时没有越权读取，错误不影响其他连接。
- [x] 4.3 AC-14、AC-15、AC-16、AC-20 参考[阻塞查房测试](../../../../server/internal/gateway/query_test.go)，先阻塞查榜，再实现独立等待、时限和取消。复验重复查询、心跳、查房、互动、关播、离房重进、订阅失效、断开释放及控制消息优先。
- [x] 4.4 AC-17、AC-18 先在 C++ 构造错请求、错会话、错进房版本、榜内外矛盾、顺序异常和坏分数。按结构和关联分层验证，整份拒绝非法结果。回归弹幕、点赞、观看、麦位和资料响应。

## 5. Windows 三端与故障演示

- [x] 5.1 AC-05、AC-06、AC-08、AC-19 测试 `rank`、合法及错误参数、无房间与未开播。解析实际请求并断言错误输入零发包。接入命令帮助和榜首、本人、未上榜及时间显示，补充 README 示例。
- [x] 5.2 AC-14、AC-15、AC-16、AC-17 在[会话测试](../../../../client/tests/session_test.cpp)中交错查榜、查房、互动和心跳。核对满 5 秒清理、迟到与未发出请求的区别，离房关播后不展示旧榜。确认不会自动重发。
- [x] 5.3 AC-01、AC-04、AC-05、AC-19、AC-23 从[三端点赞演示](../../../../server/likes_session_test.go)扩展真实进程场景，按顺序演示平分、反超、重进、换场。记录每次受理到可读的耗时并检查 1 秒目标，再验不配置 C 的双端模式。
- [x] 5.4 AC-11、AC-12、AC-13、AC-23 真实进程保留同一 Redis 数据和命名空间重启后台，断言重名 L1 空榜、新增 1 分且旧榜不变。独立演练正常关播、快速重开与迟到写入，记录隔离证据。
- [x] 5.5 AC-20、AC-21、AC-22 参考[存储故障演练](../../../../server/cache_session_test.go)，分别注入中断和恢复，验证可用性提示、5 秒停机、查房降级和日志脱敏。更新组合测试命令，确认环境清理只涉及本次实例与前缀。

## 6. 集成回归与自审

- [x] 6.1 AC-01 至 AC-23 在根目录运行 `go build ./...`、`go test -count=1 ./...`、`go vet ./...`、`cmake --build client/build` 和 `ctest --test-dir client/build --no-tests=error --output-on-failure`。在受影响 Go 包运行竞态检测，重复并发、临界时刻和故障恢复测试，记录失败及跳过。
- [x] 6.2 AC-09、AC-12、AC-19、AC-22、AC-23 按 README 重建后台、客户端与互通程序，运行 `interop`、`sessiontest`、`dbtest`、`cachetest` 和组合测试。逐项报告真实进程、模拟时钟与故障注入结果，核对计分误差和延迟。
- [x] 6.3 AC-01 至 AC-23 自审接口调用、旧路径残留、生成物、配置脱敏和各级索引。运行 `git diff --check` 及 OpenSpec 严格校验。按编号汇总红灯原因、通过证据、风险与未验证项。

## 验证记录

**2026-12-20 · Verified 技术验证通过。** 基于本地 `main` 的 `1a7894f`。使用 Windows、单个 Go 后台、真实 C++ 控制台进程、回环 WebSocket、独立 PostgreSQL 17.12 和 Redis 7.0.15。媒体和 RTC 仍使用模拟适配器。开发前基线为 Go 125 项、CTest 75 项、离线互通 8 项、选跑进程场景 4 项，均通过。

### 先失败再通过

| 对应场景 | 首次失败或反例 | 修复后核对 |
| --- | --- | --- |
| AC-01 至 AC-04、AC-07、AC-11、AC-12 | 同一房间两个后台的首场都叫 L1。最初没有场次绑定、计分入口或查榜资格接口，测试无法编译 | 每次进入 LIVE 独立绑定，在首次受理处取分。相同前缀保留两份 L1，旧分没有进入新场 |
| AC-05、AC-06、AC-09、AC-10、AC-13、AC-20、AC-21 | 初始缺少独立 Redis 客户端和写分接口。对照组把 5 分直接累加两次得到 10。恢复测试最初只尝试 1 次，丢确认后读回失败 | 使用原子脚本、固定批号和限量重试。验证排名、并发一致性、续期、封存和写入后丢确认 |
| AC-07、AC-08、AC-14 至 AC-18 | Go 无新增协议类型，C++ 只有 33 个载荷分支，期望 35 个。合法分片被关闭，C++ 拒绝合法快照，会话层缺少查榜命令 | 新分支 80、81 和生成物配套，分离信令结构、身份关联与业务权限，复验错误与超时 |
| AC-05、AC-08、AC-19、AC-23 | 原窗口输入 `rank` 只显示帮助。首次接入后多输出了请求号，导致本人行不符合约定 | 修正输出后原断言通过，受控对端核对错误参数零发包 |
| AC-20 至 AC-22 | 故障演练首次未开启模拟 RTC，随后发现关播先收到麦位结束通知。另用受控时钟复现停机时两批共 64 分只留下第一批 32 分的记录 | 演练显式启用模拟 RTC，按已有顺序核对关麦和关播。停机从已受理、队列丢弃和已确认分核对所有未确认分，存储不可读时差额未知。相关 4 项竞态用例重复 12 轮通过 |

### 验收场景与证据

按计分、存储、信令和真实进程阅读。测试名可按表中前缀定位。

| 编号 | 测试与核对结果 |
| --- | --- |
| AC-01、AC-05 | [TestRankWindows](../../../../server/rank_session_test.go) 中 C 先得 5 分。B 发一条弹幕、点赞两次，三端只见一条弹幕、共 7 赞。B、C 各 5 分，C 查前 1 名得到 `1 B 5` 和 `SELF 2 C 5`。A 未上榜，B 本人行与榜首相同。C 再赞一次，以 6 分反超 B 的 5 分 |
| AC-02、AC-03 | [TestRankAdmission](../../../../server/internal/interaction/rank_test.go)、[TestLikeReplay、TestLikeBusy、TestLikeWindow](../../../../server/internal/interaction/likes_test.go) 核对主播、授权、冲突、限流、拒绝后重试和并发重放。B 同号弹幕和点赞、C 同号点赞共 5 分，重复无增量。满 60 秒后同号再受理可加 1 分 |
| AC-04 | [TestRankMembership](../../../../server/internal/room/likes_test.go) 中 B 点赞后离房仍有 1 分，同场重进、换发、获批上麦并发弹幕后共 4 分。旧进房版本失效。另由三端演示验证 C 重进保留 6 分，原慢端测试复验漏批隔离 |
| AC-06、AC-07、AC-08 | [TestRankAccess、TestRankControl](../../../../server/internal/gateway/rank_test.go)、TestRankAdmission 和 [RankInput](../../../../client/tests/interaction_test.cpp) 核对认证、房号、首次进房版本、观看等待、非直播、空榜及本人无分。K 默认为 10，1 与 50 合法，线上越界报 `INVALID_RANK_LIMIT`。未入房和未直播时本地拒绝 |
| AC-09、AC-10 | [TestRankReplay、TestRankRedis、TestRankLostConfirmation](../../../../server/internal/ranking/redis_test.go) 在真实 Redis 丢弃写入确认，并发重放和跨批迟到。B 4 分、C 1 分后再给 C 2 分，最终 B 4、C 3。双人换位时，只读到同一版本和时间的完整前后快照 |
| AC-11、AC-12 | [TestRankBatch、TestRankBlockedShutdown](../../../../server/internal/ranking/board_test.go) 和 TestRankExpiry 验证尾批、旧批重放与跨场隔离。三端立即重开 L2 先为空榜，B 首赞 1 分。[TestRankRestart](../../../../server/rank_session_test.go) 只配置 A、B，保留同一库、前缀和旧键，两次 L1 分别读回 B 5 分、1 分，第二次启动先看到空榜 |
| AC-13 | TestRankRecovery 用受控时钟跨过 25 小时，检查每小时续期和关播加 24 小时。真实 Redis 初次封存剩余约 23 小时 59 分 59 秒。TestRankExpiry 把测试截止点缩短至 500 毫秒，过期后分数和元数据均消失，重放不能重建。没有实际等待整天 |
| AC-14、AC-15、AC-16 | TestRankControl、TestRankCancel 和 [RankConcurrentTimeout、RankInvalidation](../../../../client/tests/interaction_test.cpp) 验证阻塞期间查房、聊天、心跳、关播、离房重进及断开取消。后端 1 秒截止，客户端 4999 毫秒仍等待，满 5 秒只超时一次。TestRankLateReply 用受控对端保活并扣住首条回复，真实 Windows 第二次请求只显示统计时间 2000 的新榜，忽略旧榜 1000 |
| AC-17、AC-18 | TestRankFrames、[RankBoundary](../../../../client/tests/signaling_test.cpp) 和 RankCorrelation 覆盖未知扩展、分片、65536 字节边界、方向和损坏消息。拒绝未来请求号、错会话、错房间、错场次、错进房版本、重复用户、断号、无效分值、同分逆序、本人矛盾、缺时间和未知错误 |
| AC-19 | 最后一轮双端 6 笔从发送前到读回分别为 306、312、310、323、323、308 毫秒。三端 10 笔依次为 307、325、311、309、310、375、325、310、309、307 毫秒。16 笔均在 1 秒内，最长 375 毫秒。计时包含控制台与批次推送，后台另记 `elapsed_ms`。空闲重读不改变版本和截止时间 |
| AC-20、AC-21 | TestRankDisabled、[TestInteractionStorageFailure](../../../../server/cache_session_test.go)、TestRankRedisBadState 和 TestRankOutage 覆盖无配置、拒绝连接、坏键和运行中断开。故障时查榜提示不可用，房间资料仍按原规则降级。短断的首赞补写一次，长断的弹幕仍送达，恢复后的新赞计入。关播时应得 5、实得 2、少计 3、队列丢弃 0、未确认 3。另用 TestRankFull 填满 128 个等待位置，下一笔 3 分计入丢弃 |
| AC-22 | TestRankShutdownSummary、TestRankCancel、TestRankOutage 检查退出期限、连接与成员归零、未确认分和存储内容。后台退出断言上限 5 秒。测试未发现凭据、连接串、模拟接入值或弹幕原文进入诊断 |
| AC-23 | 双端、三端、重启和断线恢复各自运行。原离线互通、会话与心跳、房间资料、缓存、模拟开关播、授权、麦位、弹幕、点赞回归通过 |

### 运行命令与结果

在仓库根目录按 [README](../../../../README.md#房间缓存测试环境) 配置隔离环境与可执行文件路径。Go 按顶层用例统计，各组有重叠，不累加。下表最终结果均为零失败、零跳过。

| 命令 | 结果 |
| --- | --- |
| `go build ./...`、`go build -o ./out/livemesh.exe ./server` | 通过。按 README 重生成 Go 类型，前后 SHA-256 相同 |
| `cmake --build client/build --target signaling_interop -j 6`、`cmake --build client/build -j 6`、`ctest --test-dir client/build --no-tests=error --output-on-failure` | 互通程序与 Windows 客户端重建成功，80/80 通过 |
| `go test -count=1 -v ./...` | 138 项 |
| `go vet ./...`、`go vet -tags 'dbtest,cachetest,interop,sessiontest' ./...`、`go mod verify` | 初次发现测试取消函数未覆盖提前退出，补充清理后全部通过 |
| `go test -race -count=1 -v` 加下列五包 | 114 项 |
| `go test -race -tags cachetest -count=4 -v -run 'Rank\|IndependentPools'` 加同一组包 | 4 轮共 72 项，含真实 Redis |
| `go test -tags interop -count=1 -v -run '^TestInterop' ./server/internal/signaling` | 8 项离线互通 |
| `go test -count=1 -tags sessiontest -timeout 180s -v ./server` | 31 项，约 124 秒 |
| `go test -tags dbtest -v -count=1 ./server/...`、`go test -tags cachetest -v -count=1 ./server/...` | 各 153、154 项 |
| `go test -tags 'dbtest,cachetest' -v -count=1 -run TestCommandCache ./server` | 1 项 |
| [会话与缓存组合命令](../../../../README.md#房间缓存测试环境)，含 `TestRank` | 9 项，约 35 秒 |

竞态检测的五个包依次为 `./server/internal/interaction`、`./server/internal/room`、`./server/internal/gateway`、`./server/internal/ranking`、`./server/internal/redisconfig`。原始日志在本机忽略目录 `test-results/_rank-20261220/`，主要查看 `combo.log`、`finalbuild.log`、`finalsession.log`、`finalrepeat2.log` 和 `shutdownfixed.log`。测试按随机前缀和专用 schema 清理。两个测试实例已停止，55347 和 56192 均已关闭。

### 自审与限制

- `git diff --check`、Go 格式、目录索引及文档路径检查通过。OpenSpec 全量严格校验通过 11 项。5.2 复用 [interaction_test.cpp](../../../../client/tests/interaction_test.cpp) 已有的进房和互动夹具验证 Session，另由 TestRankLateReply 复验真实客户端。
- 对照 [Protobuf 定义](../../../../shared/protobuf/client/v1/signaling.proto)、两端契约与生成物检查新增编号。调用点统一迁移，查房与榜单共用配置校验，使用独立客户端和预算。保留原业务命令，不增加旧协议兼容入口。
- 仅覆盖单后台、一个预置房间、主播 A、观众 B 和可选观众 C。长期 Redis 中断可能少计，关播时无法设置新期限的键依靠原孤儿期限回收。未实现跨进程补录、热度榜、生产容量验证或真实媒体联调。
- [三窗口复核步骤](../../../../README.md#本场互动榜)包括同分、本人位于榜外、反超与离房重进。

## 开发者验收

**2026-12-20 · Accepted**　开发者已验收 M2.4a 本场互动榜。23 项任务完成，5 项要求覆盖 AC-01 至 AC-23。范围包括观众计分、前 K 名与本人查询、按场隔离、批次重试、故障差额核对及 Windows 双端和三端演示。仅验证模拟媒体。场次热度榜留给 M2.4b。

已将 5 项要求和 23 个场景同步至[本场互动榜正式规格](../../../specs/live-interaction-rank/spec.md)。
