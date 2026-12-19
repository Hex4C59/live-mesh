# Tasks

**2026-12-19 已确认实施。** 依据已确认的 24 个场景和关键设计执行。以下每项新增行为均按[开发制度](../../../../docs/development.md)先写测试，运行并确认预期的行为失败，再最小实现、重构和回归。已有行为首次通过时记录结果。缺依赖和编译错误不作为行为失败。每项记录[场景编号](specs/live-lifecycle/spec.md)、用例名、首次观察、命令、最终结果及未验证项。目录与文件职责变化随当步更新各级 AGENTS.md。

## 1. 从入房到首次开播

- [x] 1.1 AC-03、AC-19、AC-24 在 Go 和 C++ 描述符测试中断言[协议字段](design.md#4-扩展-v1区分回复公开状态和私有接入)，观察旧结构的差异。扩展 v1，同步两端生成物及构建。核对六个新分支、Joined 第 4 字段、旧编号、12 与 100 未占用，Go 再生成无差异，离线八项互通通过。
- [x] 1.2 AC-01、AC-02 用回环测试覆盖认证前、空会话、串用、房间零及未知房间。扩展 Go 解码及网关分发，断言错误码、回执送达后是否断开、健康用户仍可心跳。
- [x] 1.3 AC-01、AC-03、AC-24 用房间测试区分未入房 A、冒用主播昵称的 B、已入房 A。将进退房布尔参数改为明确命令并迁移全部调用方。验证只有 A 能登记 L1、P1，拒绝不调用适配器，不修改名单版本。重跑原进退房测试。
- [x] 1.4 AC-03、AC-19 在模拟发布结果被扣留时，先验证两端都能获知准备中。扩展房间通知和有序投递，检查主播先收回执再收公开快照，B 无需刷新。覆盖进房和场次变化两种顺序，核对晚加入者收到的最新状态。
- [x] 1.5 AC-03、AC-19、AC-20 用受控报文驱动 C++ 编解码、会话和控制台的 `start`。先用可控模拟器的 `hold-ready` 模式，让真实 Go 后台与两个 Windows 客户端保持在准备中，记录各自输出，更新 README 首次演示步骤及协议说明。

## 2. 发布、确认与查询

- [x] 2.1 AC-04、AC-05 用同步屏障并发提交开播，再覆盖不同请求号重复开播及同号不同内容。用模拟调用计数断言只产生一条发布请求，所有合法回复引用同一场次与操作，冲突请求被拒绝。
- [x] 2.2 AC-06、AC-23 测试真实接收方与模拟接入值的可见范围。实现进程内模拟发布和私有投递，核对 A 仅显示已获接入，B 的原始消息、日志和双方终端均无接入值。只发接入时保持准备中。
- [x] 2.3 AC-07、AC-19 依次注入过早、错房、错场、错操作、错引用、重复及有效就绪通知，另测客户端伪造通知。核对仅可信匹配结果完成 P1，两个窗口只显示一次 L1 直播中。补充模拟模式与真实联调的界限说明。
- [x] 2.4 AC-01、AC-08、AC-15 通过发布明确拒绝驱动 `op <操作号>`、失败原因和结束快照。验证非主播不能查询、未知操作号单独报错、拒绝后可开新场、关闭被拒绝的旧场返回 LIVE_ENDED。
- [x] 2.5 AC-09 用可控时钟分别扣留接入和就绪，在 4999 毫秒、5000 毫秒和迟到成功后三次查询。确认不续期、不重复申请、仍可完成原场次。更新 README 操作结果表。

## 3. 关播与立即重开

- [x] 3.1 AC-10 在未取得接入、已取得接入和开播未决时分别执行 `stop <场次号>`。验证立即公布结束、P1 取消、S1 可查询。模拟发放和撤销次序反转，断言不会再向原连接发送接入，旧就绪无效。
- [x] 3.2 AC-05、AC-11 验证直播中关播、重复关播及结束后重放原开播请求。断言一次结束、一次撤权、原 S1 可复用、两名成员不离房。两端控制台显示业务结束及独立撤权结果。
- [x] 3.3 AC-12 分别注入撤权成功、拒绝、超时和迟到确认，核对 5 秒前后状态。失败不改写成成功，迟到确认只完成未决操作。README 记录如何复现待确认状态。
- [x] 3.4 AC-13、AC-14、AC-15 用可控事件先关 L1 再开 L2，交错重放旧通知和旧关播。核对新场编号、版本、接入引用与操作结果不受影响。用 `hold-revoke` 模式运行双窗口展示，确认上一场未决期间仍能开启下一场，补充 README 演示和架构时序。

## 4. 连接变化与异常隔离

- [x] 4.1 AC-16、AC-17 在准备中及直播中分别测试主动离房、正常退出、强制终止、心跳超时与空房。用原会话再进房和新会话重新认证进房两条路径验证原场次可管、未入房不可管，迟到清理不误删成员。
- [x] 4.2 AC-18、AC-23 延迟发放接入，分别在 A 缺席、原连接重新入房及新连接入房后送达。确认私有值不跨进房记录，匹配就绪可更新原场次，A 和 B 的角色保持不变。
- [x] 4.3 AC-19、AC-20 用受控对端交错发送名单、Pong、场次快照和操作回复。断言旧版本、重复回复、离房后通知和历史操作查询不会覆盖新状态。逐项注入错配和非法字段，核对断开原因与视图清理。
- [x] 4.4 AC-21、AC-24 仅阻断命令回执并保持心跳，验证重复输入不发送、满 5 秒断开、不重放。反向阻断业务心跳，持续投递场次消息，验证 15 秒仍超时。更新 README 区分回执丢失与操作未决。
- [x] 4.5 AC-22 对普通队列饱和、慢接收端、模拟器长时间无结果和停机分别注入故障。断言未入队命令无副作用、预留容量可关播、健康用户能心跳、5 秒内回收计时器与协程，三项计数归零。更新网关及适配器约束。

## 5. 整体验证与自审

- [x] 5.1 AC-04、AC-14、AC-17、AC-22、AC-24 运行 `go mod verify`、`go build ./...`、`go vet ./...`、`go vet -tags 'interop,sessiontest' ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./...` 和 `go test -race -count=100 ./server/internal/room`，另做 Linux amd64 交叉构建。逐项记录结果。
- [x] 5.2 AC-03、AC-13、AC-23、AC-24 按 [README](../../../../README.md#构建与测试) 从空目录配置 MinGW，构建客户端、单测和互通助手。运行 CTest 与 `interop`、`sessiontest`，逐名对照原 35 项客户端、8 项互通和 10 组进程测试。检查新增双客户端用例与脱敏证据。
- [x] 5.3 AC-01 至 AC-24 对照规格逐项列证据。检索旧布尔命令、仅传名单的通知接口和所有调用点，确认迁移完整。复核协议生成物、文档链接、目录索引和路线图，运行项目本地 OpenSpec 的 `validate --all --strict` 和 `git diff --check`。明确标注模拟范围及未验证项。

## Workflow follow-up

- 技术验证后保留本地修改，提交双窗口演示步骤和证据供开发者验收。人工核对正常开关播、主播离开后返回、上一场撤权未确认时立即重开。
- 仅在明确验收后同步现行规格并归档。Git 提交和推送另行授权。

## 验证记录

**2026-12-19 · Verified 技术验证通过。** 8 项要求、24 个场景的验证见下表及[完整回归](#完整回归)。原始证据保存在本机忽略目录 `test-results/_live-20261219/`。下文的路径和复核命令已随[工程目录调整](../../../../docs/qa/project-layout.md#新旧目录对照)更新。两人场景使用本机 Windows 客户端和 Go 进程，所有媒体结果均由进程内模拟器或测试注入。不包含真实推流、拉流、首帧、上游鉴权、回调或停流。

### 首次观察与复验

| 场景 | 测试与首次观察 | 已核对的结果 |
| --- | --- | --- |
| AC-03、AC-19、AC-24 | Go `TestSignalingContract` 找不到 LiveSnapshot，C++ 描述符只有 10 个分支，期望 16 个 | 协议保留原编号，新增 40 至 45 和 Joined.live。Go 连续生成结果一致。原 8 组 `TestInteropAC01` 至 `AC08` 通过 |
| AC-01、AC-02 | [网关测试](../../../../server/internal/gateway/live_test.go) `TestLiveSessionAC02`、`TestLiveHostAC01` 原先在预期错误回复前收到 EOF | 认证、会话、房间和角色按顺序检查。核对错误码及断开或保留连接，冒用昵称不改变身份 |
| AC-03、AC-19 | `TestLiveFirstAC03AC19`、[房间测试](../../../../server/internal/room/live_test.go) `TestLiveAdmissionAC01AC03AC19` 起初缺少开播回执和有序快照 | 先向 A 回复 L1、P1，再向在房成员公布准备中。名单版本不变，B 中途入房能读到 L1 |
| AC-04、AC-05 | `TestLiveReplayAC04AC05` 最初并发开播未收敛，`TestLiveControlAC05AC10AC11AC13AC15` 最初没有关播回执 | 同一活动场次只申请一次发布。重放原请求返回原结果，同号异义返回 REQUEST_CONFLICT。复验中为不同查询目标误用了同一请求号，改正用例后通过 |
| AC-06、AC-07、AC-23 | `TestLiveEventsAC04AC06AC07AC14` 原先没有发布任务。[模拟器](../../../../server/internal/adapters/mock_test.go) `TestMockOrderAC06AC07AC10AC13` 原先没有返回事件 | 只有原申请者收到接入。过早、错房、错场、错操作、错版本、错引用、重复就绪均不推进状态。原始观众信封逐一对照公开快照，伪造就绪被拒绝 |
| AC-08、AC-12、AC-15 | `TestLiveDeniedAC08AC12AC15` 起初收不到发布请求，未知操作与场次只得到 UNEXPECTED_PAYLOAD | 发布被拒绝后场次结束，可新开。撤权失败不会被迟到成功改写。分别核对 LIVE_ENDED、LIVE_NOT_FOUND 和 OPERATION_NOT_FOUND |
| AC-09、AC-10、AC-12 | `TestLiveDeadlinesAC09AC12` 最初未得到处理中状态。`TestLiveLateResultsAC09AC10AC12AC13` 补测迟到分支首次通过 | 虚拟时钟 4999 ms 时处理中，5000 ms 时未决。取得接入不续期。未决可被有效结果完成。准备中关播取消 P1，迟到接入与就绪均无效 |
| AC-11、AC-13、AC-14、AC-15 | `TestLiveControlAC05AC10AC11AC13AC15`、`TestLiveEventsAC04AC06AC07AC14`、`TestLiveLateResultsAC09AC10AC12AC13` | 房间内重复关播复用 S1。上一场撤权未决时 L2 可独立推进，旧事件和旧关播不改变 L2 |
| AC-16、AC-17、AC-18 | `TestLiveReturnAC16AC17AC18` 补充缺席、同连接重入、新连接重入和空房四种情况，首次通过 | 接入不跨入房记录，匹配就绪仍可推进原场次。旧连接无权控制，A 重新入房后可查询并关播 |
| AC-19、AC-20、AC-21、AC-24 | [客户端测试](../../../../client/tests/live_test.cpp) `Live.DecodeAC03AC06AC20` 最初拒绝新分支，5 个 `BroadcastTest` 初次均失败 | 核对会话、请求、类型、目标、版本及历史操作。迟到通知不恢复已离开的房间。回执未到时阻止重复输入，Pong 不延长命令期限 |
| AC-03、AC-06、AC-07、AC-19 | [进程测试](../../../../server/live_test.go) 原来输入 start 只显示帮助，随后缺少模拟模式和私有接入标记 | `TestLivePreparingAC03AC19` 和 `TestLiveNormalAC03AC06AC07` 通过。A 看到 MOCK_ACCESS_GRANTED，B 只看到公开状态，双方先准备再直播 |
| AC-23 | `TestLivePrivateAC06AC07AC23` 将私有值嵌入请求号，首次在后台日志发现泄漏 | 仅允许诊断格式的请求号进入日志，协议回复保留原号。核对接入值、完整会话、临时凭据与昵称未泄露，网关竞态复验通过 |

### 补充场景与进程验证

以下用例在已实现的路径上补充断言，首次分项运行通过。完整回归发现的请求号问题单列在下方。

| 场景 | 测试 | 观察 |
| --- | --- | --- |
| AC-05、AC-10、AC-11 | `TestLivePreparingAC03AC19`、`TestLiveNormalAC03AC06AC07`、`TestLiveEventsAC04AC06AC07AC14` | 准备中关播后 P1 取消。直播中两次关播只产生一次撤权和一次结束，均返回 S1。重放原开播请求不重新发布。名单仍是版本 2、两名成员 |
| AC-12、AC-13、AC-14、AC-15、AC-23 | `TestLiveRestartAC12AC13AC14AC15AC23`、`TestLiveLateResultsAC09AC10AC12AC13` | 在两个客户端上核对旧 S1 未决、P2 成功、观众拒绝、历史查询和旧目标。受控事件另行核对旧发布、就绪、撤权通知到达时，L2 的版本和接入不变 |
| AC-16、AC-17、AC-18 | `TestLiveReconnectAC16AC17`、[网关虚拟时钟](../../../../server/internal/gateway/isolation_test.go) `TestLiveIdleAC17AC24`、`TestLiveReturnAC16AC17AC18` | 准备中和直播中分别覆盖离房、退出、强制终止、心跳超时。空房保留场次，原会话或新会话必须进房后才能关播。迟到清理和接入均未越过原成员记录 |
| AC-19、AC-20 | `BroadcastTest.MixedRepliesAC19AC20`、`BroadcastTest.InvalidRepliesAC20`、`TestLivePeerAC20AC21AC24` | 分别让心跳先于、晚于命令回执，交错名单与公开场次。重复与过期推送无效，历史查询不替换当前视图。错会话报 CORRELATION_MISMATCH，零版本报 INVALID_ENVELOPE，客户端均退出 |
| AC-21、AC-24 | `BroadcastTest.DeadlineAC21AC24`、`BroadcastTest.NoHeartbeatAC24`、`TestLivePeerAC20AC21AC24`、`TestLiveIdleAC17AC24` | 仅扣留回执，后续命令被本地拒绝，收到 Pong 仍在命令 5 秒到期时断开，未重发。仅扣留 Pong，连续收到场次推送仍在 15 秒断开。服务端在第 14 秒受理开播后，缺少 Ping 同样在第 15 秒断开 |
| AC-22 | `TestLiveReservedStopAC22`、`TestLiveSlowViewerAC22`、`TestMockShutdownAC22` | 分别占满普通队列与模拟任务队列，未受理请求返回 ROOM_BUSY 且不会事后执行，关播保留容量。慢观众在写入 2 秒后隔离，期间主播可心跳和关播。取消可中断模拟事件投递，进程停机小于 5 秒，连接、会话、成员均归零 |

### 分项证据

- `contract-red.log`、`cpp-contract-red.log`、`generated.log`、`interop.log` 记录描述符、生成结果与互通。重生成步骤见 [README](../../../../README.md#重生成-go-类型)。
- `admission-red.log`、`actor-red.log`、`control-red.log`、`events-red.log`、`mock-red.log` 和 `privacy-red.log` 保存预期行为失败。`late.log`、`mock-green.log`、`privacy-green.log` 保存房间、模拟器和网关复验。分项复验可用 `go test -race -count=1 ./server/internal/room ./server/internal/adapters ./server/internal/gateway`。
- `decode-red.log`、`state-red.log` 和 `state-green.log` 记录 CTest 从首次失败到增量构建 41 项通过。`process-red.log`、`media-red.log` 和 `media-green.log` 记录两组开播进程用例。按 [README](../../../../README.md#自动验证本机会话)指定可执行文件后使用 `go test -v -count=1 -tags sessiontest -run '^TestLive' -timeout 70s ./server`。

### 完整回归

以 `c890ef4` 和 M1.2 已验收套件为基线。以下命令均从仓库根目录执行，使用 [MinGW 配置](../../../../README.md#构建与测试)及 [sessiontest 所需环境变量](../../../../README.md#自动验证本机会话)。构建目录 `$fresh` 为 `test-results/_live-20261219/fresh`，初次配置前不存在。

| 检查 | 结果 |
| --- | --- |
| `go mod verify`、`go mod tidy -diff`、`go build ./...` | 依赖校验、无差异检查与 Windows 构建通过 |
| `go vet ./...`、`go vet -tags 'interop,sessiontest' ./...` | 常规和带标签静态检查均通过 |
| `go test -count=1 ./...`、`go test -race -count=1 ./...` | 均通过，`verbose.log` 记录 49 组顶层测试 |
| `go test -race -count=100 ./server/internal/room`、`go test -race -count=10 -timeout 20s -run 'AC22' ./server/internal/...` | 房间包 100 轮及拥塞用例 10 轮通过，见 `room-race.log`、`pressure.log` |
| 设置 `GOOS=linux`、`GOARCH=amd64`、`CGO_ENABLED=0` 后执行 `go build ./...` 并构建后台可执行文件 | Linux amd64 交叉构建通过，未在 Linux 上运行 |
| `cmake -S client -B $fresh -G Ninja "-DCMAKE_CXX_COMPILER=$mingw/g++.exe" -DCMAKE_BUILD_TYPE=Debug`、`cmake --build $fresh --target live_mesh_client unit_tests signaling_interop -j 6` | 空目录配置与三目标构建通过。常规目录 `cmake --build client/build` 通过 |
| `ctest --test-dir $fresh --no-tests=error --output-on-failure` 及相同参数检查 `client/build` | 两套均 44/44。逐名核对原 35 项无缺失，两套新增的 9 项一致，见 `fresh-ctest.log`、`final-ctest.log` |
| `go test -tags interop -count=1 -v -run '^TestInterop' ./server/internal/signaling` | 两套互通助手均 8/8，与基线逐名一致，见 `interop.log`、`interop-fresh.log` |
| `go test -tags sessiontest -count=1 -timeout 120s -v ./server` 与加 `-race` 的同一套件 | 常规套件用常规客户端，带竞态检测的测试进程用空目录构建的客户端。两套均 15/15，保留原 10 组并新增 5 组。见 `sessiontest.log`、`session-race.log` |

**回归修复**　首次完整进程回归中，`TestProcessIdleAC04AC11AC15AC16` 报 `missing idle-login`。当时诊断规则只接受数字后缀，过滤掉了短文本请求号。调整为短字母标签和可选的一段短字母数字后缀，继续过滤凭据、会话和含模拟接入的请求号。保留原断言，复验网关竞态测试与两套进程套件通过。原失败与修复记录见 `sessiontest-first.log`、`session-race-first.log`、`diagnostic.log`。

**独立 Windows 控制台复核**　使用 `hold-revoke` 模式，启动两个独立控制台进程，写入键盘事件并从各自的控制台屏幕读取实际结果。A、B 使用中文昵称进房，B 关播收到 HOST_REQUIRED，A 关播后立即重开。两端依次显示 L1 结束版本 3、L2 准备版本 4、L2 直播版本 5。A 查得 `OP stop L1 S1 PENDING live-4` 和 `OP start L2 P2 SUCCEEDED live-5`。B 未出现私有接入提示，日志与终端未显示接入值。结果见 `windows-dual-final.log`，可按[演示](../../../../README.md#开播与关播演示)复现。

### 迁移自审与边界

2026-12-19 · [目录迁移复核](../../../../docs/baseline.md#2026-12-19-目录迁移复核)保留全部测试场景，后台入口现为 `./server`。生成文件随 Go 包路径调整而改变，在新位置连续重生成的结果一致。

- 对照基线 `c890ef4` 检索 `server/` 下的 `Apply`、`Notify`、`gateway.New` 与 `room.New` 调用。进退房、开关播和查询共用 `room.Command`，原有布尔参数和只接收名单的回调已移除。网关将名单、场次和私有接入分别封装，沿用单连接写入队列。
- 同一连接内保留已受理请求的去重记录，后台进程内保留场次及操作历史。连续开播或长时间大量查询会增加内存占用。后台重启后不恢复场次。发布操作只保存截止时间，查询时计算未决状态，无需为每次请求创建等待协程。
- [信令定义](../../../../shared/protobuf/client/v1/signaling.proto)与两端描述符对照通过。按 [README](../../../../README.md#重生成-go-类型)在同一版本内重新生成 Go 类型，文件哈希未变化。C++ 类型由本轮空目录构建生成。保留已验收的 v1 字段编号和离线互读约定，无旧 API 别名或静默回退。
- 对照变更清单核对各级 AGENTS.md、Markdown 本地链接、标题锚点、8 项要求、24 个唯一场景与任务引用。项目内 `openspec.cmd validate --all --strict` 和 `git diff --check` 通过。
- 仅验证本机单后端、单房间与两个预置身份。未测试生产负载或重启恢复。真实音视频与外部媒体服务另行验收。

## 开发者验收

**2026-12-19 · Accepted 本机模拟开关播。** 开发者明确验收 M1.3，同意同步[正式规格](../../../specs/live-lifecycle/spec.md)并归档。对应本地提交 `87ec8c2`，22 项实施任务已完成，覆盖 8 项要求、24 个场景。验收限于本机 Go 后台、两个 Windows 控制台和模拟适配器。真实媒体接入、播放、鉴权和停流仍需单独验证。
