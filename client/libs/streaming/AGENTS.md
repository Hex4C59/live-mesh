# AGENTS.md (`client/libs/streaming/`)

本目录实现 `livemesh_streaming` 静态库（命名空间 `livemesh::streaming`），负责 Windows 客户端 C3 自研单路直播推拉流：FLV 封装/解封装、Winsock2 RTMP 推流、HTTP-FLV（Chunked）拉流与音频主时钟 A/V 同步。Media Foundation H.264/AAC 编解码同时供 C3 与 C4.2 RTC 使用。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `CMakeLists.txt` | 文件 | `livemesh_streaming` 静态库目标及 Windows 系统库链接 |
| `include/livemesh/streaming/flv.hpp` | 文件 | AMF0 编码器、FLV Tag Muxer/Demuxer 与 Annex B ↔ AVCC 工具 |
| `include/livemesh/streaming/av_sync.hpp` | 文件 | 音频主时钟 A/V 同步引擎与三段独立 TTFF 计时器（支持外部 C1 授权偏移 `MarkAuthGrantedOffsetMs` 与独立打点标志位） |
| `include/livemesh/streaming/mf_codec.hpp` | 文件 | 共享 H.264/AAC 编解码接口：C3 拥有型输出、RTC 微秒时间戳回调和帧池所有权交接 |
| `include/livemesh/streaming/rtmp_publisher.hpp` | 文件 | Winsock2 RTMP URL 解析与推流客户端 |
| `include/livemesh/streaming/http_flv_player.hpp` | 文件 | Winsock2 HTTP-FLV URL 解析与拉流客户端（含退避重连、401/403 认证失败停止重连与 `AuthFailed` 状态） |
| `src/flv.cpp` | 文件 | FLV 封装/解封装与边界校验实现 |
| `src/av_sync.cpp` | 文件 | 音频主时钟同步与统计实现 |
| `src/mf_codec.cpp` | 文件 | Media Foundation MFT 样本复用、H.264/AAC 编解码与实际 AAC 配置校验 |
| `src/rtmp_publisher.cpp` | 文件 | RTMP 握手、命令交互与音视频分块发送实现 |
| `src/http_flv_player.cpp` | 文件 | HTTP/1.1 Chunked 解码与 FLV 断流重连实现（401/403 终止重连） |

## 模块约束

- **单向依赖**：仅依赖 `livemesh_media`，不得反向依赖 `livemesh_session`、`livemesh_signaling`、`livemesh_protocol` 或 Protobuf。
- **MF 样本所有权**：同步 MFT 在允许时复用输入和调用方分配的输出；`HOLDS_BUFFERS`（本机 AAC 解码器）必须将有界的压缩输入样本交给 MFT 按引用计数释放，不能复写或依赖未公开的引用计数。RTC 解码直接填入预留容量的帧池，编码回调只临时借用输出。
- **边界防护**：FLV Demuxer 与 HTTP 解析器必须严格校验长度上限，拒绝畸形或超大包。
