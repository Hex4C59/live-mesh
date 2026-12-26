# Proposal: 客户端 C4.1 RTP 分包与组帧（Windows 协议库）

## Why

C4.0 会话与撤权可靠性已于 2026-12-26 验收，路线图下一项是 **C4.1 RTP 分包与组帧**：Windows 协议库复用 RTP 包头，按 RFC 6184 处理 H.264 单 NALU、FU-A、SPS/PPS 和 IDR，明确 AAC 负载格式、时钟及 MTU；用独立字节样本核对 SSRC、序列号、时间戳与 Marker，覆盖乱序、重复、缺包和序号回绕，不把残帧交给解码器。

现行 `client/libs/protocol/` 只有 RTP 固定头与扩展的解析/序列化；C3 的 H.264/AAC 编码输出仍走 FLV/RTMP，没有 RTP 负载格式。StreamRelay 最小 RTP/SFU 转发只接受 PT 96（H.264）与 PT 97（AAC）的合法 RFC 3550 包并原样扇出，不重组分片、不改写序列号与时间戳。C4.2 需要两个自研客户端通过 UDP 收发真实音视频，因此先把负载打包、访问单元组帧与完整性规则做成可独立验证的纯协议库。

## 现状（已核对）

- `client/libs/protocol/include/livemesh/protocol/rtp.hpp`：`RtpHeader`、`parse_rtp_header`、`serialize_rtp_header`；只处理固定头/CSRC/扩展，不含载荷与负载格式。
- `client/libs/protocol/AGENTS.md`：本层只处理协议格式，保持纯函数/纯数据结构，不涉及 socket、线程、内存池或业务状态，不得链接上层库。
- `client/libs/streaming/`：C3 产出 Annex B/AVCC H.264 NALU（含 SPS/PPS/IDR）与 48 kHz 立体声 AAC-LC 裸帧（1024 样本/帧）；NALU 拆分工具在 streaming 内，protocol 不得反向依赖它。
- `../StreamRelay/openspec/specs/rtp-sfu-forwarding/spec.md`：UDP 转发仅接受版本 2、PT 96/97 且边界一致的 RFC 3550 包并逐字节扇出；`HELLO` 使用 `rtc_publish`/`rtc_listen` 票据。
- `client/tests/rtp_test.cpp`：现有 RTP 头解析/序列化往返与截断测试（基线 CTest 116 项）。

## What Changes

1. **H.264 RTP 打包**（`h264_rtp.hpp`/`h264_rtp.cpp`）：
   - 复用现有 RTP 头（新增非分配式序列化辅助），PT 96、90 kHz 时钟、固定 12 字节头（无 CSRC/扩展/padding）；SSRC、初始序列号与 MTU（默认整包 1200 字节，最小 15 字节）可配置，序列号 16 位回绕。
   - 单 NALU 不超过单包载荷上限时发送单 NALU 包；超过时按 RFC 6184 FU-A 分片（FU indicator 保留 F 与 NRI、类型 28；FU header 首片 S、末片 E、类型为原 NALU 类型）。同一访问单元共享时间戳，仅访问单元最后一个包置 Marker。
   - 调用方把 SPS/PPS 置于 IDR 之前作为同一访问单元传入；打包器不插入或改写 NALU。空访问单元、空 NALU、F 位非 0、类型不在 1～23 的 NALU 与非法 MTU 被拒绝，不输出部分包且不推进序列号。
2. **H.264 RTP 组帧**（同上）：
   - 校验 RTP 头并绑定 SSRC；按访问单元时间戳缓存同一访问单元的包，仅在收到 Marker、序列号连续且所有 FU-A 首尾完整时输出完整访问单元（NALU 按解码顺序、时间戳、SSRC、关键帧/SPS/PPS 标记）。
   - 初始等待关键帧；不完整、畸形或不支持的访问单元丢弃整个访问单元、不输出部分 NALU，并重新等待下一个完整 IDR 访问单元。SSRC 变化清空状态并重新等待关键帧。
   - 容忍同一访问单元内乱序（含 Marker 先到）、忽略重复包、丢弃迟到包，序列号按 16 位模运算处理回绕；单访问单元缓存包数与单包字节数有界；维护接收统计计数。
3. **AAC RTP 负载**（`aac_rtp.hpp`/`aac_rtp.cpp`）：
   - 采用 RFC 3640 AAC-hbr：PT 97、48 kHz 时钟、每包一个访问单元，负载为 `AU-headers-length=16`、16 位 AU-header（13 位大小 + 3 位索引 0）后接原始 AAC 帧；Marker 恒为 0 且接收端忽略；AAC-LC 每帧 1024 样本（常量 `kAacSamplesPerFrame`）。
   - 打包与解包校验长度、MTU 与负载头；重复与迟到包丢弃，序号缺口只计数且不阻止后续访问单元交付，回绕按模运算处理；畸形包被拒绝且不改变序号与 SSRC 状态。
4. **统一时钟换算**（`rtp.hpp`/`rtp.cpp`）：新增 `rtp_timestamp_from_micros`，把微秒 PTS 按指定时钟频率换算为 32 位 RTP 时间戳（64 位中间量、向下取整、按 2^32 回绕）。
5. **测试与文档**：新增 `client/tests/rtp_media_test.cpp` 并接入 `unit_tests`，以独立手工构造的字节样本与边界用例覆盖 `AC-142`–`AC-148`；同步 `client/CMakeLists.txt`、协议库各级与测试目录的 `AGENTS.md`。

## 非目标

- 不实现 UDP 收发、`HELLO` 票据接入、RTP 会话状态、保活或订阅凭据分发（C4.2 及之前的 LiveMesh 业务侧变更）。
- 不实现跨访问单元抖动缓冲、重排窗口、NACK/PLI、RTCP SR/RR 或时钟校正（C4.3）。
- 不支持 STAP-A 聚合、FU-B、交织模式、CSRC/扩展/padding、多路混音、转码或 ICE/DTLS/SRTP。
- 不修改 Go 后台、`signaling.proto`、`client/libs/streaming/`、客户端 CLI 或 StreamRelay；不交付双端真实音视频联调。

## 受影响能力

- 新增能力 `client-rtp-framing`（`openspec/specs/client-rtp-framing/`）。
- 仅修改 `client/libs/protocol/`、`client/tests/`、`client/CMakeLists.txt` 与对应 `AGENTS.md`。
- 与 StreamRelay `rtp-sfu-forwarding` 的 PT 96/97 与 RFC 3550 边界约定对齐；本变更不修改对端，也不做真实进程联调（留给 C4.2）。

## 待确认事项

1. **AAC 负载格式**：采用 RFC 3640 AAC-hbr（每包一个 AU，4 字节 AU 头），而非裸 AAC 帧。`AudioSpecificConfig` 不在 RTP 内携带，C4.2 前需确定配置交付方式（可先固定 AAC-LC 48 kHz 立体声）。
2. **SPS/PPS 交付**：随 IDR 在同一访问单元内带内发送（SPS/PPS 置于 IDR 之前、共用时间戳），不支持 STAP-A/FU-B；解包器把 STAP-A/FU-B 视为不支持负载。
3. **乱序边界**：仅容忍同一访问单元内乱序；跨访问单元重排、抖动缓冲、NACK/PLI 与 RTCP 留给 C4.3。缺包或畸形后丢弃整个访问单元，并要求下一个完整 IDR 访问单元恢复输出。
4. **协议常量**：PT 固定为 96（H.264）/97（AAC），时钟 90 kHz/48 kHz，默认 MTU 为整包 1200 字节（含 12 字节 RTP 头，可配置，最小 15 字节）；AAC Marker 恒为 0。
5. **代码位置**：放在 `client/libs/protocol/` 作为纯协议库，不接线 UDP、线程或 CLI；C4.2 负责传输与会话集成。

## 已确认事项（2026-12-26）

开发者于 2026-12-26 确认本提案范围、`AC-142`–`AC-148` 验收场景与上述 5 项关键设计；按 `tasks.md` 在确认范围内实施。

## 验收编号

- `AC-142` H.264 单 NALU 打包、时钟换算与独立字节样本：固定头/PT/SSRC/序列号/时间戳/Marker 与手工期望逐字节一致；多 NALU 访问单元共用时间戳、序列号连续；非法输入被拒绝且序列号不推进。
- `AC-143` H.264 FU-A 分包、MTU 边界与重组：恰好单包上限与超限 NALU 的分片规则、每包不超过 MTU、FU indicator/FU header 字节正确、仅末片置 Marker；重组 NALU 与原字节一致。
- `AC-144` SPS/PPS 与 IDR 访问单元组帧：同一访问单元内 SPS、PPS、IDR 按序输出并标记关键帧；关键帧之前的非 IDR 不输出；未收齐或未收 Marker 时不输出部分 NALU。
- `AC-145` AAC 负载、时钟与独立字节样本：RFC 3640 AAC-hbr 字节布局、PT 97、Marker=0、48 kHz 与 1024 样本步进；解包还原原始帧；畸形与超限输入被拒绝。
- `AC-146` 乱序、重复、迟到与序号回绕：同一访问单元内乱序（含 Marker 先到）仍完整输出；重复包不重复拼接；迟到包丢弃；65535→0 回绕不误判丢包；AAC 缺口只计数不阻断后续帧。
- `AC-147` 缺包、畸形负载、残帧丢弃与关键帧重同步：缺片/缺包/缺 Marker/畸形或不支持负载的访问单元整帧丢弃并进入关键帧等待；SSRC 变化与缓存上限处理；AAC 畸形包不改变序号状态。
- `AC-148` 零警告构建、全量回归与依赖边界：`client/build` 零警告构建，新增与既有 CTest 用例全部通过，`livemesh_protocol` 不新增依赖。
