# C3 单路直播（Windows 客户端自研推拉流与音画同步）

## Why

Windows 客户端 **C2 本机预览**已验收提交（`1f51717`），具备了无锁有界帧池、统一单调时钟、模拟源、Media Foundation 摄像头、WASAPI 麦克风/监听与 Win32 预览渲染底座。同时独立媒体服务器 **StreamRelay（M0–M3.2）** 已支持 RTMP 推流与 HTTP-FLV/HLS 播放。

为交付路线图中的「**可观看的单路直播**」（不以 OBS / VLC 结果替代自研客户端），需要落地 **C3 单路直播**：让自研 Windows 客户端分别作为主播端（H.264/AAC 编码 + RTMP 推流）和观众端（HTTP-FLV 拉流 + H.264/AAC 解码 + 音频主时钟 A/V 同步渲染），并与 StreamRelay 完成真实单路互通验收。

## What Changes

1. **新增客户端流媒体库 `client/libs/streaming/`**（`livemesh_streaming`，单向依赖 `livemesh_media`，零新增重型第三方依赖，纯 Windows 原生 Media Foundation MFT + Winsock2）：
   - **FLV 封装与解封装**：手写极简 FLV Tag 编解码器，支持 AVC Sequence Header（`AVCDecoderConfigurationRecord`）、AVC NALU 帧、AAC Sequence Header（`AudioSpecificConfig`）、AAC 裸帧及 32 位扩展时间戳。
   - **H.264 / AAC 编解码（Media Foundation MFT）**：封装系统自带 H.264 编码器/解码器与 AAC-LC 编码器/解码器（经 `MFTEnumEx` 动态发现，支持 CBR 码率、可配 GOP 关键帧间隔及 Annex B ↔ AVCC 格式转换）。
   - **RTMP 推流客户端**：手写最小 Winsock2 RTMP 推流状态机（C0/C1/C2 握手、分块传输、`connect` → `createStream` → `publish`、音视频帧发送与优雅 `closeStream`）。
   - **HTTP-FLV 拉流客户端**：手写最小 Winsock2 HTTP/1.1 GET 客户端，支持 Chunked 传输解码、FLV 流实时解封装、断流检测与指数退避重连。
   - **音画同步与三段独立计时**：以音频播放时钟为主时钟驱动视频渲染追赶/等待（记录稳态 A/V 偏移），并分别输出「业务授权成功」「上游流就绪」「客户端首帧渲染（TTFF）」三个独立时间戳。
2. **扩展 `client/src/main.cpp` 推拉流入口**：
   - 新增独立推流模式：`--publish <rtmp://host:port/app/stream> [--video synthetic|camera[:idx]] [--audio synthetic|mic[:idx]] [--bitrate-kbps N] [--gop-sec N] [--headless] [--duration-ms N]`。
   - 新增独立播放模式：`--play <http://host:port/app/stream.flv> [--monitor on|off] [--headless] [--duration-ms N]`。
   - 支持运行时交互查看 `stats`（编码/解码 FPS、码率、A/V 偏移、TTFF、丢帧、重连次数）、`mute on|off`、`stop`/`quit`，且保持既有 C1（97 项）与 C2（6 项）全部 103 项 CTest 零回归。
3. **可选最小 StreamRelay 媒体适配器（隔离联调）**：
   - 在 `server/internal/adapters/streamrelay.go` 提供最小单路地址适配器（遵循现有 `room.Media` 接口），将 LiveMesh 开播/观看请求映射至 StreamRelay 公开 RTMP/HTTP-FLV 地址；明确标注 StreamRelay 当前不支持原生业务鉴权与撤权回调，本步限定为隔离环境单路互通。
4. **新增单元测试与双轨验收留证**：
   - 新增 `client/tests/streaming_test.cpp`，覆盖 FLV/RTMP/HTTP-FLV 回环协议桩、编解码闭环、A/V 同步与断流重连（`AC-105`～`AC-110`）。
   - 完成自研客户端对真实 StreamRelay 的端到端推拉流联调留证（`AC-111`～`AC-112`），记录首次开播、中途加入 TTFF、稳态 A/V 偏移、断流重连与二次开播恢复。

## Non-Goals

- 不在本提案中实现多人连麦、四宫格与外部 RTC 接入（归属 **C4 多人连麦**）。
- 不在本提案中实现生产级 RTMPS/HTTPS 证书校验或公网 CDN 调度。
- 不修改 `shared/protobuf/client/v1/` 线协议。
- 不引入 FFmpeg / libav / librtmp / x264 等重型外部依赖。

## Impact

- Affected specs: 新增 `openspec/specs/client-single-stream/spec.md`（AC-105～AC-112）。
- Affected code:
  - 新增 `client/libs/streaming/`（头文件、实现、`CMakeLists.txt`、`AGENTS.md`）
  - 新增 `client/tests/streaming_test.cpp`
  - 新增 `client/src/streaming_cli.hpp/.cpp` 并扩展 `client/src/main.cpp`
  - 新增 `server/internal/adapters/streamrelay.go`（与单测，默认不改变既有 mock 启动行为）
  - 更新相关 `AGENTS.md` 与 `ROADMAP.md`。
