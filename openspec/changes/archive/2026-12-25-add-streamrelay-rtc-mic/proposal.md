# Proposal: StreamRelay 适配器真实 RTC 麦位授权（LiveMesh）

## 背景与目标

LiveMesh 的 M1.5 麦位业务与 `MicUpdated.access` 私发通道已验收，但 `adapters.StreamRelay` 的 `SupportsRTC()` 恒为 `false`，`RequestMic` 返回 `MicDenied`，C4 连麦无法在真实上游开展。StreamRelay 已提供可选 RTP/SFU 与票据控制接口（见对端 `add-rtp-sfu-forwarding`）。

本变更让 `streamrelay` 适配器在配置真实控制面与 RTC 地址后支持真实麦位授权：为每次获批麦位签发独立的 `rtc_publish` / `rtc_listen` 票据，私发紧凑 JSON `access`（`publish_url`、`listen_url`），下麦或关播时按上游实际撤销结果回报 `Revoked` / `RevokeDenied`。

## 现状（已核对）

- `server/internal/room/media.go` 定义 `SupportsRTC()`、`MediaJob{Action: RequestMic/RevokeMic, LiveID, ApplicationID, Reference}` 与 `MediaEvent{Result: Granted/MicDenied/Revoked/RevokeDenied, Reference, Access}`。
- `server/internal/room/mic.go` 的 `consumeMic` 要求 `e.Reference == q.job.Reference` 且 `e.Access != ""` 才提交 `CommitMicGranted`；`notifyMic` 将 `access` 私发给申请人。
- `server/internal/adapters/streamrelay.go` 已有 `newOpaqueTicket`、`registerGrant`、`revokeGrant`、`control()` 与 `streamRelayState`；`RequestMic` 当前固定回 `MicDenied`。
- `server/media_factory.go` 与 `server/main.go` 按 `--media-provider=streamrelay` 装配适配器；`mock` 适配器行为保持独立。

## 范围

- 新增可选 `--rtc-url` / `LIVEMESH_RTC_URL`（形如 `rtc://127.0.0.1:<port>`）；在已配置 `--media-control-url`/`--media-control-token` 且 `RTCURL` 合法时 `SupportsRTC()` 返回 `true`。
- `RequestMic`：按 `live_id` + `application_id` 构造内部 RTC 流键，登记 `rtc_publish` 与 `rtc_listen` 两枚票据，发出 `Granted` 并附 `{"publish_url":"...","listen_url":"..."}`；两枚票据都必须登记成功才发 `Granted`，否则清理并回 `MicDenied`。
- `RevokeMic` 与 `RevokeLive`：撤销对应 RTC 票据并按上游结果回报 `Revoked` / `RevokeDenied`；`RevokeLive` 同时清理该场次全部 RTC 票据。
- 新增 HTTP 桩单测与文档同步；`signaling.proto`、`room/mic.go`、`mock` 适配器与 Windows 客户端本阶段不变。

## 非目标

- 不修改 `signaling.proto` 与 `MicUpdated.access` 字段语义；`listen_url` 如何分发给主播或其他观众留待 C4 客户端提案。
- 不实现客户端四宫格、多路解码、设备混选或音画同步。
- 不处理 StreamRelay 重启后的票据持久化；不把上游意外掉线直接当作业务关播。

## 受影响能力

- `mic-seats`、`real-media-authorization` 的增量行为；对端 StreamRelay `rtp-sfu-forwarding`。

## 验收编号

- `AC-131` 能力开关与兼容：`--rtc-url` 与控制面同时配置时 `SupportsRTC()==true`；缺少任一配置时 `false`，`RequestMic` 仍回 `MicDenied`；`mock` 行为不变。
- `AC-132` 真实麦位授权：获批麦位签发出 `rtc_publish` 与 `rtc_listen` 两枚独立票据，`Granted` 保留 `Reference` 且 `Access` 为含 `publish_url`/`listen_url` 的紧凑 JSON；公开消息与日志不含票据。
- `AC-133` 下麦与关播撤权：`RevokeMic` 撤销两枚票据并回报 `Revoked`；`RevokeLive` 撤销同场次全部 RTC 票据；上游撤销失败回报 `RevokeDenied` 且不伪造成功。
- `AC-134` 控制面失败隔离：登记任一票据失败时清理已登记票据并回 `MicDenied`，不影响普通观看与已有授权。
- `AC-135` 全量回归与双项目联调：Go 与客户端全量测试通过；与 StreamRelay 真实进程验证上麦推 RTP、订阅收 RTP、下麦/关播断流与旧凭据失效。
