# Tasks: 客户端 C4.1 RTP 分包与组帧（Windows 协议库）

## 1. 时钟换算与 RTP 头序列化复用（AC-142）

- [x] 1.1 先写失败测试：新增 `client/tests/rtp_media_test.cpp` 并接入 `client/CMakeLists.txt` 的 `unit_tests`，写 `rtp_timestamp_from_micros` 的 90 kHz/48 kHz 换算、向下取整与 32 位回绕用例（`AC-142`），运行 `ctest` 确认失败原因（符号缺失或断言不符）
- [x] 1.2 在 `rtp.hpp`/`rtp.cpp` 增加 `rtp_timestamp_from_micros` 与 `serialize_rtp_header_into`（`serialize_rtp_header` 委托到它），回归 `client/tests/rtp_test.cpp` 全部通过

## 2. H.264 单 NALU 打包与独立字节样本（AC-142）

- [x] 2.1 先写失败测试：手工构造期望 RTP 字节，覆盖单 NALU 包整包逐字节一致、多 NALU 访问单元共用时间戳且仅末包 Marker=1、序列号递增，以及空访问单元、空 NALU、F 位为 1、类型 0/24/28、MTU=14 被拒绝且序列号不推进；运行确认失败原因
- [x] 2.2 新增 `h264_rtp.hpp`/`h264_rtp.cpp` 的 `H264Packetizer`（配置校验、单 NALU 打包、头部复用、错误时清空输出且不提交序列号），回归 2.1 通过

## 3. H.264 FU-A 分包与重组（AC-143）

- [x] 3.1 先写失败测试：覆盖恰好 `MTU-12` 单包、`MTU-11` 与 4000 字节 IDR 的 FU-A 分片（FU indicator/FU header、S/E、每包不超过 MTU、仅末片 Marker、默认与自定义 MTU=64），以及 MTU<15 配置错误；运行确认失败原因
- [x] 3.2 在 `H264Packetizer` 实现 FU-A 分片（载荷上限 `MTU-12-2`）并通过 3.1；实现解包器最小重组路径（单 NALU/FU-A、按序列号排序）并通过按序重组字节一致的用例

## 4. H.264 访问单元组帧与关键帧同步（AC-144、AC-147）

- [x] 4.1 先写失败测试：覆盖 SPS/PPS/大 IDR 同访问单元按序输出与 `keyframe`/`has_sps`/`has_pps` 标记、关键帧前非 IDR 丢弃、缺 Marker 或分片未齐不输出部分 NALU；运行确认失败原因
- [x] 4.2 完善 `H264Depacketizer`：SSRC 绑定与变化重置、访问单元时间戳切换结算、Marker 与序列连续及 FU-A 完整性判定、关键帧同步状态、1024 包与 1500 字节上限、统计计数；回归 4.1 通过
- [x] 4.3 先写失败测试：覆盖缺分片、缺包（序列号缺口）、缺 Marker、Marker 非最大序列号、截断头、版本 1、带 CSRC/扩展/padding、PT 错误、超长包、STAP-A/FU-B/保留类型、F 位为 1、FU-A S=1&E=1、续片无起始、分片类型不一致；运行确认失败原因并实现通过，确认不崩溃、不越界且进入关键帧等待直到完整 IDR 恢复输出

## 5. 乱序、重复、迟到与序号回绕（AC-146）

- [x] 5.1 先写失败测试：跨 65535→0 回绕的 FU-A 访问单元乱序送入（Marker 先到、中间分片最后到，均在下一时间戳前）、重复包、迟到包；断言完整输出、不重复拼接、计数正确且回绕不误判丢包；运行确认失败原因
- [x] 5.2 实现 16 位模运算比较、访问单元内按序列号差排序缓存与 Marker 先到等待结算，回归 5.1 与第 4 节用例通过

## 6. AAC RTP 负载与序号处理（AC-145、AC-146、AC-147）

- [x] 6.1 先写失败测试：手工构造期望 AAC RTP 字节（PT 97、Marker=0、`00 10`、AU-header、原始帧）、两帧时间戳相差 1024、解包还原一致，以及空帧、8191 字节上限、超过 MTU、AU-headers-length/索引/大小/截断/PT 畸形包拒绝；运行确认失败原因
- [x] 6.2 新增 `aac_rtp.hpp`/`aac_rtp.cpp` 的 `AacPacketizer`/`AacDepacketizer`，回归 6.1 通过
- [x] 6.3 先写失败测试：AAC 重复与迟到包忽略、序号缺口只计数且后续访问单元仍交付、65535→0 回绕不误报缺口、畸形包不改变序号状态；运行确认失败原因并实现通过

## 7. 构建、文档与全量回归（AC-148）

- [x] 7.1 更新 `client/libs/protocol/AGENTS.md`、`include/` 与 `src/` 各级 `AGENTS.md`、`client/tests/AGENTS.md` 的文件与职责说明
- [x] 7.2 运行 `cmake --build client/build` 零警告与 `ctest --test-dir client/build --output-on-failure` 全量通过（既有 116 项零回归），核对 `livemesh_protocol` 无新增依赖且新增代码无 socket/线程/磁盘日志
- [x] 7.3 自审：核对 `AC-142`–`AC-148` 覆盖、失败原因记录与未验证项，运行 `go build ./...` 与 `go test ./...` 作全量确认

## Workflow follow-up

- 开发者验收后同步 `openspec/specs/client-rtp-framing/spec.md` 并归档本变更。

## 验证记录（Verified → Accepted 2026-12-26）

- **开发者验收**：2026-12-26 明确验收本变更。
- **开发者确认**：2026-12-26 确认提案范围、`AC-142`–`AC-148` 与 5 项关键设计。
- **红灯记录（H.264 与时钟）**：
  - 任务 1：`rtp_timestamp_from_micros` 与 `serialize_rtp_header_into` 以返回 0 的桩实现编译通过，`RtpMediaClock`/`RtpMediaHeader` 2 项断言失败（换算结果与写入长度均为 0）；实现后通过，`RtpHeader*` 既有 4 项零回归。
  - 任务 2：`H264Packetizer` 桩返回 `Ok` 且输出为空，`RtpMediaH264Packetize` 2 项失败（包字节缺失、非法输入未被拒绝）；实现单 NALU 打包后通过。
  - 任务 3/4：FU-A 分片与组帧实现前，`RtpMediaH264FuA.FragmentsByMtuAndReassembles`、`CustomMtuPayloadBoundary` 与 `RtpMediaH264Framing.AccessUnitKeyframeSpsPpsAndNonKeyframe` 3 项失败（超限 NALU 返回 `InvalidNalu`、解包器无输出）；实现 FU-A 与访问单元组帧后通过。实现中修正两处：FU-A 分片不再重复携带原 NALU 头字节；测试时间戳按时间递增构造（原测试先送较新 P 帧导致关键帧被判迟到）。
- **AC-146/AC-147 视频用例（如实记录）**：相关逻辑在任务 3.2/4.2 的完整组帧初版中一并实现，本组用例在实现之后补写，未单独记录实现前红灯。首次运行失败 2 项，均为实现缺陷并已修复：① FU-A 的 Marker 包先到时被误判为畸形并作废（改为最小序列号包为续片时等待起始分片，到下一时间戳仍未补齐才作废并计入畸形）；② 缺 Marker 的访问单元与下一访问单元序号缺口重复计入 `packets_lost`（改为只按跨访问单元序号缺口计数）。修复后 14 项 H.264 用例全部通过。
- **AAC 红灯记录**：`aac_rtp.cpp` 桩返回 `Ok` 且输出为空，`RtpMediaAac` 3 项失败（黄金字节不符、畸形包未拒绝、重复/缺口/迟到/回绕计数为 0）；实现后通过。
- **客户端验证**：`cmake --build client/build`（`-Wall -Wextra -Wpedantic -Werror`）零警告；`ctest --test-dir client/build --output-on-failure` **133/133** 通过（基线 116 项 + 新增 `RtpMedia*` 17 项）。
- **边界与依赖核对**：`client/libs/protocol/CMakeLists.txt` 未新增链接库；`h264_rtp.*`、`aac_rtp.*` 无 socket、线程、`printf`/`std::cout`/文件日志调用。
- **Go 全量回归**：`go build ./...`、`go vet ./...`、`go test ./... -count=1` 全部通过（Go 侧无代码改动）。
- **未验证项**：与 StreamRelay 真实 UDP 进程的双端联调（C4.2）；`AudioSpecificConfig` 交付方式（C4.2 前确认）；跨访问单元重排、抖动缓冲、NACK/PLI、RTCP（C4.3）；本变更未新增 CLI 或用户界面入口。
