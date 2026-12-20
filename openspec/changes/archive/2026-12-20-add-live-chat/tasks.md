# Tasks

**M2.3a · Accepted 已验收。** [开发者验收](#开发者验收) · [验证记录](#验证记录) · [三窗口演示](../../../../README.md#实时弹幕)

依据[提案](proposal.md)、[弹幕场景](specs/live-chat/spec.md)、[成员场景](specs/room-membership/spec.md)和[设计](design.md)执行。每个新行为先写最小失败样例并记录实际失败原因，再完成最小实现，最后重构并回归同组场景。已有行为先建立基线。每项记录测试名、命令和结果，随文件增删和职责变化更新各级 `AGENTS.md`。

## 1. 基线与双端消息

- [x] 1.1 AC-14、AC-15、AC-16、AC-17、AC-26 核对工作区及相关协作约定。运行既有 Go、CTest、离线互通和成员慢连接测试，记录现有队列满、写入超时、名单和保活的基线。
- [x] 1.2 AC-05 在 Go 描述符与 C++ 契约测试中先断言新增载荷和字段编号，记录旧定义的失败。更新唯一 v1 定义，按 [README](../../../../README.md#重生成-go-类型) 生成 Go 类型并以 CMake 生成 C++ 类型。检查二次生成无差异，在架构协议表登记新消息。
- [x] 1.3 AC-04、AC-05、AC-20 以真实二进制样例验证发送、回执和批次的方向、字段、分片与未知扩展。分别覆盖损坏、版本、空标识、非法事件号及超限，确认只断开出错连接，复验原离线样例。
- [x] 1.4 AC-06 两端先用中英文、表情、全空白、控制字符和 300／301 字节样例验证单行文本。落实输入、后台与批次校验，回归原 128 字节标题规则，记录两端同一组样例结果。

## 2. 资格与有限受理

- [x] 2.1 AC-02、AC-03、AC-04 用房间状态及回环测试验证身份、成员、进房版本与场次的拒绝顺序。接通独立的弹幕入口和资格快照，验证主播暂离、重复进房、未进房及伪造身份，更新架构职责说明。
- [x] 2.2 AC-02、AC-09、AC-12 以可控的观看申请、拒绝、延迟确认、断线换发、离房及关播事件验证权限切换。确保所有分支及时撤销旧资格，单独上下麦不影响弹幕。用屏障核对撤权与受理先后顺序。
- [x] 2.3 AC-08、AC-09 用固定事件号和可控时钟验证相同与不同请求号、同号不同正文、跨用户、并发重放及 60 秒前后行为，检查重新登录保留同场记录、换场清除和内存上界。
- [x] 2.4 AC-07、AC-08、AC-09 验证滑动 5 秒窗口、最后一次额度竞争、同场重进、跨场隔离和用尽额度时重放。核对实际受理数量和拒绝原因，更新限流说明。
- [x] 2.5 AC-22 暂停消费并缩小测试容量，分别填满互动和普通控制入口。验证非阻塞受理、拒绝后无延迟生效、重试不误判重复、有效关播仍可入队。单测核对默认容量。

## 3. 合批、分发与出站隔离

- [x] 3.1 AC-10 用虚拟时钟分别检查首条起算、截止前后、满 4 条、恰满 768 字节及下一条将超限。验证非空批次号、批内顺序、最后一条独立刷新，记录批次示例。
- [x] 3.2 AC-11、AC-12、AC-13 固定受理、刷批和写前各时点，测试晚加入、重复加入、同场重进、旧连接清理、关播后立即重开。验证同一批次按接收者过滤并取消失效投递。
- [x] 3.3 AC-16、AC-21、AC-22 扩展[虚拟连接](../../../../server/internal/gateway/isolation_test.go)以单独阻塞弹幕。先复现旧队列挤占，再迁移所有出站调用点，保留唯一写入者。验证控制优先、回执与批次隔离、丢弃新批、控制队列满和 2 秒写超时。删除旧入口并检索残留引用，更新队列说明。
- [x] 3.4 AC-15、AC-21、AC-23、AC-24 在 C 写阻塞期间核对 A、B 心跳、上麦审批和关播结果。单独阻断 Ping 或 Pong 至 15 秒，验证连接回收。再带着未刷批次停机，核对 5 秒期限、计数和协程退出。
- [x] 3.5 AC-17、AC-25 用可辨识文本与临时凭据验证诊断脱敏，核对首次、重放、冲突、超限、满队列和失效丢弃次数。记录核对办法，禁止记录原始消息及接入值。

## 4. Windows 会话与终端

- [x] 4.1 AC-01、AC-03、AC-06 在控制台和会话测试中覆盖 `chat <正文>`、空参数、非 UTF-8 管道输入、无房间及未开播。接通自动事件编号，验证新发言各有独立编号，生成失败不发包。补充命令帮助。
- [x] 4.2 AC-14、AC-15、AC-18、AC-19 用受控对端交错回复，验证独立在途上限、5 秒到期、迟到回执、重复结果和命令互不占位。等待时继续心跳、查房、关播，不因结果未知自动重发。
- [x] 4.3 AC-11、AC-12、AC-13、AC-20 以 C++ 测试注入错配回执、损坏整批、重复、缺批、进房版本变化和旧场消息。验证完整校验后才按顺序输出，无半批显示、无视图回退。
- [x] 4.4 AC-01、AC-02、AC-18、AC-25 在 `sessiontest` 驱动三个 Windows 进程，区分控制台输入、私有回执和公开弹幕。核对中文、空格与引号、显示次数、离房后接收范围和无键盘输入时的保活。把演示步骤、预期输出和限制写入 README。

## 5. 跨工程回归与自审

- [x] 5.1 AC-01、AC-11、AC-23、AC-26 用[三窗口配置](../../../../README.md#模拟嘉宾麦位)串联进房、开播、观看、弹幕、离房重进、上下麦、关播及重开。另在独立测试环境阻断 Redis 和数据库，检查查询失败不影响弹幕。再用不配置 C 的模式复验原业务。
- [x] 5.2 AC-01 至 AC-26 在根目录执行 `go build ./...`、`go test -count=1 ./...`、`cmake --build client/build` 和 `ctest --test-dir client/build --no-tests=error --output-on-failure`。按 README 重建后台进程并分开运行 `interop`、`sessiontest`、`dbtest`、`cachetest` 及既有组合标签，核对实际执行数和未执行原因。
- [x] 5.3 AC-07、AC-08、AC-11、AC-12、AC-16、AC-21、AC-22、AC-23、AC-24 对互动、房间、网关运行 `go test -race -count=1 ./server/internal/interaction ./server/internal/room ./server/internal/gateway`，复跑关键并发场景并核对无数据竞争、丢控制消息或停机泄漏。
- [x] 5.4 AC-01 至 AC-26 逐项汇总失败原因、通过证据、使用的模拟条件与未验证项。复核生成差异、依赖、日志和目录索引，运行 `git diff --check` 与 OpenSpec 严格校验，记录本机技术验证结论。

## 验证记录

Windows 本机，2026-12-20，基线 `4495763`。开始实施时工作区只有本次提案、变更索引与路线图。变更前 Go 测试、63 个 CTest、8 组离线互通，以及 `TestRoomIsolationAC12AC16` 的过期、阻塞、队列满、停机和 `TestDeadlinesAC04AC11` 均通过。成员、保活和控制队列的原有断言继续执行。

### 先失败，再修复

| 检查 | 观察到的失败 | 处理与复验 |
| --- | --- | --- |
| 两端协议 | `TestSignalingContract` 报 Envelope 字段数不符，`Signaling.PayloadContract` 实际 29，期望 32。仅增加定义后，`TestSendChatAC05` 仍对合法请求返回 `UNEXPECTED_PAYLOAD`，C++ 不接受合法回执 | 添加 70 至 72 号载荷，重生成类型。分别校验方向、结构、批次和单行正文，原有编号与标题规则继续验证 |
| 受理和广播 | 旧网关遇到新请求断开。最初缺少文本检查、互动入口和合批任务，接入受理后，正常端期望第 1 批却收到 0 批 | 单独建立资格、去重和限流测试。接通合批与按连接分发后，核对三端、回执和慢端 |
| 窗口输入 | 旧控制台对未入房的 `chat hello` 打印命令帮助，缺少 `NOT_IN_ROOM`。会话库缺少弹幕命令、回执等待与过期处理 | 三个独立 Windows 进程复验命令，受控会话另验迟到、错误和超时 |
| 通知时序 | 主播在 LIVE 通知到达时立即发言得到 `LIVE_NOT_ACTIVE`，名单更新时发出的欢迎语漏掉新观众。提前更新资格后，暂停开播通知又复现首批提前投递 | 进房回执入队后先更新资格再通知名单。开播时先允许发言，等所有 LIVE 通知入队才放行首批。两项回归用例各连跑 10 次通过 |
| 诊断与并发 | 冲突、限流、正文拒绝缺少可核对的场次，写前取消的两批缺少计数。竞态检测发现合批测试收集器并发读写。重入测试曾误把撤权任务当作新授权 | 只记录与当前场匹配的标识，计数失效批次。给测试收集器加锁，明确消费撤权并等待旧命令排空。复跑目标场景及竞态检查 |

### 场景证据

[三窗口操作](../../../../README.md#实时弹幕)可复现正常流程。下表中的 `TestChatWindows` 和 `TestChatDelivery` 分别指[进程测试](../../../../server/chat_session_test.go)和[网关测试](../../../../server/internal/gateway/chat_test.go)中以该名称开头的用例。计时、重复请求和慢写另用可控时钟、固定事件号和可阻塞的连接验证。

| 场景 | 测试 | 观察结果 |
| --- | --- | --- |
| AC-01 | `TestChatWindows` | B 发「大家好！」，只有 B 收到回执。A、B、C 各显示一次 L1 第 1 批，发送者均为 B |
| AC-02 | `TestChatAccessAC02AC03AC04AC09AC12`、`TestChatUnderPressureAC02AC09AC22`、`TestChatWindows` | 主播在房能发。观众在申请、拒绝、换发期间不能发，授权后上下麦均可发。在房未获准者仍在接收名单内 |
| AC-03 | `TestChatSessionAC03AC04AC05`、`ChatTest.LocalInputAC03AC06`、房间资格测试 | 无房、未加入和非直播场次分别拒绝。主播暂离不影响已获准的在房观众 |
| AC-04 | `TestChatSessionAC03AC04AC05`、`TestChatDelivery`、房间资格测试 | 未认证、会话冒用被断开，旧进房版本被拒绝。请求附带的未知身份字段未透传，接收者看到 B |
| AC-05 | `TestSendChatAC05`、`TestChatFragmentAC05`、`Signaling.ChatAC05AC06AC20`、`TestClientLimitsAC13AC14` | 合法扩展及分片可处理，65,536 字节仍可到达业务判断，65,537 字节被拒。错误版本、缺字段、方向错误、损坏 UTF-8 和错误长度按协议处理 |
| AC-06 | `TestTextAC06`、`Signaling.ChatAC05AC06AC20`、`TestChatWindows` | 300 字节、中文、空格、引号和表情可显示。301 字节、空白、控制字符、行段分隔符与非法编码不产生弹幕 |
| AC-07 | `TestReplayAC07AC08AC09` | 10 个请求争最后一个名额，1 个成功，9 个限流。差 1 纳秒仍受限，恰满 5 秒可发一次 |
| AC-08 | `TestConcurrentReplayAC08`、`TestChatDelivery` | 同一事件并发 10 次，只受理 1 次，其余 9 次为重复。换请求号仍去重，改正文报冲突，另一用户独立计算 |
| AC-09 | `TestReplayAC07AC08AC09`、两项房间资格测试 | 重进或换发后仍受原额度与去重限制。满 60 秒再发可重新受理，换场独立计数 |
| AC-10 | `TestFlushAC10` | 首条起算 49 毫秒未发，50 毫秒发出。4 条短消息或 3 条各 256 字节立即发。3 条各 300 字节分为 2 条和 1 条 |
| AC-11 | `TestAudienceAC11AC12AC13`、`TestChatAtNotificationAC02AC11`、`TestChatWaitsForLiveSnapshotAC11` | 同批内晚到者只看到后半段，进房后第一条欢迎语可见。刻意延迟 LIVE 通知，首批不会越过通知 |
| AC-12 | `TestChatDelivery/end`、`ChatTest.ScopeAC11AC12AC13` | 关播使未刷出和待写批次失效。在写一批不可撤回，客户端丢弃迟到内容。重开后 L2 从第 1 批开始 |
| AC-13 | `ChatTest.ScopeAC11AC12AC13` | 先收到 1，随后收到 1、3、2、4，只新增显示 3、4。旧进房和旧场次批次无效 |
| AC-14 | `Room.WrongReplyAC14`、`Room.SnapshotsAC14AC15AC20` | 错配回复报错，过期名单不能覆盖当前视图 |
| AC-15 | `Room.HeartbeatInterleavingAC15`、`ChatTest.IndependentAC01AC15AC18` | 房间结果、心跳和主动推送各自处理，等待输入期间仍能接收 |
| AC-16 | `TestRoomIsolationAC12AC16`、`TestWriteFailureAC12AC16` | 控制队列满或写超时只清理该连接，停机回收其余连接及成员 |
| AC-17 | `TestRedactionAC16`、`TestProcessLifecycleAC05AC08AC12AC16`、`TestChatDelivery` | 结果可按连接与请求核对，测试凭据和完整会话未出现在诊断中 |
| AC-18 | `ChatTest.IndependentAC01AC15AC18` | 第二条回执先到，穿插 Pong、两条正文和查房回复，再到第一条回执。重复结果被忽略，关播等待未被消费 |
| AC-19 | `ChatTest.TimeoutsAC19AC24` | 同时等待 4 条，第 5 条不发包。4,999 毫秒仍在等，满 5 秒各提示一次未知。新请求可用，旧回执不影响它 |
| AC-20 | `ChatTest.CorrelationAC20`、`Signaling.ChatAC05AC06AC20` | 未发出的请求号和错配字段报关联错误，未知错误码及非法批次报结构错误。整批验证失败时不部分显示 |
| AC-21 | `TestChatDelivery/resume` | C 首批写阻塞，积压两批后只丢第 4 批。恢复后按第 1 批、Pong、第 2 批、第 3 批写出，A、B 收齐 |
| AC-22 | `TestBusyAC22`、`TestChatUnderPressureAC02AC09AC22` | 核对互动入口容量 32，再缩至 1 验证满载返回 `CHAT_BUSY`。重试首次受理，不误扣额度。普通命令满时弹幕独立处理 |
| AC-23 | `TestChatDelivery/end`、`TestChatWindows` | C 写阻塞时 A、B 能心跳、申请、审批、释放麦位、关播和重开。三个进程另验主动下麦 |
| AC-24 | `TestChatDelivery/timeout`、`idle`、`stop`、`ChatTest.TimeoutsAC19AC24` | 写阻塞满 2 秒断开，15 秒缺有效保活仍超时。带未刷批次停机耗时少于 5 秒，回收连接、会话和成员 |
| AC-25 | `TestChatWindows`、`TestChatDelivery` | 四次受理，按 3、2、3、3 个窗口共写出 11 份批次。慢端另测新批丢弃 1 次、写前失效 2 次。用已知正文、凭据、会话和模拟地址检查后台日志 |
| AC-26 | `TestChatStorageFailureAC26`、原有离线和进程套件 | 不配置 C，Redis 端口不可达，锁住测试表并等本机缓存过期。B 查房期间发言，A、B 均收到，查询返回 `PROFILE_UNAVAILABLE`，A 仍能关播。启动依旧先校验资料 |

### 复验命令与结果

在仓库根目录按 [README](../../../../README.md#自动验证本机会话)设置同批可执行文件、MinGW 路径与独立测试实例。Go 1.26.3，PostgreSQL 17.12，Redis 7.0.15。Go 计数为各命令报告的顶层通过组数，各标签会重复执行基础用例。以下各组均通过，无跳过。测试结束已停止本次启动的两套隔离实例。

| 运行命令 | 最终结果 |
| --- | --- |
| `go build ./...`、`go build -o ./out/livemesh.exe ./server`、`go test -count=1 -v ./...` | 构建成功，111 组 |
| `cmake --build client/build -j 6`、`cmake --build client/build --target signaling_interop -j 6`、`ctest --test-dir client/build --no-tests=error --output-on-failure` | 构建成功，70/70 |
| `go test -tags interop -count=1 -v -run '^TestInterop' ./server/internal/signaling` | 原离线互通 8 组，新增弹幕的双向互读另由真实进程覆盖 |
| `go test -count=1 -tags sessiontest -timeout 210s -v ./server` | 30 组，含原双人模式和新增三端演示 |
| `go test -tags dbtest -v -count=1 ./server/...` | 126 组 |
| `go test -tags cachetest -v -count=1 ./server/...` | 122 组 |
| `go test -tags 'dbtest,cachetest' -v -count=1 -run TestCommandCache ./server` | 1 组 |
| [sessiontest 与 cachetest 组合命令](../../../../README.md#房间缓存测试环境) | 4 组，含查询故障期间发言与关播 |
| `go test -race -count=1 -v ./server/internal/interaction ./server/internal/room ./server/internal/gateway` | 88 组。另按下方命令复跑 4 轮，共 196 次通过，无竞态报告 |
| `go vet ./...`、`go vet -tags 'dbtest,cachetest,sessiontest,interop' ./...`、`go mod verify` | 静态检查和模块校验通过 |

```powershell
go test -race -count=4 -v -run 'Chat|Flush|AC07|AC08|AC11|AC12|AC16|AC21|AC22|AC23|AC24' ./server/internal/interaction ./server/internal/room ./server/internal/gateway
```

### 自审与限制

- 按[生成步骤](../../../../README.md#重生成-go-类型)二次生成 Go 源码，文件哈希一致。C++ 类型由 CMake 从同一份定义生成。原协议编号未移动，未增加依赖服务或修改表结构。客户端用 Windows 系统库 `bcrypt` 生成事件号。
- 网关装配互动处理器，生命周期随房间启动和关闭。房间通过接口发布资格。互动和查询均不占普通房间命令位置。检索网关已无旧的 `outbox.queue`，仅有一个连接写入者。未保留旧协议兼容分支，演示需配套更新两端。
- `git diff --check`、变更文件格式、目录索引、文档链接与 OpenSpec 严格检查通过。活动变更和 8 份现行规格共 9 项。保留本地改动，现行规格及归档目录未改。
- 使用回环 WebSocket、真实 Windows 控制台进程和模拟媒体。慢端、队列满、时钟边界使用受控测试，不能据此推算生产吞吐。未联调 StreamRelay 或真实音视频。仅承诺本进程的实时投递，慢端可能缺批，重进不补历史，重启不恢复去重记录。

## 开发者验收

**2026-12-20 · Accepted**　开发者已验证并验收 M2.3a 实时弹幕。22 项实施任务完成，覆盖 AC-01 至 AC-26。验收范围包括本机三端文字收发、观看资格、去重限流、合批顺序、离房与换场、慢连接和查询故障隔离。媒体使用模拟适配器。真实音视频、生产容量和跨实例分发不在本次验收范围。

已同步[实时弹幕](../../../specs/live-chat/spec.md)的 7 项要求、22 个场景，以及[房间成员](../../../specs/room-membership/spec.md)中涉及控制队列的慢连接场景。
