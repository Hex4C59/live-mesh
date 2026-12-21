# Tasks

**M2.6a · Accepted 已验收**　参见[提案](proposal.md)、[会话增量](specs/websocket-session/spec.md)、[房间恢复增量](specs/room-control-recovery/spec.md)与[设计](design.md)。保留会话现行 AC-01 至 AC-07、AC-12 的修改块。AC-08 至 AC-11、AC-13 至 AC-16 按[原规格](../../../specs/websocket-session/spec.md)回归。新增 AC-17 至 AC-42。两端沿用同一验收编号。

以下每个新增行为先编写失败用例并记录失败原因，再做最小实现，重构后复跑。每项记录实际命令、红灯与通过证据，随文件变化维护各层 AGENTS.md。2026-12-21 开发者已确认本次范围、编号场景和关键设计。

## 1. 在线认证契约

- [x] 1.1 AC-01 至 AC-16 核对工作区和受影响目录规则，复跑现有 Go 网关与房间、Windows Session、协议及离线互通测试。列出模拟对端、生成命令和原有断线退出断言，保存基线。
- [x] 1.2 AC-01、AC-03、AC-04、AC-13、AC-14、AC-17、AC-40 先在[契约测试](../../../../server/internal/signaling/contract_test.go)和[客户端信令测试](../../../../client/tests/signaling_test.cpp)锁定认证字段、编号、方向、顶层关联、分片与消息大小边界。扩展 `Connected`、`Resume`、`Resumed` 并[重生成](../../../../README.md#重生成-go-类型)。核对两端描述符、二次生成无差异及离线互通，更新协议清单。
- [x] 1.3 AC-01、AC-02、AC-04、AC-05、AC-06、AC-07、AC-17 在[网关](../../../../server/internal/gateway/session.go)先测普通登录签发、拒绝重复登录、并发首次登录、重复认证及 5 秒认证预算。迁移所有在线 `Connected` 构造和客户端校验，确认缺凭据不显示成功。
- [x] 1.4 AC-12、AC-17、AC-18、AC-19 用受控时钟复现掉线后有效凭据无法恢复。实现单次换发与独立到期。核对在线超过 60 秒、掉线后 59.999 秒、60 秒整、普通重登、旧值复用及丢回复，更新登录与恢复期限说明。

## 2. 单一会话归属

- [x] 2.1 AC-05、AC-06、AC-20、AC-21 先用同步屏障竞争两次恢复、恢复与普通登录。实现按身份串行裁决，覆盖有效接管和失败不抢占。重复竞态测试并核对在线计数、正常身份保活和原登录错误。
- [x] 2.2 AC-12、AC-20、AC-22、AC-38 在[连接隔离测试](../../../../server/internal/gateway/isolation_test.go)阻塞旧写、命令、互动和异步读取。接管时撤销旧操作权并只执行一次清理，断言迟到释放、旧命令与接入回调不影响新成员。记录接管与旧清理先后顺序。
- [x] 2.3 AC-04、AC-15、AC-16、AC-19、AC-40、AC-41 先测未认证名额占满、恢复超时、凭据出现在请求标签和停机时定时任务未决。复用升级预算与释放路径。检查 429、日志分类与脱敏、5 秒内清零，更新网关诊断说明。

## 3. 可确认的房间公开事件

- [x] 3.1 AC-30、AC-31、AC-40 先锁定 `event_seq`、`AckEvents`、游标、`JoinRoom.recover`、`Joined.recovery` 和保护状态字段，覆盖方向、可选值、未知字段与非法嵌套。两端成套重生成并更新[信令定义](../../../../shared/protobuf/client/v1/signaling.proto)说明，确认离线样例不需要在线字段。
- [x] 3.2 AC-30、AC-33、AC-38 在[房间](../../../../server/internal/room/actor.go)先测多人加入、退出、开关播、公开占麦和释放顺序。统一产生序号并迁移公开推送。断言同一变化只记一次，重复进房、私发、普通查询与互动均不推进序号。更新架构时序说明。
- [x] 3.3 AC-30、AC-34 先测 128 与 129 条、29.999 与 30 秒以及空房空闲到期。实现单房有限历史，断言到期清除、序号不复用、确认不删他人所需记录。核对历史中无旧信封和私有字段。
- [x] 3.4 AC-08、AC-09、AC-11、AC-22、AC-31 先模拟确认丢失、降低、越界、伪造上下文与旧确认竞态。实现订阅边界、交付上界及累计确认，核对恢复请求的校验先于接管，错误不消费凭据，确认不能续心跳。
- [x] 3.5 AC-26、AC-27、AC-28、AC-33、AC-35 先测自动回房只有一次入房额度检查，原房、换场、未开播、缺游标和伪造回房标记路径。沿用[入房规则](../../../specs/room-membership/spec.md)生成新成员与基线，核对拒绝后无历史泄露、无虚假加入，昵称和当前标题正确。
- [x] 3.6 AC-33、AC-34、AC-36 在回复排队处暂停，插入离房和关播。组装按序补发或完整快照，用测试专用消息和合法未知扩展精确构造整个信封为 65,536 与 65,537 字节的边界，核对新变化从 H 加 1 交付、不会挤满控制队列或占用关播通道。
- [x] 3.7 AC-37、AC-38、AC-39 先测换发和重申边界、主播断开、嘉宾换人、回房和点赞或降级同时发生。让[互动订阅](../../../../server/internal/interaction/hub.go)交付一致初值，复验 9.999 秒换发、10 秒新申请、迟到授权、旧接入失效和双榜不重复加分。更新各状态的恢复边界。

## 4. Windows 交互窗口

- [x] 4.1 AC-10、AC-17、AC-19、AC-23、AC-40 先测新凭据和会话号换发、错关联、首帧分片、迟到回调。拆分[会话状态](../../../../client/libs/session/include/livemesh/session/session.hpp)与单连接资源，验证每次重连都清空私有数据、旧缓冲与待答表，重新建立心跳。
- [x] 4.2 AC-23、AC-24、AC-25 在[网络循环](../../../../client/libs/session/src/client.cpp)用可控延迟和受控对端先测首次失败后成功、三次上限、20 秒截止、取消、429 与请求结果不明。实现有限自动恢复。复验 `--heartbeats`、初登失败、协议错误和业务超时仍按原规则结束，更新控制台提示与用法。
- [x] 4.3 AC-26、AC-27、AC-28、AC-29 先测已确认昵称、未确认进退房、原连接有命令在途、恢复中输入、被限及二次断开。只在合适时新发一次进房。核对查询取消、未知结果提示、手动重试与不自动补发。
- [x] 4.4 AC-30、AC-31、AC-32、AC-33、AC-35、AC-36 先注入合法补发、重复、错误顺序、旧场与错误批尾。实现连续应用、临时视图、一次提交与累计确认。核对缺号时只请求一次完整基线，期间不展示半批或重复授权，失败有界停止。
- [x] 4.5 AC-37、AC-38、AC-39、AC-40 在 Windows 注入恢复后旧授权、旧互动批、旧榜单回复和重复降级。验证只显示本次有效数据，恢复不自动复麦或自动查榜，补充用户可观察的回房、快照、失败输出示例。

## 5. 跨端验收演练

- [x] 5.1 AC-17、AC-20、AC-23、AC-26、AC-33、AC-36、AC-42 用[进程测试](../../../../server/process_test.go)启动真实 Go 后台和 Windows A、B、C。测试代理仅断开 B 的网络，另保留旧连接复现接管。记录 B 进程未替换、序号范围、名单、尝试次数及健康端控制耗时。
- [x] 5.2 AC-18、AC-24、AC-31、AC-34、AC-35、AC-37、AC-38、AC-42 分开验证真实短断、历史逐出、换场、超出观看窗口和凭据过期。长断用例仅推进测试版后台的业务时钟，保持网络和心跳时钟不变。记录真实时间与注入时间、补发与快照次数、实际授权次数、麦位得主和未验证项，写入 README 复现步骤。
- [x] 5.3 AC-15、AC-16、AC-29、AC-39、AC-40、AC-41、AC-42 叠加互动、查榜、存储短断、未认证连接和停机。以标记数据扫描输出，核对回收、旧凭据被拒、重启后普通登录、两榜计分和关播。确认测试代理和可控时钟未进入正常构建。

## 6. 集成回归与自审

- [x] 6.1 AC-01 至 AC-42 在仓库根目录执行 `go build ./...`、`go test -count=1 ./...`、`go vet ./...`，重复执行网关、房间、互动、信令的 `-race` 用例。按 [README](../../../../README.md#构建与测试)构建 Windows 端并运行 `ctest --test-dir client/build --no-tests=error --output-on-failure`，记录失败、跳过及耗时。
- [x] 6.2 AC-01 至 AC-42 重建后台、Windows 客户端和互通工具。按[缓存测试环境](../../../../README.md#房间缓存测试环境)分组运行 interop、sessiontest、dbtest、cachetest 及组合回归，使用独立 PostgreSQL 和 Redis。对照原场景清单，核对模拟授权、控制限时、互动及榜单无回退。
- [x] 6.3 AC-01 至 AC-42 检查所有登录成功帧、公开事件构造、受控对端、旧连接清理和文档示例，无废弃兼容路径。执行 `git diff --check` 与 OpenSpec 全量严格校验，核对各层目录索引和链接。按编号汇总可复验证据与剩余风险。

## Workflow follow-up

- 2026-12-21 开发者验收 M2.6a 单进程客户端断线恢复（AC-01 至 AC-42）。已同步[会话规格](../../../specs/websocket-session/spec.md)和[房间恢复规格](../../../specs/room-control-recovery/spec.md)并归档。验证采用本机回环和模拟媒体，后台重启续接留待 M2.6c。

## 验证记录

2026-12-21 在 Windows 本机完成技术验证，基线为 `09d97db`。复验入口见 [README](../../../../README.md#复验断线恢复)。以下测试按覆盖行为分组，同一用例可以覆盖多个验收编号。日志在本地 `test-results/_recovery-20261221/`，不纳入版本库。

### 从失败到通过

| 场景与任务 | 首次失败与修正 | 可复查的断言 |
| --- | --- | --- |
| AC-01 至 AC-16、AC-17、AC-40，1.1 至 1.3、3.1 | 两端描述符仍为 38 个分支，旧客户端接受缺少凭据的成功回复，网关未签发恢复凭据。补齐字段、方向及关联校验，同步迁移在线对端 | `TestSignalingContract`、`Signaling.PayloadContract`、`Signaling.SessionResponseAC01`、`TestConnectAC01` 和 `TestRecoveryDirectionAC40`。重新生成后两端为 41 个分支。普通登录、首帧、保活、错误、脱敏和停机回归通过。8 个离线互通样例仍独立通过 |
| AC-17 至 AC-22、AC-40、AC-41，1.4、2.1 至 2.3 | 最初无法换发。改为按身份串行裁决，先撤销旧连接操作权并移除成员，再登记新连接。旧连接迟到的清理按实例过滤 | [网关恢复测试](../../../../server/internal/gateway/recovery_test.go)覆盖在线超过 60 秒、断线后 59.999 秒可用、满 60 秒失效、普通登录抢先、并发恢复仅一次成功、回复丢失、写阻塞和在途读取取消。重建网关拒绝旧凭据，普通登录后首次进房从序号 1 开始。另以 `TestHotPendingAC02`、`TestDeadlinesAC04AC11` 回归连接预算和认证截止 |
| AC-22、AC-26、AC-30 至 AC-36，3.2 至 3.6 | 初始进房缺少公开序号，累计确认后无法继续保活。改为记录实际交付上界，分别核对订阅和房间历史。自审还复现了准备开播与正式开播同号时误补发，改为要求游标已覆盖正式开播 | `TestRecoverySubscriptionAC22AC31`、`TestRecoveryPreparingBaselineAC35`、`TestRecoveryHistoryAC30AC34AC35`、`TestRecoverySizeAC34`。29.999 秒、128 条、65,536 字节可补发，30 秒、129 条、65,537 字节改发快照。字节边界按带测试扩展的整个信封计算。两种回复都在写出前插入 C 进退房和 A 关播，序号 6 后依次收到 7、8、9 |
| AC-23 至 AC-29、AC-40，4.1 至 4.3 | 原窗口在断线后直接退出。加入可取消的重连循环，区分尚未发送、已发送但结果未知和明确拒绝。原来离房期间遇到缺号还会发起刷新，现优先保留离房意愿 | `Session.ReconnectBudgetAC24`、`Session.RecoveryLoginDeadlineAC24`、`TestRecoveryBudgetsAC23AC24AC25AC29AC40`，以及 `Room` 的离房与回房受限用例。验证首次失败再成功、3 次和 20 秒上限、429、取消、丢回复不重发、未完成加入与二次断线。原心跳探测、业务超时和协议错误仍按原规则结束 |
| AC-29 至 AC-40，3.7、4.4 至 4.5 | 旧端接受缺序号的公开帧，重复补发还会报错。现先在临时视图核对整批，成功才更新界面和确认。已有测试对端补齐新字段，拒绝的消息不推进其模拟序号 | `Room.RecoveryPublicSequenceAC32AC40`、`Room.ResumeReplayAC23AC26AC29AC31AC32AC33AC39`、`TestHotJoinedAC17` 及观看、麦位、互动回归覆盖冲突、缺号、批尾、旧批次与降级去重。网关受控时钟下 9.999 秒换发，10 秒重新申请，9 秒恢复登录且 11 秒才回房也重新申请 |
| AC-15、AC-16、AC-20、AC-23、AC-26、AC-33、AC-35 至 AC-42，5.1 至 5.3 | 进程测试最初等不到 `RECONNECTING`，双榜演练也缺少恢复路径证据。补充窗口提示及后台公开的模式、序号和条数，恢复认证不记录请求标签 | [窗口与时钟](../../../../server/recovery_test.go)、[双榜](../../../../server/rank_session_test.go)结果见下表。另分组通过 `TestInteractionStorageFailureAC24AC26`、`TestFailureAndShutdownAC19AC21AC22AC23`、`TestHotControlsAC09AC11AC16AC20AC21` 和 `TestHotShutdownAC21AC22`，核对存储短断、敏感标记、健康连接、关播和停机。普通 `go list` 确认测试代理和可控时钟装配未进入产品 |

### Windows 回环演练

以下取同一轮专项复验 `finalrecovery.log`。前两项各启动 Go 后台及三个独立 Windows 客户端进程，B 的进程始终保留。耗时从控制操作开始算到 A、C 收到最终名单，包含 B 的重连。其余时间为各测试用例的实际运行耗时。

| 条件 | B 的恢复结果 | 授权与控制 | 实测 |
| --- | --- | --- | --- |
| 真实短断，B 原先在麦 | 第一次恢复成功，补发 7 至 10 共 4 条 | W1 换发一次至第 2 代，C 接替麦位。B 再申请得到 `MIC_FULL`，C 下麦后 A 可关播 | 727.0 毫秒 |
| 原连接仍在 | 第一次接管成功，补发 6 至 7 共 2 条 | W1 换发一次至第 2 代，A、C 看到人数先减后增，审批和关播通过 | 297.9 毫秒 |
| 测试后台业务时钟加 12 秒 | 补发 5 至 6 共 2 条 | 新申请一次，W2 第 1 代 | 0.61 秒 |
| 业务时钟加 35 秒 | 完整快照一次，序号 6 | 新申请一次，W2 第 1 代 | 0.64 秒 |
| 业务时钟加 60 秒 | `REAUTH_REQUIRED`，无补发和快照 | 无新授权，未自动提交普通登录 | 0.46 秒 |
| 同场重连，随后断线换场 | L1 补发 5 至 6 共 2 条，L2 快照一次，序号 11 | L1 总赞、B 的贡献、热度均为 1。切场后 W2 第 1 代，L2 总赞 0，B 未上榜 | 1.76 秒 |

长断只推进测试后台业务时钟，网络和心跳仍用真实时间。演练使用模拟媒体，未验证公网、真实音视频、跨后台或重启续接。健康端耗时是本机样本。故障场景按用例分别注入，未做所有故障同时持续发生的压力测试。

### 构建与回归

按 [README](../../../../README.md#构建与测试) 设置工具路径和进程测试变量。独立 PostgreSQL 和 Redis 实例在验证后已停止。竞态检测在当前终端指定 MinGW 的 `CC=gcc`、`CXX=g++`，未改系统默认编译器。构建依赖时的 MinGW 运行库警告未阻断编译或测试。

| 命令或复验入口 | 技术结果 |
| --- | --- |
| `go test -count=1 -tags interop ./server/internal/signaling ./server/internal/room ./server/internal/gateway`，`cmake --build client/build` 和 CTest | 变更前 Go 基线通过，CTest 88/88 |
| [Go 类型生成](../../../../README.md#重生成-go-类型)，`cmake --build client/build -j 6`，`cmake --build client/build --target signaling_interop -j 6` | protoc 33.4、protoc-gen-go v1.36.12。再次生成后 Go 文件摘要未变，C++ 由 CMake 生成。Windows 客户端与互通工具均构建通过 |
| `go build ./...`、`go build -o ./out/livemesh.exe ./server`、`go test -count=1 ./...`、`go vet ./...`、`go vet -tags 'sessiontest,cachetest,dbtest,interop' ./...` | 均通过 |
| `go test -race -count=3 -timeout 90s ./server/internal/gateway ./server/internal/room ./server/internal/interaction ./server/internal/signaling` | 补充回房写阻塞和延迟进房断言后，4 个包各 3 轮通过，网关用时 17.965 秒，见 `sequenceall.log` |
| `ctest --test-dir client/build --no-tests=error --output-on-failure` | 95/95，2.40 秒，见 `ctest.log` |
| `go test -tags interop -count=1 -v -run '^TestInterop' ./server/internal/signaling` | 8/8，1.273 秒 |
| `go test -tags 'dbtest,cachetest' -count=1 -timeout 180s ./server/...` | 通过，房间查询包 30.100 秒 |
| `go test -count=1 -tags sessiontest -timeout 240s -v ./server`，`go test -count=1 -tags 'sessiontest,cachetest' -timeout 360s -v ./server` | 分别通过 36 项、49 项，耗时 123.024 秒、267.465 秒 |
| `go test -count=1 -tags 'sessiontest,cachetest,dbtest,interop' -timeout 420s -v ./server/...` | 首轮 271 个顶层测试通过。修正准备开播基线并加入重启测试后，273 个顶层测试通过，0 失败、0 跳过，进程测试包 235.726 秒，见 `allfinal.log`。随后只补充网关测试断言，以上述标签复跑 `./server/internal/gateway`，66 项全过，5.316 秒，见 `lastgateway.log` |

各轮覆盖有重叠，不累加用例数。客户端和后台须同步升级。本轮实现见 `9d9264c`。
