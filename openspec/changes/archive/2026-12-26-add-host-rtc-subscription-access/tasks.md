# Tasks: 主播 RTC 订阅凭据交付与隔离（C4.2 前置）

## 1. 协议字段与生成代码（AC-149、AC-152）

- [x] 1.1 在 `shared/protobuf/client/v1/signaling.proto` 的 `MicUpdated` 增加 `string subscribe_access = 4` 并更新注释
- [x] 1.2 按 `README.md#重生成-go-类型` 重新生成 `generated/go/client/v1/signaling.pb.go`，核对 Go 与 C++ 构建均识别新字段

## 2. 适配器票据拆分（AC-149、AC-150、AC-132 修订）

- [x] 2.1 先写失败测试：扩展 `server/internal/adapters/streamrelay_rtc_test.go` 的接入解析，断言 `RequestMic` 的 `Access` 仅含 `publish_url`、`SubscribeAccess` 仅含 `listen_url` 且两枚票据不同；运行 `go test ./server/internal/adapters/ -run StreamRelay -count=1` 确认失败原因（现行 `Access` 仍含 `listen_url`、无 `SubscribeAccess`）
- [x] 2.2 在 `room.MediaEvent` 增加 `SubscribeAccess`，修改 `processRequestMic` 只向 `Access` 写入 `publish_url`、向 `SubscribeAccess` 写入 `listen_url`，回归 2.1 与 `AC-133`、`AC-136`–`AC-140` 通过
- [x] 2.3 更新 `streamrelay_revoke_retry_test.go` 中解析两枚票据的辅助函数，验证 `RevokeMic`/`RevokeLive` 仍撤销发布票与主播订阅票并重试

## 3. 房间私发与结束清理（AC-149、AC-150、AC-151、AC-12 修订）

- [x] 3.1 先写失败测试：在 `server/internal/room/mic_test.go` 覆盖麦位确认时申请人只收 `Access`、主播只收 `SubscribeAccess`、其他成员无接入；`mock` 下主播仅收状态；运行确认失败原因
- [x] 3.2 修改 `notifyMic` 签名与调用点：授权确认向主播投递 `SubscribeAccess`，任一接入值非空时建立 `speaking` 投递失效通道；回归 3.1 通过
- [x] 3.3 先写失败测试：覆盖下麦、移除、离房、失去观看资格与关播结束路径取消未投递的主播接入，以及主播离房重进不重放 `subscribe_access`/`access`；运行确认失败原因并实现（`endMic`/`leaveMicAsync` 失效主播 `speaking` 投递）通过
- [x] 3.4 核对 `mock` 与既有 `AC-131`、`AC-133`、`AC-134`、`AC-63` 回归

## 4. 客户端会话校验与交付（AC-152）

- [x] 4.1 先写失败测试：在 `client/tests/mic_test.cpp` 覆盖主播收到合法 `ACTIVE` `subscribe_access` 交付一次、主播收到非空 `access`/非 `ACTIVE`/席位不匹配拒绝、观众收到 `subscribe_access` 拒绝、`access` 仅在私发更新时非空；运行 `ctest` 确认失败原因
- [x] 4.2 扩展 `session::Mic` 与 `MicUpdate` 解析/校验/交付，回归 4.1 与既有客户端用例通过

## 5. 双项目联调、文档与全量回归（AC-153、AC-135 修订）

- [x] 5.1 更新 `server/acceptance/media/rtc_streamrelay_it_test.go` 与 `rtc_revoke_retry_it_test.go`：申请人 `publish_url` 发送 RTP、主播 `subscribe_access.listen_url` 订阅，下麦/关播后重放两枚旧票据均 `HELLO_DENIED`
- [x] 5.2 运行 `go build ./...`、`go vet ./...`、`go test ./...` 与客户端 `cmake --build client/build`、`ctest --test-dir client/build --output-on-failure` 零回归；运行 `rtc_it` 真实联调并记录双方版本与脱敏证据
- [x] 5.3 同步 `README.md`、`ARCHITECTURE.md`、`server/internal/adapters/AGENTS.md`、`server/internal/room/AGENTS.md` 与客户端相关 `AGENTS.md`

## 验证记录（Verified → Accepted 2026-12-26）

- **开发者验收**：2026-12-26 明确验收本变更，同步现行规格并归档。
- **开发者确认**：2026-12-26 确认提案范围、`AC-149`–`AC-153`、`AC-12`/`AC-132`/`AC-135` 修订及 4 项已确认事项。以下勾选表示交付与回归结果，不表示所有初版均按计划先红后绿；时序偏差见下文。

### 独立验证与失败记录

- **AC-132、AC-149**：`go test ./server/internal/adapters/ -run StreamRelay -count=1`。更新解析辅助函数时先修复测试返回值数量/类型不匹配，之后编译只剩 `MediaEvent.SubscribeAccess undefined`；新增字段并分开生成两份 JSON 后通过。`TestSignalingContract` 初次全量回归报 `missing message or unexpected field count: MicUpdated`，按 v1 增量补齐字段 4 后通过。`libprotoc 33.4`、`protoc-gen-go v1.36.12`；加入 MinGW 运行库路径后用仓库所配 protoc 独立重生成，`cmp` 与工作区 Go 文件一致。
- **AC-12、AC-149～151**：`TestMicConfirmAC12AC21AC23` 新时序断言先报 `host needs the matching public seat before the private subscription`，改为先给主播公开席位、再发订阅；模拟模式保持原顺序。`TestMicSubscribeDeliveryCancellationAC150AC151` 直接检查真实 `Update.Invalid`，覆盖下麦、移除、嘉宾离房/断线、主播离房/断线、关播七条路径以及迟到确认。`TestMicWatchLossCancelsBothDeliveriesAC150` 单独核对失去观看资格。`TestMicHostAwayAC17` 核对 AC-63 中的保留已确认嘉宾、回房只重发管理状态。`TestRemoteMicSubscriptionQueueAC150AC151` 最初四种终止均未取消远端投递，之后又复现同代次迟到私信重新排队；按公开席位限发一次、拒绝旧持有者并取消排队授权后通过。
- **AC-152**：`MicTest.HostSubscribeAccessAC149AC152` 下麦后重复旧授权原报 `CORRELATION_MISMATCH`，改为先核对申请人及版本，再校验新授权与席位。`Signaling.MicAC26` 原错误接受双字段并存，解码层补互斥校验。`MicTest.HostSubscriptionFollowsApprovedSeatAC152`、`MicTest.ViewerMustNotReceiveSubscribeAccessAC152` 覆盖审批顺序、错误进房版本、角色与重复授权。`mics_` 仅存状态，凭据只写入新事件。
- **TDD 时序偏差**：房间及客户端初版私发逻辑先于部分测试，不能把错误夹具（替换了房间拥有的通道导致超时、合法主播样本误带嘉宾接入）、编译错误或事后复测冒充实现前红灯。已清理调试钩子，并用独立临时文件复核基线：`go test -overlay` 使用 `693401e` 的适配器与房间逻辑配合新类型和新测试，分别报 `expected only publish_url`、主播 `subscribes=0`、无独立投递与观看失效未清理；C++ 用该版 `session.cpp` / `codec.cpp` 与新数据结构及测试链接，3 项 `MicTest.*AC152` 均失败，现版均通过。顺序、过期重放、双字段和跨网关问题均另有实际先失败再修复的记录。
- **AC-153**：`go build ./...`、`go vet ./...`、`go test -count=1 ./...`、`go vet -tags rtc_it ./server/acceptance/media` 通过；`CC=gcc CXX=g++ go test -count=1 -timeout 120s -race ./server/internal/room ./server/internal/adapters ./server/internal/gateway` 通过（默认 clang 路径不存在）。`cmake --build client/build`、`ctest --test-dir client/build --no-tests=error --output-on-failure` **136/136** 通过；`cmake --build client/build --target signaling_interop` 后，`go test -tags interop -count=1 -v -run '^TestInterop' ./server/internal/signaling` **8/8** 通过（初跑写出样例失败，改用仓库 `test-results` 下的临时目录和绝对路径）。`go test -tags sessiontest -run TestMic -count=1 ./server/acceptance/mic` 通过，包括 path/query、三窗口与故障模式；初跑未带 MinGW DLL 路径，补入后通过。`TestMultiInstanceCrossGatewayFlowAC79AC80AC82AC86` 使用临时 PostgreSQL、隔离 Redis 7.0.15、内嵌 NATS 通过，媒体为模拟，不能替代真实 RTC 跨网关联调。

### 双项目联调（独立于模拟验收）

- **版本与运行条件**：LiveMesh `693401e` + 未提交 C4.1 及本变更，Windows amd64、Go 1.27.0、MinGW C++20 Debug；StreamRelay `d3bba71` + 对端工作区 `harden-rtc-session-reliability`，WSL Linux 现有 Debug 进程与 `tools/rtc_peer.py`。未修改或重建对端，未重跑其独立 CTest。使用回环端口、`pg_virtualenv -t -v 16` 一次性 PostgreSQL 16.16 与每例独立 schema。测试进程只关闭自己启动的子进程。首次 AC-141 业务已通过但 SIGTERM 收尾返回 143，夹具在启动前统一屏蔽终止信号供 StreamRelay 的 signalfd 处理后正常退出；不据此宣称上游直接启动时的信号处理已修复。
- **复现**：仓库根目录 `go build -o ./out/livemesh.exe ./server`，构建 Windows 客户端，MinGW `bin` 加入 PATH。设置 `LIVEMESH_TEST_DATABASE_URL` 为独立回环测试库、`LIVEMESH_SR_WSL_DIR` 为对端 Linux 路径，Git Bash 下设置 `MSYS_NO_PATHCONV=1`；`go test -tags rtc_it -count=1 -v -timeout 180s ./server/acceptance/media` **3/3** 通过（8.382 秒，无跳过）。
- **AC-135、AC-149～151**：`TestStreamRelayRTCMicJointAC135`（4.01 秒）以三个独立 WS 会话核对 A/B/C。Windows 合成源 RTMP 真正进入 LIVE；B 只收发布地址，A 只收订阅地址，C 只见公开席位。测试对端 `RECEIVED 3`。B 下麦、A 移除、B 断开、A 关播分别验证旧两票 `HELLO_DENIED` 且端点归零；A 暂离后回房只有管理状态，原票仍可用，未单独撤销。日志检查通过。
- **AC-141、AC-150**：`TestStreamRelayRTCMicRevokeRetryJointAC141`（2.24 秒）注入控制面撤权失败，收到 `RevokeDenied`；恢复后两张旧票均被拒，新场次独立有效且可正常撤销。
- **AC-149、AC-151、AC-152**：`TestStreamRelayWindowsMicDeliveryAC149AC151AC152`（1.94 秒）两个自研 Windows 客户端通过真实 Go 后台与 StreamRelay 验证授权顺序、主播离房重进后可管理、移除嘉宾后普通观看仍为 `GRANTED`，终端无私有接入。沿用 `MOCK_MIC` / `MOCK_SEAT` 控制台状态标签，不代表 Windows RTP 播放。

### 范围和未验证项

- 主播暂离只取消未写出授权，已发订阅票在下麦、关播或自签发起 15 分钟到期前可能继续有效；回房不补票。本次未实等 15 分钟。观看资格单独失效、远端网关排队取消为针对性单测，未实测真实媒体跨网关、控制库中断期间的主播重进或跨物理机。
- 真实 RTP 由外部测试对端收发；两个 Windows 进程只验信令和既有单路 RTMP。客户端 RTC 收发、解码、首帧、声音及订阅资源释放留到 C4.2，届时另定 AAC 配置交付。

## Workflow follow-up

- 已于 2026-12-26 同步 `openspec/specs/rtc-subscription-access/spec.md`、`streamrelay-rtc-mic/spec.md`、`mic-seats/spec.md` 并归档本变更。
