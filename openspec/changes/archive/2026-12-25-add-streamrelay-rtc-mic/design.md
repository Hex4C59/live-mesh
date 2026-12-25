# Design: StreamRelay 适配器真实 RTC 麦位授权（LiveMesh）

## 能力判定

`StreamRelay.SupportsRTC()` 在 `authorized()`（控制 URL 与令牌齐全）且 `validRTC()`（`RTCURL` 为合法 `rtc://host:port`）同时成立时返回 `true`。未配置 `--rtc-url` 时保持原有 `MicDenied` / `RevokeDenied`。

## 流键与票据

- 内部流键：`__defaultVhost__/rtc/<live_id>_<application_id>`，仅适配器与 StreamRelay 控制接口使用，不进入业务公开消息。
- `RequestMic` 用 `newOpaqueTicket()` 生成两枚 32 字节随机票据，分别以 `rtc_publish` 与 `rtc_listen` 用途登记；任一失败即撤销已登记票据并回报 `MicDenied`。
- `Granted` 事件保留 `Reference`（`consumeMic` 用它核对发布引用），`Access` 为紧凑 JSON：`{"publish_url":"rtc://host:port/<stream_key>?token=...","listen_url":"rtc://host:port/<stream_key>?token=..."}`。
- `rtcByID` 按 `application_id` 记录两枚票据及所属 `live_id`；`RevokeMic` 撤销两枚并按上游结果回报 `Revoked` / `RevokeDenied`；`RevokeLive` 同时撤销该场次全部 RTC 票据。

## 边界

- 不修改 `signaling.proto` 与 `room/mic.go`；`MicUpdated.access` 已具备私发 JSON 通道，`listen_url` 分发给主播/其他观众留待 C4 客户端提案。
- 不持久化票据；StreamRelay 重启后由控制面重新签发。
