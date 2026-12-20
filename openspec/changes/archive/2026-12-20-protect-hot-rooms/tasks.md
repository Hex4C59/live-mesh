# Tasks

**M2.5 · Accepted 已验收。** 本清单依据[提案](proposal.md)、[验收场景](specs/hot-room-protection/spec.md)和[关键设计](design.md)。已在 M2.4b 技术验证完成后联验两榜。以下每项新行为先写测试并记录预期失败，再做最小实现、重构与回归。随文件变化维护所在目录的 AGENTS.md。

## 1. 接入限速与错误契约

- [x] 1.1 AC-01、AC-13、AC-16、AC-22 核对工作区、目录约束及 M2.4b 最终契约。复跑网关、进退房、双榜、两端协议基线，记录隔离实例和已有失败。先消除与已确认契约的差异。
- [x] 1.2 AC-01、AC-02 在[网关](../../../../server/internal/gateway/server.go)先测第 21 次升级、第 9 个待认证连接、999 和 1000 毫秒边界以及失败清理竞争。实现两个预算，断言 HTTP 429、重试头和归还次数，复验 Origin、错误路径与停机。
- [x] 1.3 AC-03、AC-19 先用原始信封测可选间隔缺失、零、1、1000、1001 和错误码错配。扩展 [Error](../../../../shared/protobuf/client/v1/signaling.proto)，重生成两端类型，迁移编码与校验。两端互读并复验原忙错误。
- [x] 1.4 AC-03、AC-04 在房间协程先测身份与房间同时争用、重复进房、重登、非法请求与恢复窗口。接入新成员限额，断言拒绝不改名单、版本、角色或授权，复跑[已有隔离用例](../../../../server/internal/gateway/isolation_test.go)。更新接入和错误说明。

## 2. 连接预算与分轮投递

- [x] 2.1 AC-05、AC-06 扩展[弹幕](../../../../server/internal/gateway/chat_test.go)和[点赞](../../../../server/internal/gateway/likes_test.go)的受控写入测试。覆盖两个待发位置、编码字节边界和 499、500 毫秒。实现逐连接计费与新批拒绝，断言有效旧批次序、控制优先和累计校正。
- [x] 2.2 AC-07、AC-22 先测写阻塞 1999 毫秒、写超时、控制第 17 条入队与互动独立满载。区分断开原因，复验麦位只释放一次、观看恢复 10 秒及 A、B 仍能操作。
- [x] 2.3 AC-08 在[合批测试](../../../../server/internal/interaction/batch_test.go)固定收件顺序，先验证首轮两人、续发一人和轮间取消。替换整批遍历投递，复验持续负载下各流有序、无重复、旧订阅失效及退出可中止。
- [x] 2.4 AC-05、AC-06、AC-08、AC-21 用固定事件和收件人数先校验队列峰值、合并量、按原因丢弃及清理后的余额。实现有界统计，核对事件与批次数的换算，更新[热点房间说明](../../../../ARCHITECTURE.md#热点房间)。

## 3. 公共入口压力与互动准入

- [x] 3.1 AC-09、AC-10 在[互动模块](../../../../server/internal/interaction/hub.go)先分开测条数与最老等待。统一入队、出队和时间记录，核对容量各 32、满时即时拒绝、空队列归零及跨场隔离，移除重复计数路径。
- [x] 3.2 AC-09、AC-10、AC-11 用可控时钟先测单点尖峰、持续高水位、仅点赞堵塞和恢复中断。实现 50 毫秒观察与逐级转移，核对 300、600、900 毫秒和连续低水位 1、2、3 秒，另证单端、存储与普通命令不触发。
- [x] 3.3 AC-12、AC-15 先测资格、内容、重放、冲突、原有限频与忙错误的优先顺序。接入档位检查，核对拒绝后同号首次成功、额度与总赞。复验离房重进、关播后迟到任务与新场清零，记录判定顺序。
- [x] 3.4 AC-13、AC-14 先测两榜首查、变更 K、并发在途、重登、未入房查询、跨档冷却和边界时间。实现独立读限速，按实际 Redis 调用次数核验拒绝零读取，复验权限、超时、取消和解除后首查。更新查询说明。
- [x] 3.5 AC-15、AC-16 先在隔离 Redis 固定窗口验证双榜差额。让 B 重放、被拒再重试，C 漏批和被拒。核对 B 为 8 分、本场热度为 8、累计 2 赞、C 无贡献。复测切窗、部分写失败和恢复，保留逐笔核账表。

## 4. 两端信令与 Windows 提示

- [x] 4.1 AC-17、AC-18 先写 Go 与 C++ 同编号的推送契约样例。增加档位通知并重生成两端类型，迁移分发、方向与字段校验。互读有效分片和普通未知扩展，拒绝未知档位、损坏及超长消息，复验 65,536 字节边界。
- [x] 4.2 AC-12、AC-17、AC-18 先测入房与换档并发、通知积压、订阅失效与关播重开。接入服务端独立状态位置，验证首条通知晚于进房确认、慢端合并、控制队列容量不变、旧状态不覆盖新状态。
- [x] 4.3 AC-17、AC-18 先在 [Windows 会话](../../../../client/libs/session/src/session.cpp)注入同版、冲突、迟到、错会话和旧进房推送。实现状态显示与清除，断言真实变化逐次提示、恢复只提示一次、其他待答命令和心跳独立。更新控制台示例。
- [x] 4.4 AC-01、AC-19 用受控对端先测 WinHTTP 429、其他升级失败、带建议间隔的忙错误及错关联。[控制台](../../../../client/src/console.cpp)显示受限操作与手动重试建议，核对无自动重发和普通忙错误回归，补充错误指引。

## 5. 三阶段实测和证据

- [x] 5.1 AC-05、AC-07、AC-20、AC-21 在进程测试中建立真实回环 C 停读及仅测试环境的受控阻塞两组实验。核对 A、B 无漏批，C 满载时的新批拒绝和退出路径，分开记录实际触发和未触发的限制。
- [x] 5.2 AC-09、AC-11、AC-16、AC-20、AC-21 暂停并恢复公共消费，在真实 Windows 端观察档位和双榜。按正常、过载各档、恢复分别开独立场次，复验心跳、申请、审批、下麦和关播均小于 5 秒。列出样本数、中位数、最大值、错误、队列回落及恢复时间。
- [x] 5.3 AC-21、AC-22 先测有未认证连接、互动、在途查询和通知时停机。断言 5 秒内回收、无遗留计时器和测试数据泄露。用标记凭据及正文检查日志，更新复现命令、负载参数、阈值和证据说明。

## 6. 集成回归与自审

- [x] 6.1 AC-01 至 AC-22 在根目录执行 `go build ./...`、`go test -count=1 ./...`、`go vet ./...`、`cmake --build client/build` 和 `ctest --test-dir client/build --no-tests=error --output-on-failure`。重复执行受影响 Go 包的并发与竞态检查。
- [x] 6.2 AC-01 至 AC-22 按 [README](../../../../README.md#房间缓存测试环境)重建互通工具，运行 interop、dbtest、cachetest、sessiontest 及组合测试。核对会话、资料、模拟开播、观看、麦位、弹幕、点赞和两榜，分列失败、跳过及未验证项。
- [x] 6.3 AC-01 至 AC-22 检查两端调用迁移、废弃路径、正式构建无测试闸门、日志脱敏、目录索引和链接。执行 `git diff --check` 与 OpenSpec 全量严格校验，按编号汇总证据和残余风险。

## 开发者确认

**2026-12-20**　开发者确认 M2.5 的 6 项要求、AC-01 至 AC-22 和关键设计。沿用慢连接隔离规则，按查榜、点赞、弹幕的顺序保护控制操作。M2.4b 由独立提案管理，完成后联验双榜。

## 验证记录

原始日志位于本地忽略目录 `test-results/_hot-20261220/`。下列编号对应实施任务及其验收场景。

- **1.2**　`go test -count=1 ./server/internal/gateway -run '^TestHot'` 初测第 21 次实际进入升级并返回 426，第 9 条待认证连接成功升级。实现后两项重复 10 次通过。补测关闭与真实认证超时，`go test -count=1 ./server/internal/gateway ./server/internal/room` 通过。见 `red_1_2.log`、`green_1_2.log`、`green_1_2_all.log`。
- **1.3**　`TestSignalingContract` 初测发现 Error 字段数不符，`Signaling.HotRetryAC03AC19` 初测错误接纳零值、超范围和错码。按 README 重生成 Go 与 C++，`go test -count=1 ./server/internal/signaling`、CMake 构建、CTest 81 项及 `go test -count=1 -tags interop ./server/internal/signaling` 通过。见 `red_1_3.log` 与 `green_1_3.log`。
- **1.4**　`TestHotJoinAC03AC04` 和 `TestHotJoinHintAC03AC04` 初测分别错误放行重登与第 11 次进房。修复构建时的指针创建后，`go test -count=3 ./server/internal/room ./server/internal/gateway -run 'TestHotJoin|TestRoomIsolation|TestWatch|TestMic|TestJoinOrder'` 通过，覆盖最后一份房间额度并发竞争。见 `red_1_4.log` 与 `green_1_4b.log`。
- **2.1**　`TestChatBudgetAC05AC06` 与 `TestLikeBudgetAC05AC06` 初测仍接收超 1 字节或已等 500 毫秒的新批次，失效订阅占用新预算。`go test -count=5 ./server/internal/gateway -run 'BudgetAC05|LikeQueues|DeliveryAC|RoomIsolation'` 通过。见 `red_2_1.log`、`green_2_1.log`。
- **2.2**　`TestHotWriteBoundaryAC07` 复现写超时与普通传输失败无法区分，增加单独的 `write_timeout` 记录。`go test -count=5 ./server/internal/gateway ./server/internal/room -run 'HotWriteBoundary|RoomIsolation|WatchHeartbeat|WatchExpire|MicTransport|MicDisconnect|LiveSlowViewer|LikeQueues|DeliveryAC'` 通过，包含 1999 毫秒续发、2 秒截止、控制满、断线与到期。见 `red_2_2.log`、`green_2_2.log`。
- **2.3**　开始时修正测试夹具缺 A 造成的空指针，未将其当作红灯。`TestHotRoundAC08` 随后复现首轮向全部三人投递。改为单批续发并检查轮间重进和关播。`go test -count=10 ./server/internal/interaction ./server/internal/gateway -run 'HotRound|Flush|Audience|DeliveryAC|RoomIsolation'` 通过。见 `red_2_3b.log`、`green_2_3.log`。
- **2.4**　初测 `TestStopAC15`、两类 `DeliveryAC.../resume` 缺少队列峰值和丢弃归因。`go test -count=3 ./server/internal/gateway ./server/internal/interaction -run 'TestStopAC15|DeliveryAC|TestHotSourceTotals|TestHotWrite'` 通过，另核对同批两人接收时源合并量不变。见 `red_2_4.log`、`green_2_4.log`。
- **3.1**　`TestHotIngressIsolationAC09AC12` 初测关播后两类旧事件仍占入口。统一队列后 `go test -count=3 -timeout=20s ./server/internal/interaction ./server/internal/gateway -skip TestHotSlotRelease` 通过，含 32 笔容量、队首年龄、精确载荷字节与跨场回收。此处未重复耗时 5 秒的真实认证超时用例。见 `red_3_1.log`、`green_3_1.log`。
- **3.2**　`TestHotObserveAC09AC10` 初测入口已等 2 秒仍无档位记录。`go test -count=5 ./server/internal/interaction ./server/internal/gateway -run 'HotThreshold|HotObserve|DeliveryAC|RoomIsolation|Rank'` 通过。验证条数和年龄边界、仅赞积压、抖动、连续恢复及单次观察不跨档。见 `red_3_2.log`、`green_3_2.log`。
- **3.3**　`TestHotAdmissionAC12AC15`、`TestHotRetryAC15` 初测第 2 档仍接受点赞，第 3 档仍接受弹幕并计分。按校验、重放、限额、档位、入队、计分的顺序实现。`go test -count=5 ./server/internal/interaction ./server/internal/room ./server/internal/gateway -skip TestHotSlotRelease` 通过。见 `red_3_3.log`、`green_3_3.log`。
- **1.1**　M2.4b 已通过 21 项技术验证，核对 82、83 分支，热度按自然分钟与个人榜分开累计。回环 PostgreSQL 55347、Redis 56192，见 `baseline.log`、`heatBase.log` 及 M2.4b 的 `heatGo.log`、`heatSuite.log`、`heatWin.log`。Go、Windows、双榜及互通基线通过。
- **3.4**　`TestHotCooldownAC13AC14` 初测 999 毫秒时仍进入存储并报不可用。改为先查资格、K 和在途，再按身份与榜种放行。`go test -count=5 ./server/internal/interaction ./server/internal/gateway -run 'HotCooldown|RankControl|HeatControl|HotThreshold'` 通过。见 `red_3_4.log`、`green_3_4.log`。
- **3.5**　`go test -count=2 -tags cachetest -v ./server/internal/interaction ./server/internal/ranking -run 'HotBoth|HeatLost|HeatTargetIsolation|HeatWindow|HeatChange'` 通过。`TestHotBothAC16` 暂停合批让 C 漏收，B 的弹幕、赞、两次重放、主播发言、B 再发弹幕、B 忙拒绝、C 两次被拒、B 重试依次贡献 3、1、0、0、0、3、0、0、0、1。两次真实 Redis 核对均为 B 8 分、C 不上榜、热度 8 分、累计 2 赞。计时样本约 204 毫秒。见 `green_3_5.log`。
- **4.1**　`TestSignalingContract`、`Signaling.PayloadContract` 先报缺少 84 分支。重生成两次 Go 文件哈希一致，构建客户端后 16 个 Signaling 用例与互通通过。`HotStatusAC17AC18` 覆盖显式零值、缺失、非法档位及未知扩展。见 `red_4_1.log`、`green_4_1.log`。
- **4.2**　`TestHotCooldownAC13AC14` 先报缺第 1 档通知。`go test -count=3 ./server/internal/gateway ./server/internal/interaction -run 'HotCooldown|HotLatest|HotJoined|HotAdmission|HotObserve' -timeout 10s` 通过，复验进房顺序、独立 16 个控制位置、同场版本与失效。见 `red_4_2.log`、`green_4_2.log`。
- **4.3**　`red_4_3` 复现状态消息未识别及跨操作误接收，修正后 `green_4_3` 中 Pressure、Retry、Hot、Heat 相关 7 项 CTest 通过。同版本冲突、离房重进、旧场、错会话、逐档提示与恢复覆盖在会话和编解码测试，控制台示例见 README。
- **4.4**　WinHTTP 数值查询漏掉 429 的等待时间（`diag_4_4`）。按名称读取 Retry-After 后 `green_4_4` 连跑两次通过。真实进程 `TestHotManualRetryAC19` 收到 90 毫秒建议，等待 200 毫秒未自行重发；手动改查另一房间按关联号显示原忙错误。403 保留原提示，非法组合见 RetryAssociation 与 HotRetry。
- **5.1**　`TestHotSlowReaderAC05AC07AC20AC21` 三组均通过（`green5_1`）。每场 4 批弹幕、3 批点赞，A/B 批号与累计值连续。真实回环 C 停读只达各 1 批，未触发限额。独立阻塞 C 写入时两队列均到 2 批，各拒绝 1 批，放行先见心跳再见旧批，下一次点赞校正至 4。另场阻塞满 2 秒只清理 C 一次，A/B 操作正常。最初误把 C 进房后两条观看状态当作互动，现先核对授权。
- **5.2**　`HeartbeatTimingAC20` 先复现缺少可核对的往返值，加入单调时钟计时后定向 10 项通过。`TestHotControlsAC09AC11AC16AC20AC21` 在 5 个独立场次实测两端心跳和麦位控制。每档首查两榜、立即重复、等 1 秒手动再查，均符合预期。连续采样组达到第 3 档后恢复，重新点赞并查到个人榜、热度榜各 1 分。详见下方实测表和 `levels5.log`。
- **5.3**　`TestHotShutdownAC21AC22` 启动 4 条连接，停机前直接确认有待认证连接、积压弹幕、C 待发通知、在途写和已进入存储的热度读。初测发现断开使订阅失效，待发弹幕可先被合批取走。按两条已受理事件逐条核算合批与清理，并核对 20 份队列余额、读取消、日志脱敏与停机归零。`go test -race -count=3 -tags 'sessiontest,cachetest' -v ./server -run TestHotShutdown` 通过，停机 5.06、5.57、8.08 毫秒。见 `green5_3.log` 和 README 复验步骤。
- **6.1**　`finalGo.log` 中 `go build ./...`、`go vet ./...`、`go test -count=1 ./...` 及 interaction、room、gateway、ranking、redisconfig 五包 `-race -count=2` 全部通过。`finalWin.log` 的 CMake 构建与 `ctest --test-dir client/build --no-tests=error --output-on-failure` 88/88 通过。
- **6.2**　`finalGo.log` 覆盖 dbtest、cachetest 和两者组合。`finalWin.log` 重建互通工具，interop 8 组、`sessiontest,cachetest` 59 组全跑通过，耗时分别 1.32 秒与 280.61 秒。独立 `sessiontest` 初跑因生命周期断言未包含新增 rtt_us 失败，改为严格核对 4 个连续编号及耗时、正常关闭后，`finalSession.log` 33 组通过。无跳过。`fixturesRace.log` 覆盖带标签 vet 及 5 组热点进程竞态检查。补强 AC-16，真实采样逐档升降，C 收到首批、漏掉第 3 批弹幕并看到累计 2 赞。原号重试后 Redis 双榜实测均 8 分，两次竞态检查约 203、205 毫秒可见（`ledgerEnd.log`）。
- **6.3**　AC-18 复核发现未来进房版本可能被较旧的通知序号掩盖。新增断言先失败，调整校验先后后 88 项 CTest 与 5 组热点进程测试通过（`redStatus.log`、`greenStatus.log`、`finalStatus.log`）。检查信令编号 82–84、双榜构造与错误关联。`go list` 核对正式构建不含两处 `pressure_fixture.go`。日志无测试凭据、完整会话、接入信息、连接串及弹幕正文。Redis 测试库剩余 0 键，测试端口 55347 和 56192 均已停止监听。22 个场景与 23 项任务逐项映射，目录索引与链接、`git diff --check`、`gofmt -l server` 和 OpenSpec 全量严格校验 13 项通过。未验证生产容量、真实多房间并发或媒体服务联调。

### 本机控制操作样本（AC-20、AC-21）

2026-12-20 在本机 Windows 回环、模拟 RTC、隔离 Redis 上运行，基于 `ebd695b` 加本次工作区。数据取自 `levels5.log` 与 `green5_1.log`，不合并重跑。表内单位为毫秒，心跳列依次为中位数和最大值，每场 A、B 各一次。其余四项每场各一次，单个数同时是中位数和最大值。审批计到双方看到占位，关播计到双方看到 ENDED。全部 48 次操作均小于 5 秒，错误和超时均为零。

| 独立场次 | 心跳（2 次） | 申请 | 审批 | 下麦 | 关播 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 正常 | 0.431 / 0.437 | 109.55 | 110.06 | 108.77 | 109.04 |
| 限制重复查询 | 0.453 / 0.505 | 108.57 | 110.27 | 108.74 | 108.76 |
| 暂停新点赞 | 0.368 / 0.453 | 110.22 | 108.71 | 108.56 | 109.10 |
| 暂停新弹幕 | 0.361 / 0.376 | 108.74 | 107.77 | 108.00 | 108.93 |
| 持续采样后恢复 | 0.441 / 0.458 | 106.74 | 119.20 | 99.77 | 112.86 |
| C 真实停读 | 0.340 / 0.341 | 109.36 | 109.43 | 109.34 | 108.64 |
| C 受控写入后放行 | 0.433 / 0.528 | 108.85 | 106.89 | 108.88 | 109.90 |
| C 受控超时退出 | 0.354 / 0.378 | 110.03 | 108.71 | 110.30 | 109.81 |

A、B 为独立 Windows 客户端进程。控制命令计入管道和两个端的显示等待，心跳用客户端单调时钟从发起计到匹配回复。C 真实停读持续到关播。受控组先验证写阻塞期间的互动隔离，放行或超时后再测控制操作。放行组 C 弹幕峰值 2 批、164 字节、最长等 945 毫秒，点赞峰值 2 批、118 字节、最长等 429 毫秒。超时组另清理两类各 2 批。真实停读组峰值各 1 批，分别为 82、59 字节。真实回环未触发断开或丢弃，字节边界和等待超限另见 2.1。

连续采样组撤压前弹幕入口积压 1 笔、22 字节，最长等待 1390 毫秒。撤压 33.46 毫秒后首个低水位，两个端在该采样后 3050.06 毫秒均显示正常，撤压至显示共 3083.52 毫秒，收尾各队列 0 笔、0 字节。可控时钟在首个低水位后 1、2、3 秒分别解除一档。真实采样受线程调度和 50 毫秒采样周期影响。单机小样本不推断线上吞吐或尾延迟。

## 开发者验收

**2026-12-20 · Accepted**　开发者已验收 M2.5 热点房间保护。23 项任务完成，6 项要求覆盖 AC-01 至 AC-22。验收范围包括握手和入房限速、慢端隔离、分级降级、双榜联验、恢复与过载停机。本轮使用本机回环与模拟媒体，不涉及生产容量或真实媒体联调。

已将 6 项要求和 22 个场景同步至[热点房间保护正式规格](../../../specs/hot-room-protection/spec.md)。
