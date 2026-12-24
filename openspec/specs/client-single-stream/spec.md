# client-single-stream Specification

## Purpose

定义 Windows 客户端 C3 单路推拉流的 FLV 封解包、Media Foundation H.264/AAC 编解码、Winsock2 RTMP 推流与 HTTP-FLV 拉流、音频主时钟 A/V 同步与 StreamRelay 真实单路互通验收规范（`AC-105`–`AC-112`）。

## Requirements

### Requirement: 极简 FLV 容器与原生 H.264/AAC 编解码管线

Windows 客户端流媒体库（`client/libs/streaming/`）SHALL 提供手写 FLV 封装/解封装与基于 Windows Media Foundation MFT 的 H.264/AAC 编解码能力，支持承接 C2 输出的视频帧与音频 PCM 并还原为可渲染视频帧与可播放 PCM，且对畸形/超长 FLV 包执行边界拒绝。

#### Scenario: AC-105 FLV 封装解封装闭环与畸形包拒绝

- **GIVEN** 构造含 AVC Sequence Header、AVC 关键帧/P 帧、AAC Sequence Header 与扩展时间戳的音视频 Tag
- **WHEN** 经 FLV Muxer 序列化后再由 FLV Demuxer 逐块（含任意分片边界）解封装，并额外注入非法头部与超长 Payload
- **THEN** 合法数据完整还原且类型/时间戳/载荷逐字节一致；非法头部与超长包被安全拒绝并返回明确错误，不崩溃或越界

#### Scenario: AC-106 Media Foundation H.264 与 AAC 编解码回环

- **GIVEN** 客户端输入 C2 内置彩条视频帧与 440 Hz 正弦波音频块
- **WHEN** 经 H.264/AAC 编码器产出 Sequence Header 与编码帧，再送入对应解码器还原
- **THEN** 成功生成合法 `AVCDecoderConfigurationRecord` 与 `AudioSpecificConfig`，解码输出非空 BGRA32 视频帧与非零能量 PCM 音频块，且停止后无 COM/MFT 资源泄漏

### Requirement: RTMP 推流、HTTP-FLV 拉流与断流重连

Windows 客户端 SHALL 提供手写 Winsock2 RTMP 推流客户端与 HTTP-FLV（含 Chunked）拉流客户端，支持优雅停止以及网络中断后的退避自动重连。

#### Scenario: AC-107 RTMP 推流握手与音视频发送

- **GIVEN** 启动本地回环 RTMP 测试接收桩
- **WHEN** `RtmpPublisher` 执行 `connect` → `createStream` → `publish` 并连续推送 H.264/AAC 数据后调用 `Stop()`
- **THEN** 正确完成 C0/C1/C2 握手、发出合法 AMF0 命令与音视频 Sequence Header/数据帧，停止时关闭连接且无线程残留

#### Scenario: AC-108 HTTP-FLV 拉流解析、断流重连与二次开播恢复

- **GIVEN** 观众端连接 HTTP-FLV 测试源（支持 Chunked 传输）
- **WHEN** 播放中途断开连接或重新推流开始第二场直播
- **THEN** 客户端按退避间隔自动重连，重新等待新 Sequence Header + IDR 关键帧后恢复渲染，不发生崩溃或无限阻塞

### Requirement: 音频主时钟 A/V 同步、独立 CLI 入口与 StreamRelay 真实互通

客户端观众端 SHALL 以音频播放时钟为主时钟进行音画同步并记录三段独立时间戳（授权/流就绪/客户端首帧 TTFF）；`live_mesh_client` SHALL 提供 `--publish` 与 `--play` 独立入口且保持既有 C1/C2 零回归，并在真实 StreamRelay 上完成端到端单路互通留证。

#### Scenario: AC-109 音频主时钟 A/V 同步与三段独立 TTFF 计时

- **GIVEN** 观众端同步引擎持续接收带时间戳的视频帧与音频块
- **WHEN** 分别模拟正常到达、视频超前（`>40ms`）与视频严重迟到（`<-80ms`）
- **THEN** 正常帧直接渲染、超前帧等待、迟到帧丢弃并计数 `av_dropped_late`；统计快照独立记录流就绪时间与首帧渲染时间（TTFF）及稳态 A/V 偏移

#### Scenario: AC-110 独立推拉流入口与既有 C1/C2 零回归

- **GIVEN** 客户端接入 `--publish` / `--play` 参数并编译 `client/build`
- **WHEN** 执行零警告编译与全量 `ctest`
- **THEN** 编译零警告通过，既有 97 项 C1 + 6 项 C2 单测与新增 C3 单测全部通过

#### Scenario: AC-111 自研客户端 × StreamRelay 真实单路端到端互通

- **GIVEN** StreamRelay Origin 运行中（RTMP `:1935` + HTTP-FLV `:8080`）
- **WHEN** 使用自研 `live_mesh_client --publish` 推流，同时先后启动两个自研 `live_mesh_client --play`（首播 + 中途加入）
- **THEN** 双方均成功建立连接并完成解码渲染，实测记录编码规格、首次开播与中途加入 TTFF、稳态 A/V 偏移与丢帧数；不以 OBS / VLC 结果替代自研客户端结论

#### Scenario: AC-112 断流重连、重新开播与 StreamRelay 适配器边界声明

- **GIVEN** 已完成真实单路互通并可选启用 `server/internal/adapters/streamrelay.go`
- **WHEN** 停止推流后重新开播或临时重启 StreamRelay 服务
- **THEN** 观众端自动重连并干净恢复画面；验证记录明确声明 StreamRelay 当前无原生鉴权与撤权 API，仅作为隔离环境单路互通验收
