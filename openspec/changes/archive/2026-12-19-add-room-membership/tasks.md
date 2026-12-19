# Tasks

**2026-12-19 开发者已验收（Accepted）。** [查看验证记录](#验证记录) 每项可自动验证的行为先写对应测试，实际观察到预期原因的失败后再最小实现，重构并回归。已有行为首次即通过时记录证据。每项记录[场景编号](specs/room-membership/spec.md)、测试名、首次观察、命令和结果。新增目录、文件和职责变化当步维护各级 AGENTS.md。

## 1. 建立第一条在线进房路径

- [x] 1.1 AC-01、AC-20 先扩展 Go 和 C++ 描述符断言，验证现有类型缺少名单、离房与推送字段，再按[字段表](design.md#3-在-v1-上区分离线样例在线请求和推送)更新定义和生成物。核对 10、11、20 至 24 未移号，12、100 仍未知，重生成 Go 文件无差异，复跑 M0 八个场景。
- [x] 1.2 AC-01 测试已认证观众在空房首次加入，先在回环确认现有网关无法返回在线 `Joined`，再接入单房间 Actor。断言标题、本人身份、昵称、观众角色、版本 1 和三个关联字段，未入房 A 无通知。
- [x] 1.3 AC-02、AC-03 逐例验证未认证、会话缺失或串用、请求 ID 缺失、房间号为零与房间不存在。补齐进退房路由和拒绝顺序，对照错误码、断开或保留连接、正确房间成员数及保活结果。复跑 M1.1 认证前拒绝测试。
- [x] 1.4 AC-01、AC-14、AC-20 先用受控回复驱动 C++ 在线进房、关联和名单校验，逐项覆盖缺本人、重复用户、空标识、非法角色、双主播、无名单和版本零。验证错误名单不会交付，离线响应仍按原约定解码。
- [x] 1.5 AC-01 在真实客户端接入可取消输入、结构化结果和控制台显示，先复现无法输入进房命令，再验证管道输入 `join 1001 小林`。更新 README 首次进房示例，重跑登录后退出和四轮心跳。

## 2. 双人同房与名单同步

- [x] 2.1 AC-04、AC-05 用同名、伪造身份扩展、空昵称、64 和 65 字节、中文与控制字符分别驱动身份和显示规则。核对两名用户的稳定标识与角色，拒绝不改变版本。记录昵称和角色规则。
- [x] 2.2 AC-06 先复现空闲成员收不到变化，再将网关收发拆分为每连接有界队列及单写入者。验证同一连接的回复和推送顺序，重测拒绝回复先发出再关闭、写失败与停机。更新网关职责说明。
- [x] 2.3 AC-06、AC-15 接入完整名单推送。启动一个后台和两个真实 Windows 客户端，以 READY 和已登录结果同步，测试 B 先入、A 后入，两端无需刷新即显示相同版本、人数与角色。更新 README 双窗口操作步骤并复查中文输入输出。
- [x] 2.4 AC-07 重复发送不同请求 ID、不同合法昵称的加入，确认本人收到最新关联回复且原昵称、版本和人数不变。用可观察的发送队列断言另一人无新增通知。
- [x] 2.5 AC-08 以同步屏障争用空房，验证两种加入顺序，先入者收到的版本严格递增，最终名单一致。通过 `go test -race -count=100 ./internal/room` 检查并发，记录实际次数。
- [x] 2.6 AC-14、AC-15、AC-19 以可控时钟和受控对端分别注入回复错配、旧快照、交错 Pong、连续输入和无回复。验证 5 秒前后行为、操作提示、关联不串用和超时断开。更新错误码及重新登录说明。

## 3. 主动离房和异常回收

- [x] 3.1 AC-09、AC-10 用真实进程验证主播退房、重复退房、最后一人退出及原会话再次加入。核对退出者清空界面、留房者角色不变、在房人数与在线人数分离、空房后版本延续。补全 `leave 1001` 与 `quit` 的演示。
- [x] 3.2 AC-11、AC-13 依次测试正常关闭、强制终止测试客户端、注入写回失败、迟到清理和过期命令。验证旧成员只移除一次、重新登录未自动进房、新会话仍可操作。补测主动离房后立即断开。
- [x] 3.3 AC-12 分别阻断 Ping 和 Pong，用可控时钟验证业务消息不能延长 15 秒期限，回环验证另一用户仍在线且看到新的成员数。核对超时和普通离房的诊断区别。
- [x] 3.4 AC-16、AC-18 注入写阻塞、写队列满和房间队列满，按场景分别验证断开慢连接、`ROOM_BUSY` 不入队及恢复后可重试。核对清理消息可达，后台在 5 秒内停止且三项计数归零。
- [x] 3.5 AC-17 捕获两端结构化结果，自动核对加入、重复加入、被拒、离房和断开后的版本与计数。扫描原始输入、凭据及完整会话 ID，检查对方收到的消息无越权字段。更新 README 脱敏样例与架构现状。

## 4. 全链路回归与交付核对

- [x] 4.1 运行 `go mod verify`、`go build ./...`、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./...` 以及 Linux amd64 交叉构建。按 README 从空目录配置 MinGW、构建客户端并运行 `ctest --test-dir client/build --no-tests=error --output-on-failure`。逐名对照现有 27 项和新增用例。
- [x] 4.2 重放 README 中的 `interop` 和 `sessiontest` 测试。将新增房间进程测试纳入显式 `sessiontest`，普通单测继续独立运行。检查原有八项互通、七组会话、两人同房及重登结果，缺任一程序须明确失败。
- [x] 4.3 按 [AC-01 至 AC-20](specs/room-membership/spec.md) 汇总自动化与双窗口人工检查证据。核对旧拒绝路径、客户端心跳专用分发和传输层直接输出已移除。复核协议生成物、索引、路线图、未验证项和本地差异，运行项目本地 OpenSpec 的 `validate --all --strict` 与 `git diff --check`。

## Workflow follow-up

- 2026-12-19 开发者明确验收 M1.2 的 7 项要求、20 个场景。验收覆盖本机房间成员管理，不包含媒体联调。
- 7 项要求、20 个场景已同步为[正式规格](../../../specs/room-membership/spec.md)，原会话与离线规格保持不变。
- 开发者已授权将本阶段提交至本地 Git，未授权推送。

## 验证记录

2026-12-19，基线 `ec86b20`，Windows x64，Go 后台与 MinGW Debug 客户端。**20 个场景均有通过的自动化证据。开发者已验收。** [演示步骤](../../../../README.md#进入预置房间) · [验收条件](specs/room-membership/spec.md) · [设计](design.md)

### 首次观察与修复

| 路径 | 初次运行 | 实现与复测 |
| --- | --- | --- |
| 协议 | Go 的 `TestSignalingContract` 发现 Joined 字段数错误，C++ 的 `Signaling.PayloadContract` 只找到 7 个分支，预期 10 个 | 扩充 v1、重生成两端类型。原分支未移号，12 和 100 仍未知。两个契约测试与全部离线互通场景通过 |
| 在线准入 | `TestRoomFirstAC01`、`TestRoomAccessAC02AC03`、`TestDisplayAC04AC05` 初次收到 EOF | 接入身份校验和房间协程后通过。原认证前拒绝与错误会话测试继续通过 |
| 客户端 | 合法在线名单未通过解码，7 个 Room 测试均失败。两个已登录的产品进程等待 JOINED 超时 | 分离输入、传输和会话逻辑后两个进程都收到 JOINED。此时 B 继续等待 SNAPSHOT 直至超时 |
| 有序投递与回收 | `TestRoomPushAC06AC07AC09AC10` 与写失败回收测试等不到通知。停机测试缺少成员计数 | 房间按顺序投递，网关每连接串行写入，最后等待清理。两端观察到版本 2 和后续变更，停机三项计数归零 |

补充验证中，退休会话隔离、可控时钟、队列阻塞及受控对端测试在具备对应接口后首次行为运行即通过。编译期缺接口的报错不计作行为失败。

### 场景与证据

下表中的用例分布在 [网关](../../../../server/internal/gateway/)、[房间](../../../../server/internal/room/actor_test.go)、[Windows 单测](../../../../client/tests/room_test.cpp)、[信令单测](../../../../client/tests/signaling_test.cpp)和[进程测试](../../../../server/room_test.go)。双客户端用例名为 `TestRoomConsoleAC01AC06AC07AC09AC10AC11AC17`，受控对端用例名为 `TestRoomPeerAC14AC15AC18AC19`。

| 场景 | 代表测试 | 观察结果 |
| --- | --- | --- |
| AC-01 | `TestRoomFirstAC01`、`Room.FirstViewerAC01`、双客户端 | B 先入 1001，版本 1，只有观众小林，标题「晚间直播」。请求、会话和房间均匹配。A 只收到自己的心跳回复 |
| AC-02 | `TestRoomAccessAC02AC03`、`TestRejectedAC02AC03` | 未认证和会话缺失或串用分别收到 UNAUTHENTICATED 和 INVALID_SESSION 后断开，A 不受影响 |
| AC-03 | `TestInvalidRoomEnvelopeAC03`、`TestRoomAccessAC02AC03` | 空请求号或房间零以 INVALID_ENVELOPE 关闭。1002 返回 ROOM_NOT_FOUND，原连接仍可操作 1001 |
| AC-04 | `TestDisplayAC04AC05` | 同名和伪造扩展不能改变 A 主播、B 观众的归属 |
| AC-05 | `TestDisplayAC04AC05` | 空名回填 B，64 个 UTF-8 字节完整保留。65 字节、换行、转义控制字符和分隔符均被拒绝，不增加版本 |
| AC-06 | `TestRoomPushAC06AC07AC09AC10`、双客户端 | A 后入，B 空闲时收到版本 2，两边名单内容一致。推送带 B 自己的会话 |
| AC-07 | `TestJoinOrderAC07AC08`、双客户端 | B 换请求号再次加入仍显示小林。观察投递记录，A 无重复通知 |
| AC-08 | `TestJoinOrderAC07AC08` | 分别验证 A 先、B 先和同步起跑。先加入者依次收到版本 1 回复、版本 2 推送，后加入者直接看到版本 2 |
| AC-09 | `TestRoomPushAC06AC07AC09AC10`、双客户端 | A 离房后保留心跳，B 仍是观众，版本 3。后台记录两个会话、一位成员 |
| AC-10 | 同上 | 再退仍为版本 3，B 离房到版本 4，A 原会话重进到版本 5，仍为主播 |
| AC-11 | `TestRoomWriteFailureAC11AC13`、双客户端 | 模拟 Joined 写失败、强制结束 B、重登及正常退出。A 看到 B 移除，B 重新登录后须再次进房。主动离房后立即断开不产生第二次移除 |
| AC-12 | `TestRoomTimeoutAC12`、`TestRoomIsolationAC12AC16`、`Room.NoRoomKeepaliveAC12` | 回环中 B 停发 Ping，约 10 秒时再进房，15 秒仍超时。A 收到一人名单后能离房。虚拟时钟下第 14 秒的房间流量不能延长任一端的 15 秒期限 |
| AC-13 | `TestRetiredPeerAC13`、`TestRoomWriteFailureAC11AC13` | 重放旧连接清理与过期进退房请求，新会话的成员、心跳及退出操作正常 |
| AC-14 | `Room.WrongReplyAC14`、`Room.SnapshotsAC14AC15AC20`、受控对端 | 请求、会话、方向或房间错配触发 CORRELATION_MISMATCH。相同或更低版本的有效快照不重复显示 |
| AC-15 | `Room.HeartbeatInterleavingAC15`、`Room.SnapshotsAC14AC15AC20`、受控对端 | 两种先后顺序均能完成对应请求，离房后迟到的快照被忽略。空闲终端继续推送和保活 |
| AC-16 | `TestRoomIsolationAC12AC16`、`TestStopAC15` | 单次写阻塞 2 秒、16 条待发积压后再投递分别触发 WRITE_FAILED、SLOW_CONSUMER。正常一侧仍能心跳。阻塞中取消与回环停机均在 5 秒内，连接、会话和成员均为零 |
| AC-17 | 双客户端、`TestRedactionAC16`、`TestRoomPushAC06AC07AC09AC10` | 按连接、请求、结果、房间、版本和人数断言 JSON，检查日志无测试凭据、完整会话和昵称正文。公开名单无双方会话 ID 或凭据 |
| AC-18 | `TestBusyAC18`、`Room.RejectionAC18`、受控对端 | 缩小并填满普通队列，拒绝进退房，保留清理通道。ROOM_BUSY 后用新请求重试成功，只生效一次 |
| AC-19 | `Room.DeadlineAC19`、受控对端 | 连续输入得到 ROOM_REQUEST_PENDING，未发送第二条命令。即使有 Pong，满 5 秒仍以 ROOM_REQUEST_TIMEOUT 退出 |
| AC-20 | `Signaling.OnlineRosterAC01AC20`、`Room.SnapshotsAC14AC15AC20` | 缺名单、版本零、标识空或重复、缺本人、角色非法、双主播均拒绝交付。原离线 Joined 可读 |

### 回归命令和结果

- Go 通过 `go mod verify`、`go mod tidy -diff`、`go build ./...`、`go vet ./...`、`go vet -tags 'interop,sessiontest' ./...`、`go test -count=1 ./...` 和 `go test -race -count=1 ./...`。设置 `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` 后全部包及后台入口交叉构建通过，未在 Linux 实机运行。
- `go test -race -count=100 ./internal/room` 连续 100 轮通过。网关另跑 `go test -race -count=10 -timeout 90s ./internal/gateway`，10 轮通过。
- 按 [README 构建步骤](../../../../README.md#构建与测试)在空目录 `test-results/_rooms-20261219/fresh` 配置 MinGW、Ninja 和 Debug，构建并执行 CTest。常用目录另跑 `cmake --build client/build`、`ctest --test-dir client/build --no-tests=error --output-on-failure`。两处均为 **35/35**，逐名核对原 27 项全部保留，新增 7 项 Room 和 1 项 Signaling。
- 重新生成 [Go 文件](../../../../generated/go/client/v1/signaling.pb.go)前后 SHA-256 相同。按 [README 互通步骤](../../../../README.md#单独运行离线互通测试)设置辅助程序后，`go test -tags interop -count=1 -v -run '^TestInterop' ./internal/signaling` 通过 **8/8**。
- 按 [README 进程步骤](../../../../README.md#自动验证本机会话)设置两个可执行文件后，`go test -tags sessiontest -count=1 -timeout 120s -v ./cmd/livemesh` 和增加 `-race` 的同一组测试均通过 **10/10**，含原 7 组和新增 3 组。依次清空辅助程序、客户端或后台路径，相关显式测试均按预期非零退出，指出缺少的环境变量。
- 双控制台另测使用同一后台和两个独立 Windows 控制台进程，通过 `WriteConsoleInputW` 输入并通过 `ReadConsoleOutputCharacterW` 读取实际控制台缓冲区。按 [README 双窗口步骤](../../../../README.md#双窗口核对)核对中文、版本 1 至 5、重复操作、错误提示、退出和最终计数。窗口在后台隐藏。**此项由自动化完成，未代替开发者人工验收。** 输入法候选、字体和肉眼观感尚未确认。
- 自审确认已认证进退房进入房间路由，原登录后仅处理心跳的分发已替换，WinHTTP 不直接打印业务结果。RTP 目录和实现保持独立，未引入旧名称别名或兼容分支。只验证本机回环、两个预置身份和单进程内存房间，未验证生产鉴权、跨实例恢复、压力容量或真实媒体。
- 本地 `.agents/node_modules/.bin/openspec.cmd validate --all --strict` 通过全部 3 项，`git diff --check` 通过。另行检查未跟踪文件的行尾空白、目录索引、场景与任务覆盖以及文档相对链接，未发现缺项。
- 本机临时记录位于 Git 忽略的 `test-results/_rooms-20261219/`。可查 `windows-dual.log`、`sessiontest.log`、`session-race.log`、`fresh-ctest.log`、`final-ctest.log` 和各阶段首次失败记录。
