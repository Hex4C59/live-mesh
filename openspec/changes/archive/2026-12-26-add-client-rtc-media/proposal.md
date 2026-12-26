# C4.2 双端真实音视频

## Why

C4.1 已实现 RTP 负载处理，C4.2 前置已分别向嘉宾和主播下发接入值。既有联合测试只能用测试对端核对转发，尚无两个自研 Windows 客户端真正发布、解码并播放 RTP 的证据。

## What Changes

- Windows 客户端新增可选的 `--auto-rtc`：仅获批的一个嘉宾发布 H.264/AAC，主播订阅；主播 RTMP 开播与观众 HTTP-FLV 播放保持独立。
- 复用 StreamRelay 的 UDP `HELLO`/心跳/票据撤销契约和 C4.1 负载；固定 AAC-LC 48 kHz 双声道、1024 样本、ASC `11 90`。
- 在麦位或连接失效时停止本地 RTC，释放媒体资源；不重放接入。合成源自动联调与摄像头、麦克风、真实出声分别留证。

## Impact

- 新能力 `client-rtc-media`（AC-154–AC-160）。既有 `rtc-subscription-access`、`client-rtp-framing`、C3 与模拟行为继续适用。Go 仅增加黑盒用例；不改生产逻辑、Protobuf 和 StreamRelay。
- 不含双向 RTC、多麦位、弱网重连、抖动缓冲、音画同步、RTCP、混音、跨公网或任何服务端媒体能力。

## Confirmation

开发者已批准 C4.2 计划、范围及 AC-154–AC-160，确认固定 AAC 格式，且实机属于验收条件。2026-12-26 开发者明确确认 C4.2 已验收，见[验证记录](tasks.md#验证记录2026-12-26)。
