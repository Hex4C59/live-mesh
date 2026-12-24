# C3 单路直播设计说明

## 1. 架构分层与依赖方向

```mermaid
flowchart LR
    subgraph Publish["主播端 (--publish)"]
        C2S["C2 IVideoSource / IAudioSource"] --> ENC["MF H.264 / AAC Encoders"]
        ENC --> MUX["FLV Tag Muxer"]
        MUX --> RTMP["Winsock2 RTMP Publisher"]
    end

    RTMP -->|RTMP H.264/AAC| SR["StreamRelay Origin (:1935 / :8080)"]

    subgraph Play["观众端 (--play)"]
        HTTP["Winsock2 HTTP-FLV Player"] --> DEMUX["FLV Tag Demuxer"]
        DEMUX --> DEC["MF H.264 / AAC Decoders"]
        DEC --> SYNC["Audio-Master A/V Sync"]
        SYNC --> C2R["C2 IVideoRenderer / IAudioMonitor"]
    end

    SR -->|HTTP-FLV Chunked| HTTP
```

- **单向依赖**：`livemesh_streaming` → `livemesh_media`，不依赖 `livemesh_session` / `livemesh_protocol` / Protobuf。
- **工具链兼容**：仅使用 Windows 系统库（`ws2_32`、`mfplat`、`mf`、`mfuuid`、`ole32`、`wmcodecdspuuid`），沿用 MSYS2 MinGW-w64 `g++ 16.2.0` (`-std=c++20 -Wall -Wextra -Wpedantic -Werror`)。

## 2. FLV 封装与编解码管线

- **H.264 编码（Media Foundation MFT）**：
  - 优先枚举硬件/系统 `H264` 编码器（`MFTEnumEx` `MFT_CATEGORY_VIDEO_ENCODER`），输入 `NV12`（从 C2 `BGRA32` 在编码线程转换，保留 C2 预览路径不变），配置 `eAVEncCommonRateControlMode_CBR`、默认码率 `1500 kbps`、GOP `2s`（`eAVEncCommonMeanBitRate` / `eAVEncMPVGOPSize`）。
  - 输出 Annex B 码流解析 SPS/PPS 组装 `AVCDecoderConfigurationRecord`（Sequence Header），每个 NALU 转换为 4 字节大端长度前缀的 AVCC 格式送入 FLV Muxer。
- **AAC 编码（Media Foundation MFT）**：
  - 枚举 `MFAudioFormat_AAC` 编码器（输入 `48 kHz / 2ch / 16-bit PCM`），默认 `96 kbps`；首个输出前提取 `AudioSpecificConfig` 发送 AAC Sequence Header，后续发送原始 AAC 帧。
- **解码器**：观众端通过 `MFTEnumEx` 发现 `H264` 与 `AAC` 解码器 MFT，收到 Sequence Header 后初始化，输出 `BGRA32` 视频帧与 `48 kHz / 2ch / float32` PCM 音频块，复用 C2 的 `IVideoRenderer` 与 `IAudioMonitor`。

## 3. RTMP 推流与 HTTP-FLV 拉流协议状态机

- **RTMP Publisher**：
  - 状态：`kDisconnected` → `kConnecting` → `kHandshake`（C0/C1/S0/S1/S2/C2）→ `kConnect` → `kCreateStream` → `kPublish` → `kStreaming` → `kClosing`。
  - 支持 AMF0 极简编码（string/number/boolean/object/null）完成命令交互，音视频分别使用独立 Chunk Stream ID（如 `csid=4` 音频、`csid=6` 视频），严格维护 24-bit 时间戳与 32-bit 扩展时间戳。
- **HTTP-FLV Player**：
  - 发送 `GET /<app>/<stream>.flv HTTP/1.1`，解析响应头（支持 `Transfer-Encoding: chunked` 与定长/流式结束），逐字节校验 `FLV` 文件头与 Tag 边界（拒绝非法/超大 Tag 防止内存暴涨）。
  - **断流重连**：网络 EOF 或读超时时按指数退避（如 `200ms → 500ms → 1s → 2s`，上限 `3s`）自动重连，重新等待新 Sequence Header + IDR 关键帧再恢复渲染，确保二次开播无花屏残影。

## 4. 音频主时钟 A/V 同步与三段计时

- **主时钟**：以已送入音频播放器的样本时间（无音频时回退到单调时钟 `steady_clock`）作为主时钟 `master_clock_us`。
- **同步策略**：
  - 偏差 `diff = video_pts_us - master_clock_us`：
  - `|diff| <= 40ms`：正常渲染；
  - `diff > 40ms`：短暂等待至目标渲染时刻（上限单帧 `100ms`，防止阻塞停机）；
  - `diff < -80ms`：判定迟到帧，直接丢弃并递增 `av_dropped_late`；
  - 实时统计稳态偏移 `av_offset_ms`。
- **三段独立时间戳**：明确区分并打印 `auth_granted_at_ms`（业务授权，独立推拉模式为空）、`stream_ready_at_ms`（首个音视频 Sequence Header + IDR 到达）与 `first_frame_at_ms`（客户端首帧解码渲染 `TTFF`）。

## 5. 与 LiveMesh 控制面的最小对接边界

- `server/internal/adapters/streamrelay.go` 实现 `room.Media` 接口，将开播/观看请求映射为可配置的 StreamRelay RTMP 推流与 HTTP-FLV 播放地址模板。
- **显式能力边界**：因 StreamRelay 当前不提供原生鉴权令牌核验与主动撤权 API，该适配器仅用于**隔离环境单路互通测试**，撤权请求仅标记本地状态并明确记录能力限制日志，不冒充真实媒体撤权。

## 6. 释放顺序与资源保护

- 主播端停止顺序：停 C2 采集 → 排空/刷新编码器 → 发 RTMP `closeStream` & 关 Socket → 释放 MFT/COM。
- 观众端停止顺序：停 HTTP-FLV 读线程 & 关 Socket → 停同步渲染线程 → 排空解码队列 → 释放 MFT/COM & C2 渲染/监听。
- 任何异常退出或收到 `Ctrl+C` 后均保证无线程残留、无句柄泄漏。
