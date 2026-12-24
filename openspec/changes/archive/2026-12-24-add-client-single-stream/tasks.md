# C3 单路直播实施任务清单

## 1. `livemesh_streaming` 基础库与 FLV 协议（TDD）
- [x] 创建 `client/libs/streaming/` 目录、`AGENTS.md` 与 `CMakeLists.txt`，接入 `client/libs/CMakeLists.txt`
- [x] 实现极简 AMF0 编码/解码与 FLV Tag 封装/解封装（含 AVC/AAC Sequence Header 与扩展时间戳）
- [x] 编写 `client/tests/streaming_test.cpp` 覆盖 `AC-105`（FLV 封装/解封装与畸形包拒绝）

## 2. Media Foundation H.264 / AAC 编解码器
- [x] 实现 `MFT` 动态发现与 `H264Encoder` / `H264Decoder`（含 BGRA32↔NV12 与 Annex B↔AVCC 转换）
- [x] 实现 `AacEncoder` / `AacDecoder`（48 kHz 2ch PCM ↔ `AudioSpecificConfig` + 裸帧）
- [x] 补充 `AC-106`（合成彩条+440Hz 经编解码回环验证非零输出与参数匹配）

## 3. RTMP 推流与 HTTP-FLV 拉流客户端
- [x] 实现 Winsock2 `RtmpPublisher`（握手、`connect`/`createStream`/`publish`、音视频发送与优雅停止）
- [x] 实现 Winsock2 `HttpFlvPlayer`（HTTP Chunked 解析、FLV 解封装、断流退避重连）
- [x] 补充 `AC-107`（本地回环模拟 RTMP 服务端接收校验）与 `AC-108`（HTTP-FLV 拉流、断流重连与二次开播无残影恢复）

## 4. 音频主时钟 A/V 同步、CLI 入口与全量回归
- [x] 实现 `AvSyncEngine`（音频主时钟、迟到丢帧/超前等待与三段独立 TTFF 计时）并补充 `AC-109` 单测
- [x] 实现 `client/src/streaming_cli.hpp/.cpp` 并接入 `client/src/main.cpp`（`--publish` / `--play` / `stats` / `quit`）
- [x] 验证 `AC-110`：零警告构建通过，客户端全量 `ctest`（108/108 PASS）全绿

## 5. StreamRelay 真实单路联调与最小适配器
- [x] 新增 `server/internal/adapters/streamrelay.go`（隔离环境单路地址映射，显式标注无原生撤权能力）与单测
- [x] 实测 `AC-111`：自研 `--publish` 推流至真实 StreamRelay Origin + 自研 `--play` 拉流解码渲染（修复 MF H.264 低延迟模式与首帧渲染后：`vtags=425 vdec=423 vren=421 atags=663 adec=661 ready_ms=1359 first_frame_ms=1365 ttff_ms=6 av_offset_ms=16 av_drop=3`）
- [x] 实测 `AC-112`：断流重连与二次开播恢复留证（前一轮实测已验证 `gen=1`/`gen=2` 推流切换与拉流 `reconnects=7→12` 自动重连），待开发者最终验收
