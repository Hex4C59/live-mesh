# C4.3：单嘉宾 RTC 弱网恢复与音画同步

## Why

C4.2 的接收端没有跨访问单元的等待窗口，音视频时钟各自归零，音频写满与视频等待也没有共同的播放游标。一次乱序可能使画面等到下一次周期 IDR。需要在不改变观看授权和普通直播的情况下，既控制播放延迟，又允许有截止时间的补包和视频追赶。

## What Changes

- 嘉宾发布端发 SR，接收 RR、NACK、PLI，保存短时原 RTP、合并关键帧请求，根据有效反馈调整 H.264 码率。
- 主播订阅端按轨重排、限时请求重传，用同源 SR 和音频播放游标调度视频，区分设备与无头时钟；增加定量统计和双进程回环弱网验收。
- StreamRelay C4.3 `add-rtc-rtcp-forwarding` 只做授权范围内的 RTCP 转发。先独立验证，再联合验证。
- 不改 Go 业务、Protobuf、凭据、普通 RTMP/HTTP-FLV、PT 96/97 和 AAC-LC 固定格式。不做完整 WebRTC、旧票重连、多席位、混音、FEC 或服务端缓存补包。

## Capabilities

### Modified Capabilities

- `client-rtc-media`：[AC-161～168](specs/client-rtc-media/spec.md) 在 AC-154～160 之上增加反馈、弱网播放及验收要求。

## Impact

涉及 `client/libs/{protocol,rtc,streaming,media}`、客户端状态输出、测试及 `server/acceptance/media` 回环夹具。基线 LiveMesh `9a23949` 与 StreamRelay `c68c8f3`。原 RTP 与 HELLO 不变；先升级媒体侧再升级双客户端，缺反馈不声称恢复链路可用。

## Confirmation

2026-12-26：开发者选择发布端重传、低延迟均衡、回环自动化和人工清单。双仓变更均通过 `validate --strict` 后，开发者已集中确认 AC-161～168 和 StreamRelay AC-RTC-14～17 的范围、关键设计和验证标准。尚未技术验证或验收。
