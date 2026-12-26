# client-rtp-framing Specification

## Purpose

定义 Windows 客户端协议库（`client/libs/protocol/`，`livemesh_protocol`）的 RTP 时钟换算、H.264（RFC 6184 单 NALU/FU-A）打包与访问单元组帧、AAC（RFC 3640 AAC-hbr）负载打包与解包，以及乱序、重复、迟到、缺包、畸形负载与序号回绕处理（`AC-142`–`AC-148`）。

## Requirements

### Requirement: H.264 RTP 单 NALU 打包与时钟

`livemesh_protocol` SHALL 在现有 RTP 头上提供 H.264 单 NALU 打包：PT 96、90 kHz 时钟、固定 12 字节头（无 CSRC、扩展与 padding），SSRC、初始序列号与 MTU 由配置提供，序列号 MUST 逐包递增并按 16 位回绕。同一访问单元的全部包 MUST 共用调用方给定的时间戳，Marker MUST 仅在访问单元最后一个包置位。打包器 MUST 拒绝空访问单元、空 NALU、F 位为 1、类型不在 1～23 的 NALU 与小于 15 字节的 MTU，拒绝时 MUST 不输出部分包且不推进序列号。`rtp_timestamp_from_micros` SHALL 把微秒 PTS 换算为 32 位 RTP 时间戳（向下取整、按 2^32 回绕）。

#### Scenario: AC-142 H.264 单 NALU 打包、时钟换算与独立字节样本

- **GIVEN** 独立手工构造的期望 RTP 字节（V=2、PT=96、SSRC=`0x11223344`、序列号=`0x1234`、时间戳=`0x00015F90`、Marker=1），一个 5 字节 IDR 小 NALU（类型 5、NRI=3），以及由小 SPS、PPS、IDR 组成的访问单元，默认 MTU 1200
- **WHEN** 用相同 SSRC、初始序列号与时间戳分别打包单 NALU 访问单元与三 NALU 访问单元；并以微秒 PTS `0`、`1 000 000`、`33 333` 调用 `rtp_timestamp_from_micros(pts, 90000)`
- **THEN** 单 NALU 访问单元产生 1 个包，整包与手工期望逐字节一致（12 字节固定头 + NALU 原字节，无 CSRC/扩展/padding，Marker=1）；三 NALU 访问单元产生 3 个包，时间戳相同、序列号依次递增，前两包 Marker=0、最后一包 Marker=1，负载依次为 SPS、PPS、IDR 原字节
- **AND** 时钟换算结果为 `0`、`90000`、`2999`；空访问单元、空 NALU、F 位为 1、类型为 0/24/28 与 MTU 为 14 时打包被拒绝，输出为空且序列号不推进

### Requirement: H.264 FU-A 分片与 MTU

`livemesh_protocol` SHALL 按 RFC 6184 对超过单包载荷上限的 NALU 做 FU-A 分片：FU indicator MUST 保留 F 位与 NRI 且类型为 28，FU header MUST 在首片置 S、末片置 E、其余位为 0 且携带原 NALU 类型；每个 RTP 包 MUST 不超过 MTU，同一访问单元的全部包 MUST 共用时间戳与连续序列号，仅最后一个包置 Marker。打包器 MUST NOT 插入或改写 NALU，SPS/PPS 由调用方置于 IDR 之前作为同一访问单元传入。解包器 MUST 能把分片重组为与原字节一致的 NALU。

#### Scenario: AC-143 H.264 FU-A 分包、MTU 边界与重组

- **GIVEN** 默认 MTU 1200 与自定义 MTU 64；长度恰为 `MTU-12` 与 `MTU-11` 的 NALU，以及 4000 字节 IDR NALU（类型 5、NRI=3）
- **WHEN** 分别打包并核对每个包的字节与长度，再把同一访问单元的全部分片按序送入解包器
- **THEN** 恰为 `MTU-12` 的 NALU 产生 1 个单 NALU 包且整包恰为 MTU；`MTU-11` 与 4000 字节 NALU 均以 FU-A 分片，每包不超过 MTU，首片 FU indicator 保留 NRI 且类型为 28、FU header 的 S=1/E=0，中间片 S=0/E=0，末片 S=0/E=1，所有分片时间戳相同、序列号连续，仅访问单元最后一个分片 Marker=1
- **AND** 解包器重组出的 NALU 与原字节逐字节一致；自定义 MTU 64 下分片载荷不超过 `64-12-2` 字节；MTU 小于 15 时打包返回配置错误

### Requirement: H.264 访问单元组帧与关键帧同步

`livemesh_protocol` 的 H.264 解包器 SHALL 校验 RTP 头并绑定 SSRC，按访问单元时间戳重组单 NALU 与 FU-A；仅在收到 Marker、序列号连续且分片首尾完整时 MUST 输出完整访问单元（按解码顺序的 NALU、时间戳、SSRC、关键帧与 SPS/PPS 标记）。解包器初始 MUST 丢弃非 IDR 访问单元，直到输出首个完整关键帧；任何不完整、畸形或不支持的访问单元 MUST 整体丢弃且 MUST NOT 输出部分 NALU，并 MUST 重新等待下一个完整 IDR 访问单元。

#### Scenario: AC-144 SPS/PPS 与 IDR 访问单元组帧

- **GIVEN** 打包器以时间戳 `T` 打包同一访问单元内的 SPS（7）、PPS（8）与需要 FU-A 的大 IDR（5），再以时间戳 `T+3000` 打包一个不含 IDR 的单 NALU P 帧访问单元
- **WHEN** 先把 P 帧访问单元送入解包器，再把关键帧访问单元的包按序送入，最后送入 P 帧访问单元
- **THEN** 关键帧之前的 P 帧不产生输出并计入丢弃；关键帧的包全部到齐并收到 Marker 后输出 1 个完整访问单元，NALU 依次为 SPS、PPS、IDR 且字节与原 NALU 一致，timestamp=`T`、keyframe=true、has_sps=true、has_pps=true
- **AND** 随后的 P 帧输出 keyframe=false、has_sps=false、has_pps=false；未收到 Marker 或分片未齐时不输出任何部分 NALU

### Requirement: AAC RTP 负载格式与时钟

`livemesh_protocol` SHALL 提供 RFC 3640 AAC-hbr 负载的打包与解包：PT 97、48 kHz 时钟、固定 12 字节头，每包一个访问单元；负载 MUST 为 `AU-headers-length=16`、16 位 AU-header（13 位大小、3 位索引 0）后接原始 AAC 帧；Marker MUST 恒为 0 且解包器 MUST 忽略。打包器 MUST 拒绝空访问单元、超过 8191 字节或整包超过 MTU 的输入且不推进序列号；解包器 MUST 拒绝长度与头部不一致的畸形包且不改变序号与 SSRC 状态。`kAacSamplesPerFrame` MUST 为 1024。

#### Scenario: AC-145 AAC 负载、时钟与独立字节样本

- **GIVEN** 独立手工构造的期望 AAC RTP 字节（PT=97、指定 SSRC、序列号、时间戳、Marker=0、`00 10`、AU-header 为大小左移 3 位、原始 AAC 帧），一个 7 字节 AAC 访问单元；连续两帧时间戳按 48 kHz 换算且相差 1024
- **WHEN** 打包两帧并逐字节核对，再把两包送入解包器；另构造 `AU-headers-length` 非 16、索引非 0、大小为 0、大小不匹配、负载截断与 PT 非 97 的畸形包
- **THEN** 每个包与手工期望逐字节一致，两包序列号连续、时间戳相差 1024，解包器还原的 AAC 帧逐字节一致
- **AND** 全部畸形包被拒绝并计数，随后合法包仍按原序列号状态正常输出；空访问单元、超过 8191 字节或整包超过 MTU 的打包被拒绝且序列号不推进

### Requirement: 乱序、重复、迟到与序号回绕

解包器 SHALL 以 16 位模运算（RFC 1982 半区间比较）判断序列号新旧。视频解包器 MUST 容忍同一访问单元内乱序到达（含 Marker 先到，在下一时间戳前补齐即可），MUST 忽略重复包、丢弃迟到包，序号 65535→0 回绕 MUST NOT 误判为丢包。AAC 解包器 MUST 忽略重复与迟到包，序号缺口 MUST 只计数且不阻止后续访问单元交付，回绕处 MUST NOT 误报缺口。

#### Scenario: AC-146 乱序、重复、迟到与序号回绕

- **GIVEN** 从序列号 65534 开始、跨 65535→0 回绕的多分片 FU-A 访问单元与后续访问单元；AAC 连续包从序列号 65535 回绕到 0
- **WHEN** 视频侧把同一访问单元的分片与 Marker 包乱序送入（Marker 先到、中间分片最后到，且都在下一时间戳之前），重复送入若干包，再送入时间戳早于当前访问单元的迟到包；AAC 侧重复一个包并制造一个序号缺口
- **THEN** 视频访问单元仍完整输出且 NALU 字节正确，回绕处不产生丢包或残帧判定；重复包不产生重复分片或 NALU，重复计数增加；迟到包被丢弃并计数
- **AND** AAC 重复包被忽略，缺口计数为 1，缺口后的访问单元仍正常输出，回绕处不误报缺口

### Requirement: 缺包、畸形负载与残帧丢弃

解包器 MUST 丢弃不完整访问单元（缺分片、缺包、缺 Marker、Marker 非最大序列号或 FU-A 首尾不成对）且 MUST NOT 输出部分 NALU，缺失判定 MUST 计入丢包并重新要求关键帧。属于当前访问单元的畸形或不支持负载 MUST 使该访问单元作废并要求关键帧；头解析失败、PT 不符、带 CSRC/扩展/padding 或超长包 MUST 仅被拒绝并计数。解包器 MUST 限制单访问单元缓存包数（1024）与单包字节数（1500）；SSRC 变化 MUST 清空状态并要求关键帧。

#### Scenario: AC-147 缺包、畸形负载、残帧丢弃与关键帧重同步

- **GIVEN** 已输出一个完整 IDR 访问单元的视频解包器，以及打包好的 FU-A IDR、后续 P 帧与下一个完整 IDR 访问单元；一个 AAC 解包器
- **WHEN** 依次注入缺分片、缺包（序列号缺口）与缺 Marker 的访问单元；注入截断头、版本 1、带 CSRC/扩展/padding、PT 错误、超长包、STAP-A(24)/FU-B(25)/保留类型、F 位为 1、FU-A S=1&E=1、续片无起始、分片类型不一致的包；再送入 SSRC 变化后的包与超过 1024 个包的访问单元；AAC 侧注入畸形包后再送合法包
- **THEN** 所有不完整、畸形或不支持访问单元均不产生输出，丢包与丢弃计数增加；解包器进入关键帧同步状态并丢弃随后非 IDR 访问单元，直到完整 IDR 访问单元到达才恢复输出；头解析失败、PT 不符与超长包被拒绝且不改变当前访问单元状态
- **AND** 畸形包不崩溃、不越界；SSRC 变化清空旧状态并要求关键帧；超过单访问单元包数上限的访问单元被丢弃并计数；AAC 畸形包被拒绝且不影响随后合法包的序号判定与输出

### Requirement: 构建、回归与依赖边界

新增协议代码 MUST 位于 `client/libs/protocol/`（`livemesh_protocol`），保持零内部依赖、无 socket/线程/磁盘日志；独立字节样本与边界用例 MUST 写入 `client/tests/rtp_media_test.cpp` 并接入 `unit_tests`；客户端 MUST 在 `-Wall -Wextra -Wpedantic -Werror` 下零警告构建，既有 CTest 用例 MUST 零回归；相关 `AGENTS.md` MUST 同步更新。

#### Scenario: AC-148 零警告构建、全量回归与依赖边界

- **GIVEN** 已新增协议头文件、实现与 `client/tests/rtp_media_test.cpp`，并更新 `client/CMakeLists.txt`、协议库与测试目录的 `AGENTS.md`
- **WHEN** 在仓库根目录构建 `client/build` 并运行全量 `ctest --test-dir client/build --output-on-failure`
- **THEN** 构建零警告通过，`AC-142`–`AC-147` 用例全部通过，既有 116 项 CTest 用例零回归
- **AND** `livemesh_protocol` 不新增第三方或上层库依赖，新增代码不含 socket、线程与磁盘日志调用
