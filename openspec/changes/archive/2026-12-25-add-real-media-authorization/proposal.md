# Proposal: 真实媒体授权与撤权（LiveMesh）

## 背景与目标

`ROADMAP.md` 的「媒体联调 2：真实业务授权」要求把发布与观看授权从“发出地址即成功”推进到基于上游真实状态与安全凭据的授权、就绪与撤权。当前客户端会话层收到 `PublishAccess` 与 `WatchChanged.access` 后会丢弃 `access` 并输出 `MOCK_ACCESS_GRANTED`，媒体桥自行拼接不带凭据的 URL；`streamrelay` 适配器在发放地址时立即发 `Ready`，撤权一律返回 `RevokeDenied`。

本变更对接 StreamRelay 新增的媒体访问控制（见 `../StreamRelay/openspec/changes/add-media-access-control`）：由 LiveMesh 适配器生成短期不透明票据并向 StreamRelay 登记，客户端直接使用服务端下发的 `access`，发布就绪以 StreamRelay 真实状态为准，关播和撤权由上游主动断开对应媒体连接。

## 现状（已核对）

- `room.Media` 已区分 `Granted`、`Ready`、`PublishDenied`、`WatchDenied`、`Revoked`、`RevokeDenied`；`MediaEvent.Access` 是单次私发的不透明值，`PublishAccess` 与 `WatchChanged.access` 已定义在 `signaling.proto`。
- `server/internal/room/media.go` 收到 `Granted` 且 `Access != ""` 时私发 `PublishAccess`；`Ready` 才推进 `PREPARING → LIVE`；`PublishDenied` 结束为 `ENDED`。
- `server/internal/room/watch.go` 收到 `Granted` 且 `Access != ""` 时通过 `notifyWatch` 私发 `WatchChanged.access`；`RevokeDenied` 记为 `REVOKE_DENIED`。
- 关播时 `applyCommittedStop` 只向媒体适配器派发一个 `RevokeLive`（携带 `live_id`），并为同场次观众设置 `w.revoke = op`，不逐观众派发 `RevokeWatch`。
- 断线后在房观众有 10 秒可恢复窗口，重进时派发 `RenewWatch` 并换发新代次。
- `client/libs/session/src/session.cpp` 丢弃 `PublishAccess.access` 与 `WatchChanged.access`；`client/src/media_bridge.cpp` 用 `BuildPublishUrl`/`BuildPlayUrl` 自行派生地址；`client/src/streaming_cli.cpp` 输出完整 URL。

## 范围

- `streamrelay` 适配器新增控制面配置（`--media-control-url`、`--media-control-token` 或环境变量 `LIVEMESH_MEDIA_CONTROL_URL` / `LIVEMESH_MEDIA_CONTROL_TOKEN`），签发 32 字节随机票据、登记与撤销票据、轮询发布就绪状态。
- 发布：`Publish` 生成并登记 `publish` 票据，私发包含票据的 RTMP URL；就绪由轮询 StreamRelay 的真实 `ready` 状态确认后才发 `Ready`；无推流或超时按 `PublishDenied` 结束。
- 观看：`RequestWatch` / `RenewWatch` 生成并登记 `watch` 票据，私发带票据的 HTTP-FLV URL；`RenewWatch` 换发新票据并撤销旧票据。
- 撤权：`RevokeLive` 撤销该场次发布票据与全部观看票据，按上游实际关闭结果返回 `Revoked` 或 `RevokeDenied`；`RevokeWatch` 撤销单个观看票据。
- 客户端会话层透传 `PublishAccess.access` 与 `WatchChanged.access` 到媒体桥；媒体桥优先使用服务端下发的 URL，仅在显式模拟模式下沿用地址派生；`PUBLISH_STARTED`/`PLAY_STARTED` 与日志脱敏，不输出凭据。
- HTTP-FLV 播放器对 `401`/`403` 停止自动重连，交由控制面重新授权。
- 新增编号验收场景、双项目真实联调记录与文档更新。

## 非目标

- 不实现 RTC、多人连麦（C4）、混流、转码或媒体调度；`RequestMic` 仍返回 `MicDenied`。
- 不修改 `signaling.proto` 的字段语义；历史、快照与公开成员继续不携带 `access`。
- 不改动 `mock` 适配器与既有 C1–C3 模拟验收行为；模拟结果不得计入真实授权。
- 不引入新的第三方依赖；Go 使用标准库 `crypto/rand`，C++ 不新增库。
- 不处理 StreamRelay 重启后的票据恢复语义，也不把上游意外掉线直接当作业务关播。

## 受影响能力

- `media-authorization`、`live-lifecycle`、`client-media-control-binding` 的增量行为；新增 `real-media-authorization` 能力。
- 对端 StreamRelay 变更 `add-media-access-control`。

## 验收编号

- `AC-119` 真实发布授权：仅授权主播收到带 `publish` 票据的 RTMP URL，且发地址时不推进 `LIVE`
- `AC-120` 真实就绪确认：只有 StreamRelay 确认真实推流并就绪后场次才进入 `LIVE`
- `AC-121` 发布拒绝、超时与迟到状态：无推流超时、票据校验失败、`Ready` 与 `PublishDenied` 不乱序
- `AC-122` 真实观看授权：仅获准观众收到带 `watch` 票据的 HTTP-FLV URL，公开消息无凭据
- `AC-123` 观看换发与 10 秒恢复窗口：断线窗口内重进换发新票据，旧票据撤销且不影响其他观众
- `AC-124` 关播撤权：一个 `RevokeLive` 撤销该场次全部票据并断开发布与观看连接，按上游结果回报 `Revoked`/`RevokeDenied`
- `AC-125` 单观众撤权与幂等：`RevokeWatch` 撤销目标票据且不影响其他观众，重复撤销幂等
- `AC-126` 客户端改用服务端 `access` 并脱敏：会话层透传、媒体桥使用下发 URL、`PUBLISH_STARTED`/`PLAY_STARTED`/日志不含凭据
- `AC-127` 403 与授权失效：HTTP-FLV 收到 `401`/`403` 停止退避重连，等待控制面新授权
- `AC-128` 上游不可用与错误隔离：控制接口失败返回 `PublishDenied`/`WatchDenied` 或 `RevokeDenied`，不伪造就绪或撤权成功
- `AC-129` 全量回归与模拟隔离：Go 与客户端全量测试通过，`mock` 模式行为不变
- `AC-130` 双项目真实联调：Go 后台、StreamRelay 与 Windows 客户端完成真实授权、推拉流、关播撤权与凭据脱敏留证

## 实施状态（技术验证完成，待开发者验收）

- 代码、单测与双项目真实联调已完成，详见 `tasks.md` 的「验证记录」。
- 客户端新增 `--auto-access` 参数用于真实模式（严格使用服务端下发的 `access` 建流）；原有 `--auto-publish-base`/`--auto-play-base` 保留给显式模拟/兼容配置。
- 按 `AC-126` 要求，控制台私发授权提示统一由 `MOCK_ACCESS_GRANTED` 改为 `ACCESS_GRANTED`，`sessiontest` 标签下的进程测试断言已同步更新（业务逻辑与 `mock` 适配器授权/就绪/撤权行为不变）。
- 联调中发现并修复了 StreamRelay `GopCache` 被超前的音频时间戳误清视频 GOP 的问题（仅跟踪视频时间线回退），已在 StreamRelay 侧补充回归测试。
