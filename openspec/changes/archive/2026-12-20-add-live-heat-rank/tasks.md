# Tasks

**M2.4b · Accepted 已验收。** 已完成[提案](proposal.md)、[验收场景](specs/live-heat-rank/spec.md)与[关键设计](design.md)约定的本机验证。每项行为先运行失败测试并核对原因，再最小实现、重构和回归。文件变化随所在任务维护各级 AGENTS.md。

## 1. 首次受理与分钟边界

- [x] 1.1 AC-01、AC-02、AC-19 核对工作区、受影响目录规则和测试依赖。复跑 [M2.4a 计分](../../../../server/internal/interaction/rank_test.go)、个人榜、协议和客户端基线。记录隔离测试实例与已有失败。
- [x] 1.2 AC-03、AC-04 先用固定时钟写整分钟前 1 毫秒、整分钟、跨窗口合批和 60 秒重放测试。实现受理时间归窗，断言两窗分别增加 3 和 1，个人榜仍累计 4。同步架构说明。
- [x] 1.3 AC-01、AC-02 在[互动入口](../../../../server/internal/interaction/hub.go)旁先注入收集器核对有效观众、主播、无权、冲突、限频、队列忙及重试。统一首次受理取分并迁移调用点，复验少收件人、漏回执不影响得分。

## 2. 热度存储与直播状态

- [x] 2.1 AC-05、AC-08 测试同前缀、同一分钟和同名 L1 的两个后台。引入运行标识和窗口绑定，检查旧键保留且新榜为空。按 [Redis 配置](../../../../server/internal/redisconfig/config.go)隔离连接池，复验原两池预算和脱敏。
- [x] 2.2 AC-05、AC-13 先在独立 Redis 检查初始化、合法空榜、缺失状态、部分写入和到期后旧批。实现窗口元数据和绝对过期，缩短测试期限验证两键同时回收，另断言默认保留 120 秒。更新存储文档。
- [x] 2.3 AC-06、AC-13 先构造三场固定数据，另加房间 2 与 10 的同分反例。实现一次一致读取，断言正分排序、筛选后截断、补位和并发换位不混合。标注测试数据来源。
- [x] 2.4 AC-07、AC-08、AC-13 先卡住读取和旧场尾批，交错关播、快速重开、切窗、旧回执及重复登录。将[业务直播状态](../../../../server/internal/room/interaction.go)接入候选筛选，复验旧绑定无法重上榜，等待网络时不持房间锁。

## 3. 双榜写入与故障核对

- [x] 3.1 AC-03、AC-16、AC-18 用受控时钟先测 200 毫秒、32 笔、切窗及结束尾批。实现独立聚合与有界交付，断言跨窗拆批、旧场收尾不阻塞本窗，复验个人榜原节奏。
- [x] 3.2 AC-16 在真实 Redis 上故意丢弃首次写入后的确认，交替故障目标。实现按窗口与场次单独去重，重复同批、并发重放和迟到旧批后读取热度 4、个人分 3 和 1，核对健康目标调用次数。
- [x] 3.3 AC-16、AC-17、AC-18 先分别卡住两个目标，打满一侧队列。提取共用的限量重试逻辑，迁移原调用方并清除重复实现。核对最长预算、成功后不重发、队列丢弃及停机后残余，复跑原竞态用例。
- [x] 3.4 AC-17、AC-18 先检查短断、长断、永久丢确认及读回失败时的日志。分别记录应得、读回、差额、未确认与丢弃，断言未知值不冒充零分。补充 README 故障核对步骤。

## 4. 信令与网关查询

- [x] 4.1 AC-09、AC-10、AC-14、AC-15 先在 [Go 契约](../../../../server/internal/signaling/contract_test.go)和 [C++ 契约](../../../../client/tests/signaling_test.cpp)固定分支与字段类型。更新 v1、两端生成物和协议清单，二次生成核对一致，复跑原信令互通。
- [x] 4.2 AC-09、AC-10、AC-14 先测试未登录、错会话、无房间、离房、上下界、方向、分片、未知扩展和 65536 字节边界。实现独立路由和登录检查，验证非法请求零读取、仅请求者收到回复。
- [x] 4.3 AC-11、AC-12、AC-13 先阻塞读榜再并发心跳、查房、个人榜、聊天、关播和重复查榜。实现独立等待、1 秒预算与断开取消，断言错误码、任务释放及连接复用。更新网关职责索引。

## 5. Windows 与真实进程演示

- [x] 5.1 AC-13、AC-14、AC-15 先用合法多行和非法快照覆盖错窗、错序、重复行、非法分数和身份错配。分层实现解码与关联，断言错误时整份拒绝，不部分展示。
- [x] 5.2 AC-09、AC-10、AC-11、AC-12 先检查真实指令生成、非法参数零发包、独立等待、过期和迟到回包。接入 [Windows 控制台](../../../../client/src/console.cpp)，用保活对端验证满 5 秒只提示一次，补充命令帮助与示例。
- [x] 5.3 AC-01、AC-06、AC-07、AC-08、AC-18、AC-19 扩展[进程演示](../../../../server/rank_session_test.go)，实测登录后直接查榜、双榜同读、自然切窗、关播重开和同分钟重启。记录正常受理到可见的耗时，分开列出真实单房间和多场夹具结果。
- [x] 5.4 AC-16、AC-17、AC-18、AC-19 用隔离代理分别中断和恢复读写，对照手算结果复验两榜独立、资料降级、关播和 5 秒内停机。记录失败实验与重跑结果，检查日志及测试前缀清理，更新组合命令。

## 6. 集成回归与自审

- [x] 6.1 AC-01 至 AC-19 在根目录执行 `go build ./...`、`go test -count=1 ./...`、`go vet ./...`、`cmake --build client/build` 和 `ctest --test-dir client/build --no-tests=error --output-on-failure`，对受影响 Go 包重复竞态、跨窗与故障测试。
- [x] 6.2 AC-01 至 AC-19 按 [README](../../../../README.md#房间缓存测试环境) 重建两端和互通工具。运行 interop、dbtest、cachetest、sessiontest 与组合测试，核对个人榜、查房、会话、麦位、授权和互动回归。报告失败、跳过及未验证项。
- [x] 6.3 AC-01 至 AC-19 核对两端协议与调用方、旧路径、脱敏、目录索引和文档链接。运行 `git diff --check` 及 OpenSpec 全量严格校验，按验收编号整理证据并保留本地改动。

## 开发者确认

**2026-12-20**　开发者确认 M2.4b 的场次热度榜、AC-01 至 AC-19 及关键设计。先完成热度榜，再继续 M2.5 并联验双榜。

## 验证记录

原始日志位于本地忽略目录 `test-results/_hot-20261220/`。下列编号对应实施任务及其验收场景。

- **1.1**　核对工作区和目录规则。此前已完成 M2.5 的 10 项独立工作，保留这些改动。隔离 PostgreSQL 17.12、Redis 7.0.15 分别使用回环 55347 和 56192。`go test -count=1 -tags 'cachetest,interop' ./server/internal/interaction ./server/internal/ranking ./server/internal/signaling`、`ctest --test-dir client/build -R 'Rank|Signaling' --output-on-failure` 的 19 项通过，无已知基线失败。见 `heatBase.log`。
- **1.2**　`TestHeatWindowAC03AC04` 初测缺少分钟得分。`go test -count=3 ./server/internal/interaction ./server/internal/ranking` 通过，含分钟两侧 3、1 分和跨窗 60 秒重放。见 `red_heat1.log` 和 `green_heat1.log`。
- **1.3**　`TestRankAdmissionAC01AC02AC03AC04AC07` 初测缺观众热度。统一计分入口后复验主播、重放、冲突、授权及 `TestLikeBusyAC20AC23` 的入口拒绝与重试，两榜结果一致。命令与日志同 1.2。
- **2.1**　热度池最初缺少实现。接入 `OpenHeat` 后在独立 Redis 验证同前缀同分钟的不同运行标识、旧键保留、连接池独立和预算。`go test -count=2 -tags cachetest ./server/internal/ranking ./server/internal/redisconfig` 通过。见 `red_heat2.log`、`green_heat2.log`。
- **2.2**　`TestHeatStorageAC05AC08AC13` 初测合法空窗不可用。实现原子操作后同时验证双键绝对过期、无法续期或重建、残缺与写入中状态拒读。见 `red_heat2b.log` 和 `green_heat2.log`，命令同 2.1。
- **2.3**　`TestHeatOrderAC06AC13AC16` 初测无法写入固定数据。复验 1002、1010、1001 排序，房间 2 先于 10，排除高分已结束场次、零分过滤、补位及并发版本完整性。仅测试夹具生成多场。日志与命令同 2.2。
- **2.4**　`TestHeatChangeAC07AC08AC13` 初测缺候选读取接口。卡住热度读取后交错结束、重开与切窗，断言换窗重读，旧场失效。`go test -count=3 -timeout 15s ./server/internal/ranking ./server/internal/interaction ./server/internal/gateway -run 'HeatChange|Rank'` 通过。见 `red_heat24.log` 和 `green_heat24.log`。
- **3.1**　`TestHeatBatchAC03AC16AC18` 初测满 200 毫秒未收到热度。受控时钟复验 199、200 毫秒、32 笔、切窗及结束尾批。`go test -count=1 -tags cachetest -timeout 20s ./server/internal/ranking` 通过。见 `red_heat3.log`、`green_heat3.log`。
- **3.2**　`TestHeatLostAC16AC17` 初测热度写入次数为零。交替丢确认并读取真实 Redis，热度 4，个人榜 3、1。重复及并发重放见 `TestHeatOrderAC06AC13AC16`。日志和命令同 3.1。
- **3.3**　`TestHeatIndependentAC16AC17` 初测另一侧未交付，`TestHeatRetryAC17AC18` 初测无重试。迁移共用重试函数。首轮竞态受本机无效 Clang 路径影响，进程内设 `CC=gcc`、`CXX=g++` 后 `go test -race -tags cachetest -count=1 ./server/internal/ranking` 通过，含两侧分别满载。见 `heatRace3b.log`。
- **3.4**　同 3.3 复验长断 5 次退出、真实存储已写但 5 次确认丢失、读回未知、队列超额及差额。核对 `heat_summary` 与 `rank_summary`，补充 README。
- **4.1**　Go `TestSignalingContract` 与 C++ `Signaling.PayloadContract` 初测缺少 82、83 分支。二次生成 Go 文件哈希一致，重建 C++、15 项 Signaling 与 `go test -count=1 -tags interop ./server/internal/signaling` 通过。见 `red_heat41.log`、`green_heat41.log`。
- **4.2**　`TestHeatAccessAC09AC10AC14` 初测合法请求收到 EOF。路由接入后，`go test -count=5 -timeout 15s ./server/internal/gateway -run 'TestHeat|TestRank'` 通过，覆盖登录、房号、K、帧及分片上限。见 `red_heat42.log`、`green_heat42.log`。
- **4.3**　`TestHeatControlAC11AC12AC13` 初测对端未获响应。接入独立在途状态及 1 秒截止后复验同时查房、查个人榜、弹幕、关播、离房、心跳和断开取消。命令与证据同 4.2。
- **5.1**　`Heat.SnapshotAC13AC14AC15` 初测合法热度快照无法解码。实现整包校验和关联后 `ctest --test-dir client/build -R 'Heat|Rank' --output-on-failure` 7 项通过，覆盖 14 种非法快照、错误 K、错会话、未知错误及超时。见 `red_heat51.log`、`green_heat51.log`。
- **5.2**　`red_heat52.log` 显示缺少热度命令、超时和结果。Windows 受控对端验证 `hot`、`hot 50`、错误输入无发包、保持心跳、超时仅一次、迟到成功与错误忽略。`go test -count=1 -tags 'sessiontest,cachetest' -timeout 150s -v ./server -run 'TestHeatWindows|TestHeatLateReply|TestRankOutage|TestRankWindows'` 4 组通过，见 `heatWin.log`。
- **5.3**　同 5.2。真实房间 1001 中登录后直接查、两榜核账、同前缀同分钟重启、自然切窗、关播下榜和 L2 重开均通过。正常热度样本从命令发出至可见约 308–416 毫秒。多场仅使用受控对端与存储夹具。
- **5.4**　`TestRankOutageAC20AC21AC22` 经回环代理停用、恢复 Redis。短断重试，长断后两榜均应得 5、实际 2、差 3，查房与关播通过。`TestHeatTargetIsolationAC17` 分别破坏隔离前缀下的单榜数据，另一榜可读。`TestHeatOverlappingWindowsAC03AC05` 发现迟到旧窗会替换当前窗口的初始化记忆，改用到期清理的窗口表。`go test -race -tags cachetest -count=1 ./server/internal/ranking` 通过，见 `heatWin.log`、`red_heatframe.log`、`green_heatframe.log`。
- **6.1**　`go build ./...`、`go vet ./...`、`go test -count=1 ./...` 和互动、房间、网关、排名、Redis 配置五包 `-race -count=2` 通过。`cmake --build client/build -j 6` 和 `ctest --test-dir client/build --no-tests=error --output-on-failure` 83 项通过。见 `heatGo.log` 与 `heatSuite.log`。
- **6.2**　按 README 重建两个可执行文件和互通工具，`go test -count=1 -tags interop -v ./server/internal/signaling`、`go test -count=1 -tags 'dbtest,cachetest' -timeout 120s ./server/...`、`go test -count=1 -tags 'sessiontest,cachetest' -timeout 350s -v ./server` 通过。进程测试分两组，5.2 的四项单跑，其余使用同名 `-skip` 排除已跑项。无遗漏，见 `heatWin.log`、`heatGo.log`、`heatSuite.log`。
- **6.3**　`git diff --check`、`gofmt -l server`、目录索引、114 个文档链接、19 个验收场景映射与 OpenSpec 全量严格校验 13 项通过。核对所有 `ranking.New` 调用、协议生成和两端关联。测试日志位于本机忽略目录。

## 开发者验收

**2026-12-20 · Accepted**　开发者已验收 M2.4b 场次热度榜。21 项任务完成，6 项要求覆盖 AC-01 至 AC-19。验收范围包括自然分钟计分、前 K 场查询、跨窗与重启隔离、双榜重试与存储故障核对。本轮使用本机回环与模拟媒体，不涉及生产容量或真实媒体联调。

已将 6 项要求和 19 个场景同步至[场次热度榜正式规格](../../../specs/live-heat-rank/spec.md)。
