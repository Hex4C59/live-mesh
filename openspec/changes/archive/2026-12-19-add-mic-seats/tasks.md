# Tasks

**2026-12-19 · Accepted 本机模拟范围已验收。** 场景来自[麦位](specs/mic-seats/spec.md)、[成员](specs/room-membership/spec.md)与[场次](specs/live-lifecycle/spec.md)，取舍见[设计](design.md)。每项按所列编号逐个验证。新行为先运行测试核对红灯，再做最小实现使之变绿，随后重构并回归。已通过的原行为记录基线，禁止人为制造失败。每步记录测试名、原因、命令及结果，随改动维护对应目录的 AGENTS.md。

## 1. 身份配置与共享消息

- [x] 1.1 AC-25、AC-04、AC-05 先用启动与网关测试覆盖 C 未设置、有效、显式空值和重复凭据。迁移全部构造调用点，回归同名、昵称边界、三人角色与重复登录。更新 README 的可选身份说明，核对旧签名无残留。
- [x] 1.2 AC-01、AC-12、AC-21、AC-26 以双端编解码样例逐种驱动命令、回复、私有通知与公开快照。修改 v1 并重新生成两端类型，验证错误方向、无效决定、缺失关联、空接入及原字段编号。更新协议清单并核对实际生成结果。
- [x] 1.3 AC-03、AC-30、AC-31 先测模拟器默认无能力、显式开启、无效模式与两种地址格式，再落实能力声明和独立模式配置。回归原双窗口配置并补齐启动参数文档。

## 2. 申请、审批与幂等

- [x] 2.1 AC-02、AC-03 先在房间与网关层逐例断言不合资格、无 RTC 被拒且授权调用为零，再实现申请准入，回归普通观看和身份隔离。
- [x] 2.2 AC-01 先验证申请人收到回执、仅主播收到审批通知，再实现待批记录和定向投递，复查第三连接无申请、麦位仍空。
- [x] 2.3 AC-06、AC-07 以拒绝、撤回、重复决定、错误场次和越权的失败用例驱动终止与权限检查，回归重新申请获得新编号和越权无副作用。
- [x] 2.4 AC-08 用可控时钟先验证满 30 秒自动到期，再实现最近期限唤醒与到点优先。回归截止前、同刻、截止后及房间空闲时的审批结果。
- [x] 2.5 AC-09 先重放申请和审批，再统一会话请求记录与参数冲突校验。回归开关播重复请求，核对无重复通知，更新审批流程说明。

## 3. 竞争、模拟授权与接入隔离

- [x] 3.1 AC-10、AC-11 先用同一主播连接的两份审批在房间层并发竞争，挂起首份授权并对调顺序。实现重验和原子预占，回归仅一次授权、能力变化、满席不排队和两人继续观看。
- [x] 3.2 AC-28、AC-22 先制造媒体队列容量不足，再统一计算授权和清理预留。回归观看换发、已受理撤权、关播、普通命令拥塞与停机，验证未受理申请不补发。
- [x] 3.3 AC-12、AC-23、AC-27 先检查授权确认前后的各连接收包及待发接入。实现匹配确认、按用途失效和一次私发，迁移原发布、观看和网关写队列调用。回归重复成功、慢连接与凭据脱敏。
- [x] 3.4 AC-13 先模拟拒绝并检查无公开变化，再实现释放预占和私发原因。回归另一观众须重新申请且能获批。
- [x] 3.5 AC-14 先在 5 秒边界注入成功和无响应，再实现超时终止、在途撤权和迟到隔离。回归不交付旧接入、不误占新席，更新模拟故障和期限说明。

## 4. 下麦、断线、关播与核对

- [x] 4.1 AC-15、AC-09、AC-27 先验证本人下麦与主播移除，再统一预占和在麦释放。重放原请求，核对空席广播、撤权次数、已排队的观看接入及旧申请无法移除新嘉宾。
- [x] 4.2 AC-16 先让 B 断开并让 C 在 10 秒内获批，再实现麦位清理与观看恢复分离。回归主动离房、正常退出、异常断线、换发前后、到期、旧连接清理和 B 必须重新申请。
- [x] 4.3 AC-17 先测主播暂离时各阶段结果，再实现申请取消、暂停新申请和重进私发管理记录。回归活动场次保留、自行下麦和 A 恢复管理。
- [x] 4.4 AC-18 先测重复关播、立即重开及跨场乱序，再将未结束的连麦纳入原整场撤权。回归整场调用一次且旧操作不能影响新场、旧的个人撤权仍独立可查。
- [x] 4.5 AC-19、AC-20 以个人和整场撤权成功、拒绝、超时、迟到和越权查询分别驱动结果记录与查询。回归历史无接入、旧查询不覆盖现状。更新撤权与断线说明。

## 5. Windows 会话与控制台

- [x] 5.1 AC-01、AC-06、AC-09、AC-15、AC-20 先测命令解析与回执关联，再接入申请、同意、拒绝、退出和查询。回归审批期间可继续发命令，重复结果不重复提示，查询只显示历史。
- [x] 5.2 AC-12、AC-17、AC-21 先测中途进房的三种首份视图和主播重进，再实现快照、私发与独立版本更新。回归离房清空、广播乱序、跨场重放和名单版本独立。
- [x] 5.3 AC-23、AC-24、AC-26、AC-30 先测错配、空接入、伪造推送和心跳交错，再实现严格校验与可读错误。回归 5 秒命令超时、15 秒保活、脱敏与慢连接。更新命令帮助，按 README 逐条复现。

## 6. M1 联合验证与交付

- [x] 6.1 AC-10、AC-16、AC-18、AC-23、AC-29 把 A、B、C 真实进程演示加入会话测试。用两套模拟地址跑通登录至重开和断开，核对申请号、收件人、满席、换人、断线重入与脱敏。记录三窗口人工复验步骤和可见输出。
- [x] 6.2 AC-03、AC-13、AC-14、AC-19、AC-22、AC-27、AC-28、AC-30 用真实进程验证无 RTC、拒绝与延迟。结合可控时钟和网关注入分别核对迟到、队列压力、慢写及 5 秒停机，分层列明证据和未覆盖项。
- [x] 6.3 AC-24、AC-31 从根目录运行 `go build ./...`、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./...`。按 README 从空目录配置及在常用构建目录执行 `cmake --build client/build`、`ctest --test-dir client/build --no-tests=error --output-on-failure`，两处均构建并运行测试，核对原 50 个用例和新增项目。
- [x] 6.4 AC-24、AC-29、AC-30、AC-31 先运行 `go build -o ./out/livemesh.exe ./server`，按 README 设置后台、客户端和互通助手的路径，持续读取各进程输出。运行 `go test -tags interop -count=1 -v -run '^TestInterop' ./server/internal/signaling` 与 `go test -tags sessiontest -count=1 -timeout 180s -v ./server`，逐名核对原 8 个互通、17 个进程场景和新增用例，无漏跑。
- [x] 6.5 AC-01 至 AC-31 自审全部差异与目录索引，检索旧双凭据构造、单个失效标记和重复容量判断。核对迁移、无兼容别名、无跨项目依赖。运行 `git diff --check`、项目本地 OpenSpec 严格校验，按编号汇总证据并更新路线图，标出模拟边界和未验证项。

## Workflow follow-up

- 技术检查全部通过后仅记录 Verified，保留本地改动，交开发者复核三窗口演示与 M1 联合验证记录。
- 开发者明确验收后才记录 Accepted，同步正式规格并归档。未获额外授权不提交或推送。

## 验证记录

2026-12-19 · 技术验证范围为本机房间 1001、一个 Go 后台与 Windows 客户端，模拟授权和撤权。原始命令日志在 Git 忽略的 `test-results/_mic-20261219/`。以下编号均指本变更。纯回归用例保持原断言。

### 按场景核对

| 场景 | 初次检查与修正 | 通过证据 |
| --- | --- | --- |
| AC-04、AC-05、AC-25 | 空值和重复的 C 凭据仍能启动。配置改为校验所有预置身份，未配置 C 时原双身份仍可用 | `TestMicStartupAC25`、`TestMicIdentitiesAC25`、`TestDisplayAC04AC05` 验证启动、同名、角色、三人同时在房及 C 的重复登录 |
| AC-01、AC-02、AC-03 | Go 缺少麦位载荷，C++ 只有 19 个分支，在线请求返回 UNEXPECTED_PAYLOAD。控制台曾只打印帮助 | `TestSignalingContract`、`Signaling.PayloadContract` 核对 27 个分支。另见 `TestMicApplyAC01`、`TestMicEligibilityAC02AC03`、`TestMicCommandAC03`。默认无 RTC 时拒绝且观看有效 |
| AC-06、AC-07、AC-08、AC-09 | 原先不能拒绝或撤回，空闲时未到期，重放没有原回执。用同一计时器与会话请求记录处理 | `TestMicDecisionAC06AC07`、`TestMicExpiryAC08`、`TestMicReplayAC09`、`TestMicLeaveAC09AC15`。覆盖改参、重复决定、重放退出与同刻到期 |
| AC-10、AC-11、AC-28 | 同意命令未处理，未为清理预留容量。房间串行复核、预占后投递 | `TestMicLastSeatAC10AC11`、`TestMicEligibilityChangesAC02AC08AC11`、`TestMicReserveCapacityAC28`。单主播并发及两种受理顺序均只发一次授权。覆盖观看被拒、离开、能力变化、截止前 1 纳秒、容量不足 |
| AC-12、AC-13、AC-14 | 首次确认未生效，模拟拒绝后卡位，超时未撤权。增加匹配确认、释放与超时清理 | `TestMicConfirmAC12AC21AC23`、`TestMicDeniedAC13`、`TestMicDeadlineAC14`、`TestMockMicAC12AC13AC14AC19`。错场、空值和重复确认不产生额外交付，5 秒边界先过期 |
| AC-15、AC-16、AC-17 | 移除被拒、断线后无法重新申请、主播暂离处理不完整。分开处理普通观看与麦位 | `TestMicDeliveryAC15AC27`、`TestMicDisconnectAC16`、`TestMicHostAwayAC17` 和三客户端实测。B 断开后 C 可立即上麦，B 仅恢复观看 |
| AC-18、AC-19、AC-20 | 重开仍有旧席位，缺少按申请查询。整场结束复用 S1，个人清理独立跟踪 | `TestMicStopAC18`、`TestMicHistoryAC19AC20`、`TestMicOldResultsAC18AC20`。旧授权晚到、个人成功、整场拒绝及旧移除都不能影响新嘉宾。超时未决可补全，明确失败不被覆盖 |
| AC-21、AC-23、AC-26 | 首版缺少席位视图，进一步复现了未知角色、非法原因、错误场次和错误申请人被接受。加入名单与回执核对 | `MicTest.SeatAC17AC21`、`InvalidAC23AC26`、`InvalidPublicOrPrivateAC21AC23AC26`、`ReceiptOwnerAC26`、`StaleCommandAC26`、`TestMicDirectionAC26`。公开消息不含申请号，连麦接入只交付获准者 |
| AC-22、AC-27、AC-30 | 排队接入需按用途失效。模拟套接字在满缓冲时曾不响应超时，已修正测试替身 | `TestMicTransportAC23AC27AC30`、`TestLiveSlowViewerAC22`、`TestLiveReservedStopAC22`、`TestMockShutdownAC22`。覆盖积压、慢写、观看仍有效、保活 15 秒断开、关播及停机 |
| AC-24、AC-29、AC-31 | 核对原用例清单，同批升级 v1。双窗口和三窗口分别验证 | `TestMicThreeWindowsAC10AC16AC18AC23AC29`、`TestMicFaultsAC13AC14AC19AC30` 及下方全量结果 |

### 工程回归

| 实际检查 | 结果 |
| --- | --- |
| 重生成 Go 类型，比较前后文件哈希。运行 `go mod verify`、`go mod tidy -diff`、`go build ./...`、`go vet ./...`、`go vet -tags 'interop,sessiontest' ./...` | 通过，无模块差异，生成结果一致 |
| `go test -count=1 ./...`、`go test -race -count=1 ./...`、`go test -race -count=50 -timeout 60s -run 'Mic' ./server/internal/...` | 通过。首次竞态检查发现测试收包记录读写未同步，改为加锁读写并复制记录后复验通过 |
| `cmake --build client/build -j 5`、`ctest --test-dir client/build --no-tests=error --output-on-failure`。另用 Ninja、MinGW、Debug 从空目录配置 `test-results/_mic-20261219/fresh` 并执行相同检查 | 两处均 61/61，逐名保留原 50 项，新增 1 项信令和 10 项会话麦位测试 |
| 使用两处生成的互通助手分别执行 `go test -tags interop -count=1 -v -run '^TestInterop' ./server/internal/signaling` | 两次均 8/8。离线范围仍是 M0 的进房消息，麦位跨语言行为由在线进程测试覆盖 |
| `go build -o ./out/livemesh.exe ./server` 后运行 `go test -tags sessiontest -count=1 -timeout 180s -parallel 12 -v ./server`，再用新目录客户端和 `go test -race -tags sessiontest -count=1 -parallel 10 -timeout 180s -v ./server` | 两次均 21/21。逐名核对原 17 项及新增 4 项。第二次竞态检测覆盖 Go 测试进程，产品子进程使用常规构建 |

### 自审

AC-01 至 AC-31 已对应到实现和验证。核对所有工作区文件，未保留旧双凭据构造和单一接入失效入口。发布、观看与连麦按用途取消待发接入，观看和连麦共用一处剩余任务容量计算。`git diff --check`、未跟踪文件空白检查、目录索引与本地链接检查通过。项目本地 OpenSpec `validate --all --strict` 通过 6 项。无跨项目源码或构建依赖。

### M1 联合演示

按 [README 的演示步骤](../../../../README.md#模拟嘉宾麦位)可人工复验。真实进程用两套模拟地址执行登录、进房、准备、开播、自动观看、审批、换人、下麦、关播、重开和断开。B 异常退出后 C 接替，B 再进房拿到 W1 第 2 代，重新上麦收到 MIC_FULL。进程故障模式覆盖无 RTC、拒绝与超时。并发审批、精确期限、旧回调和队列耗尽由可控房间及网关测试覆盖。

另用 3 个独立且隐藏的 Windows 控制台，向各自输入缓冲写入按键，读取屏幕核对中文昵称、身份及以下结果。A 重进后取得 Q3 管理信息，成功移除 C。随后拒绝 B 的 Q4，关闭 L1 并启动 L2。屏幕与后台日志未出现模拟接入值，停机后连接、会话、成员均为零。见 `windows-three.log`。

```text
MOCK_MIC Q1 L1 RESERVED
MOCK_SEAT L1 guest=B
MOCK_MIC Q2 L1 ENDED user=C MIC_FULL
REJECTED MIC_NOT_FOUND
MOCK_SEAT L1 guest=empty revision=3
MOCK_SEAT L1 guest=C revision=4
MOCK_MIC Q3 L1 ENDED user=C REMOVED
```

本次仅确认本机业务决策。没有连接外部 RTC 或 StreamRelay，未验证真实媒体凭据、采集、传输、播放、断流、容量与重启恢复。旧客户端不能识别新推送，须同批更新后台与客户端。

## 开发者验收

**2026-12-19 · Accepted**　开发者已验收 M1.5 本机模拟麦位及 M1 本机业务联合演示。26 项任务完成，覆盖 31 个场景。已同步[嘉宾麦位](../../../specs/mic-seats/spec.md)、[房间成员](../../../specs/room-membership/spec.md)和[场次消息可见范围](../../../specs/live-lifecycle/spec.md)。真实 RTC 连麦和媒体联调需单独验收。
