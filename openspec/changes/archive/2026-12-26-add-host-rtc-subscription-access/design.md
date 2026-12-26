# Design: 主播 RTC 订阅凭据交付与隔离（C4.2 前置）

## Context

现状与问题见 `proposal.md`。StreamRelay RTP/SFU 按流键扇出：`rtc_publish` 票据的发布端把 RTP 发到流键，`rtc_listen` 票据的订阅端从同一流键接收；同一流键可登记多张 `rtc_listen` 票据，撤销单张票据只断开使用它的端点（StreamRelay `AC-RTC-11`）。现行 `streamrelay` 适配器在 `RequestMic` 时为嘉宾的流键登记 `rtc_publish` 与 `rtc_listen` 两枚票据，并把两个 URL 一起放进只发给申请人的 `MicUpdated.access`；主播没有独立订阅凭据。

房间侧 `notifyMic` 只向指定成员私发 `MicUpdated`，`delivery`/`invalidate` 以成员和 `speaking` 用途取消未投递的连麦接入；主播离房时保留已确认在麦的嘉宾（`AC-63`），主播重进只收到状态通知。所有媒体任务必须经控制态持久化操作并赢得 `ClaimDispatch` 才能派发（M2.6b）。

## Goals / Non-Goals

- Goals：主播获得独立、最小权限的订阅凭据；凭据只私发给对应连接，不公开、不重放；随麦位结束与关播一并撤销；客户端按身份/状态/席位校验；`mock` 与既有能力保持兼容。
- Non-Goals：见 `proposal.md` 非目标；不实现客户端 UDP/RTP 收发（C4.2）、显式订阅命令、主播离房单独撤销订阅票、C4.4 多嘉宾互订。

## Decisions

### 1. 一人一票：嘉宾发布票 + 主播订阅票

- `RequestMic` 仍登记两枚 32 字节随机票据，但用途分配为：嘉宾的 `rtc_publish` 与主播的 `rtc_listen`，都绑定同一流键 `__defaultVhost__/rtc/<live_id>_<application_id>`。
- `MediaEvent.Access` 改为仅含 `{"publish_url":"rtc://.../stream?token=<发布票>"}`；新增 `MediaEvent.SubscribeAccess` 为 `{"listen_url":"rtc://.../stream?token=<订阅票>"}`。
- 不再向嘉宾发放未使用的 `listen_url`；不把嘉宾的订阅票或整份接入信息转给主播。
- 备选：把嘉宾 `listen_url` 转发给主播。放弃原因是主播拿到嘉宾凭据、多个订阅者共用一张票、无法按订阅者撤销，且 C4.4 无法自然扩展。备选：为嘉宾保留自听票并另签主播票。放弃原因是嘉宾订阅自己的流没有用途且多一枚有效凭据。C4.4 需要多嘉宾互订时按“订阅者 × 流键”再签独立的 `rtc_listen` 票据，沿用本设计。

### 2. 协议：`MicUpdated.subscribe_access = 4`

- `signaling.proto` 的 `MicUpdated` 增加 `string subscribe_access = 4;`，注释为「订阅接入，仅在麦位确认后向有权限的订阅者私发一次」；`access` 保持只面向获批申请人的语义。
- 选择新字段而不是复用 `access`：保留已验收的 `AC-12`「只有申请人收到该接入值」与客户端主播收到非空 `access` 即协议错误的校验；主播连接本就会在麦位 `ACTIVE` 时收到一条 `MicUpdated`（`notifyMic(q, owner, "")`），只需在这条消息携带 `subscribe_access`。
- Protobuf v1 新增字段 4，原有字段号不变。字段 3 的真实 RTC JSON 不再兼容旧双 URL 取值方式；同步迁移测试并成套更新 Go 后台与 Windows 客户端，禁止将旧 `access` 当成主播接入。Go 类型按 `README.md#重生成-go-类型` 重新生成，C++ 类型由 CMake 构建时从同一 proto 生成。StreamRelay 接口与数据库无迁移。

### 3. 适配器与房间接口

- `room.MediaEvent` 增加 `SubscribeAccess string`；`consumeMic` 仍要求 `e.Access != ""` 才提交授权，同时捕获 `e.SubscribeAccess`。
- `notifyMic(q, recipient, grant)` 只在新授权时接收媒体事件，其余通知传 `nil`。按接收人构造独立的 `pb.MicUpdated`，主播只取 `SubscribeAccess`，原申请人只取 `Access`，避免两个字符串参数调换。携带接入时用 `s.delivery(recipient, speaking)` 标记可取消的投递。
- 麦位确认的 `apply` 中，先向原申请人私发发布接入。存在 `SubscribeAccess` 时，先广播 `MicChanged` 再向主播私发带订阅接入的 `MicUpdated`，使客户端能核对当前公开席位；无订阅接入时保留原先先通知主播状态再公布席位的顺序，`mock` 不变。私发 `event_seq=0`，不进入公开历史。
- 同进程使用房间的 `Invalid` 通道；跨网关的 NATS 定向消息不携带 Go 通道。远端网关核对会话、主播身份和房间持有者代次，根据已到达的席位更新为主播建立本地投递失效标记，收到离房、清席、对应申请结束或关播通知后取消未写出的订阅接入。只关联本连接的当前席位，不把票据放入状态或恢复记录。已写出的接入由上游撤权或到期失效。
- 其他 `notifyMic` 调用（预占、结束、主播重进）不传授权事件。`endMic` 与 `leaveMicAsync` 除取消申请人的 `speaking` 投递外，同时 `invalidate(owner, speaking)`；关播结束路径沿用现有全员失效与 `RevokeLive`。
- 适配器 `rtcByID` 字段名保持 `publishToken`/`listenToken`，`RevokeMic`/`RevokeLive` 与失败重试逻辑无需改动（`AC-133` 语义不变：两枚票据都尝试，未全部确认回报 `RevokeDenied`）。

### 4. 客户端会话：字段解析、校验与交付

- `session::Mic` 增加 `std::string access{}` 与 `std::string subscribe_access{}`（与 `session::Watch::access` 一致：只在本次私发更新时非空，不进入公开视图与日志）。
- `Session::MicUpdate` 接收 `access` 与 `subscribe_access` 字符串并校验：
  - 观众：`subscribe_access` 必须为空；`access` 保持现行规则（仅自身 `ACTIVE` 且已获观看授权）。
  - 主播：`access` 必须为空（现行规则）；`subscribe_access` 仅当 `next.state == "ACTIVE"` 且 `view_.seat.user == next.user` 时允许，否则 `CORRELATION_MISMATCH`。
  - 信令解码层先拒绝非 `ACTIVE` 带接入或同时携带两种接入的信封（`INVALID_ENVELOPE`）；会话层拒绝身份、方向或当前席位不匹配的有效格式消息（`CORRELATION_MISMATCH`）。身份与申请人一致时先过滤旧版本，再对新授权检查当前席位，避免下麦后重到的旧通知导致断线。
  - `mics_` 只保存无接入的状态；凭据只赋给返回的 `Kind::Mic` 事件，查询、管理通知、快照与 `Ignored` 不带凭据。
- 备选：客户端不解析新字段。放弃原因是 C4.2 需要主播侧订阅 URL，且方向校验必须在会话层完成，不能等媒体桥接层自行判断。

### 5. 释放、主播离房与重连

- 麦位结束的既有路径（下麦、移除、嘉宾离房/断线、失去观看资格、关播）触发 `RevokeMic`/`RevokeLive`，撤销发布票与主播订阅票；失败进入适配器待重试记录，确认后 StreamRelay 断开对应端点。
- 主播客户端在收到 `MicUpdated` 变为 `ENDED`、席位清空或场次结束时停止订阅并释放本地资源（C4.2 实现媒体侧动作）。
- 主播离房/断线：房间保留已确认嘉宾（`AC-63`），`remove` 的 `invalidateAll(owner)` 取消未投递的主播订阅接入；主播重进只收到状态与申请号，不重放任何接入值（沿用 M2.6a「不重放私有接入」）。
- **不在主播离房时单独撤销订阅票**：房间派发任何 `MediaJob` 前必须持久化操作意图并赢得 `ClaimDispatch`；新增「只撤订阅票」动作需要扩展 `controlstore` 操作种类与 `control_operations.kind` 的数据库 CHECK 约束及恢复路径。本变更让主播订阅票随麦位结束/关播撤销，未撤销时最长受 15 分钟票据 TTL 限制；按订阅者撤销/退订命令留到 C4.4。开发者已确认此边界。

### 6. 兼容与测试影响

- `mock` 适配器不设置 `SubscribeAccess`，房间与客户端在空值时保持现行行为；`AC-131`、`AC-133`、`AC-134` 不变。
- 需要更新的既有测试：`server/internal/adapters/streamrelay_rtc_test.go`、`streamrelay_revoke_retry_test.go`、`server/acceptance/media/rtc_streamrelay_it_test.go`、`rtc_revoke_retry_it_test.go` 中把嘉宾 `access` 同时解析 `publish_url`/`listen_url` 的辅助函数改为分别解析申请人 `Access` 与主播 `SubscribeAccess`；房间 `mic_test.go` 与客户端 `mic_test.cpp` 补充方向校验用例。

## 验证计划

- 适配器单测：签发两枚不同票据、`Access` 仅含 `publish_url`、`SubscribeAccess` 仅含 `listen_url`；撤销仍逐张尝试与重试（回归 `AC-133`、`AC-136`–`AC-140`）。
- 房间单测：麦位确认时申请人收到 `access`、主播收到 `subscribe_access`、其他成员无接入；结束路径取消未投递的主播接入；主播重进不重放；`mock` 下主播仅收状态。
- 客户端单测：方向/状态/席位校验矩阵；`Mic` 字段仅在私发更新时非空；旧版本更新不重复交付。
- 双项目联调：`rtc_it` 用两个独立测试会话分别读取嘉宾和主播的授权，第三条连接核对公开信息。Windows 合成源真实发布 RTMP，StreamRelay 测试对端用嘉宾的 `publish_url` 发送 RTP、主播的 `listen_url` 订阅；下麦与关播后核对两票 `HELLO_DENIED` 与端点清空。另用两个 Windows 控制台客户端验证实际信令顺序、主播回房与移除，既不从日志取票也不把测试对端收包计为 Windows RTC 解码。
- 全量回归：`go build ./...`、`go vet ./...`、`go test ./...`、`cmake --build client/build`、`ctest --test-dir client/build --output-on-failure`。
