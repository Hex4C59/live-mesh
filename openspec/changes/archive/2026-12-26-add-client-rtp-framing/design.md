# Design: 客户端 C4.1 RTP 分包与组帧（Windows 协议库）

## Context

现状与问题见 `proposal.md`。`livemesh_protocol` 只提供 RTP 固定头/CSRC/扩展的解析与序列化（`client/libs/protocol/src/rtp.cpp`），约束是纯协议格式、零内部依赖、无 socket/线程/内存池/业务状态。C3 的编码输出（`client/libs/streaming/`）为 H.264 NALU（含 SPS/PPS/IDR）与 48 kHz 立体声 AAC-LC 裸帧（1024 样本/帧），C2 提供微秒级单调 PTS。StreamRelay RTC 入口只接受 PT 96（H.264）与 PT 97（AAC）的合法 RFC 3550 包并逐字节扇出，不重组、不改写序列号与时间戳。

## Goals / Non-Goals

- Goals：可独立验证的 H.264（RFC 6184 单 NALU/FU-A）与 AAC（RFC 3640 AAC-hbr）RTP 打包/组帧；明确时钟与 MTU；用独立字节样本核对头部与负载；覆盖乱序、重复、缺包、序号回绕；不把残帧交给解码器。
- Non-Goals：见 `proposal.md` 非目标。UDP 传输、`HELLO` 接入、会话状态、订阅凭据、跨访问单元抖动缓冲、NACK/PLI、RTCP、STAP-A/FU-B、SRTP/ICE 均不在本变更。

## Decisions

### 1. 模块位置与依赖方向

- 新增 `client/libs/protocol/include/livemesh/protocol/h264_rtp.hpp`、`aac_rtp.hpp` 与 `client/libs/protocol/src/h264_rtp.cpp`、`aac_rtp.cpp`，沿用 `livemesh::protocol` 命名空间与 `livemesh_protocol` 目标；只使用标准库与 `rtp.hpp`。
- `client/libs/protocol/AGENTS.md` 约定本层只处理 RTP 协议格式；`livemesh_protocol` 是最底层，C4.2 的传输/会话层将同时依赖 `livemesh_protocol` 与 `livemesh_streaming`，因此负载格式不能放进 `livemesh_streaming`（它依赖 `livemesh_media` 且禁止依赖 `livemesh_protocol`）。
- 复用现有 `RtpHeader` 语义：在 `rtp.hpp` 增加非分配式 `serialize_rtp_header_into(const RtpHeader&, std::span<std::uint8_t> out)`（返回写入字节数），现有 `serialize_rtp_header` 改为调用它；打包器用同一头部字段布局直接写入调用方包缓冲，避免重复实现与逐包临时分配。
- 新增 `rtp_timestamp_from_micros(std::uint64_t micros, std::uint32_t clock_rate)`：`(micros * clock_rate) / 1'000'000`，使用 64 位中间量，结果按 32 位截断（自然回绕），`clock_rate == 0` 返回 0。

### 2. H.264 打包：单 NALU 与 FU-A

- 固定参数：PT 96、时钟 90 kHz、固定 12 字节头（无 CSRC/扩展/padding）；`H264PacketizerConfig { ssrc, initial_sequence_number, mtu = 1200 }`，`mtu` 为整包上限（含 12 字节 RTP 头），小于 15（12 + 2 字节 FU 开销 + 至少 1 字节载荷）返回 `InvalidConfig`。
- 输入为同一访问单元的 NALU 视图列表（`std::span<const std::span<const std::uint8_t>>`）与调用方给定的 32 位时间戳；调用方负责把 SPS/PPS 放在 IDR 之前、共享同一时间戳。
- 单 NALU 载荷上限 `mtu - 12`：NALU 长度不超过该值时为单 NALU 包；否则 FU-A 分片，每片载荷上限 `mtu - 12 - 2`：
  - FU indicator = `(F << 7) | (NRI << 5) | 28`，F=0、NRI 取原 NALU 高 3 位、类型 28；
  - FU header = `(S << 7) | (E << 6) | type`，首片 S=1、末片 E=1、其余位 0，type 为原 NALU 类型（1～23）；
  - 首片与中间片 Marker=0，访问单元最后一个 NALU 的最后一个包 Marker=1；同一访问单元所有包共用时间戳；序列号逐包递增（16 位回绕）。
- 校验在写出前完成：空访问单元、空 NALU、F 位为 1、类型不在 1～23、MTU 非法都返回错误并清空输出、不推进序列号；成功时提交序列号推进。
- 备选：把 SPS/PPS 用 STAP-A 聚合为单包。放弃原因是自研双端（C4.2）不需要聚合，STAP-A 增加解析分支；解包器显式拒绝类型 24/25，未来需要第三方对端时再单独扩展。

### 3. H.264 组帧：访问单元缓冲与关键帧同步

- 解包器实例按媒体流持有，非线程安全（由 C4.2 的单线程收包队列使用），无锁、无日志。
- 单包入口 `Feed(span packet, H264AccessUnit& out)`：先调用 `parse_rtp_header`，要求版本 2、PT 96、无 CSRC/扩展/padding、总长不超过 1500 字节；头解析失败、PT 不符或超长包被拒绝并计数，不改变当前访问单元状态。首个合法包绑定 SSRC；后续合法包 SSRC 变化时清空全部重组状态、重新绑定并重新要求关键帧（对应 StreamRelay 同流键发布接管/新发布端）。
- 访问单元按 RTP 时间戳划分。当前访问单元内以“相对首个收到包的 16 位有符号序列号差”为键缓存包（向量按差值排序，容量上限 1024 包）；时间戳不同时先结算旧访问单元，再以新时间戳开始新访问单元；时间戳早于当前访问单元的包作为迟到包丢弃并计数。时间戳新旧比较使用 32 位有符号差，避免回绕误判。
- 结算规则：只有收到 Marker、缓存覆盖从最小到最大序列号的连续区间、Marker 包就是最大序列号包、且按序列号顺序解析出的 FU-A 全部首尾成对（S 起始、同类型续片、E 结束，禁止 S=1&E=1）时才输出完整访问单元；否则丢弃整个访问单元、计入丢包/不完整统计并进入“等待关键帧”。输出访问单元包含按解码顺序排列的 NALU、时间戳、SSRC、`keyframe`（含类型 5）、`has_sps`（含类型 7）、`has_pps`（含类型 8）。
- 输出时机：结算成功时立即输出；若 Marker 先到而仍有序列号缺口，则保留缓存等待乱序分片，直到补齐（输出）或下一时间戳到达（丢弃）。因此同一访问单元内乱序（含 Marker 先到）可恢复，跨访问单元乱序不处理。
- 关键帧同步：初始 `need_keyframe=true`；`need_keyframe` 为真时，完整但非 IDR 的访问单元被丢弃并计入非关键帧丢弃。任何不完整/畸形/不支持访问单元（含属于当前访问单元的 F 位为 1、类型 24/25/26–31、非法 FU-A、缓存溢出）使该访问单元作废并要求关键帧；下一访问单元首个序列号与上一结算访问单元末序列号不连续时也视为发生丢包，要求关键帧。收到完整含 IDR 的访问单元后输出并清除等待状态。
- 统计 `H264DepacketizerStats`：接收、畸形、不支持、重复、迟到、估计丢包、已输出访问单元、不完整丢弃、非关键帧丢弃与 SSRC 变化计数，供 C4.2 状态展示与测试断言。
- 备选：在 C4.1 就实现跨访问单元重排窗口。放弃原因是路线图把抖动缓冲、重排、时钟校正与 NACK/PLI 明确放在 C4.3；本层先保证“完整访问单元才输出”的契约，C4.3 可在其前加缓冲而不改接口语义。

### 4. AAC 负载：RFC 3640 AAC-hbr

- 固定参数：PT 97、时钟 48 kHz、固定 12 字节头；每包一个访问单元，Marker 恒为 0（解包器忽略 Marker）。负载布局：

```
 0                   1                   2                   3
 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|      AU-headers-length = 16   | AU-size (13 bits) | index = 0 |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                       原始 AAC 访问单元 ...                    |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
```

  `AU-header` 16 位为 `(size << 3) | index`，`size` 最大 8191 字节；打包器拒绝空访问单元、`size > 8191` 或整包超过 MTU（默认 1200），拒绝时不输出包、不推进序列号。`kAacSamplesPerFrame = 1024`，调用方按 `rtp_timestamp_from_micros(pts, 48000)` 计算时间戳并按 1024 样本/帧推进。
- 解包器校验 PT、固定头、负载至少 4 字节、`AU-headers-length == 16`、`index == 0`、`size > 0` 且 `4 + size == 负载长度`；畸形包拒绝并计数，不改变 SSRC 与序号状态。首个合法包绑定 SSRC，SSRC 变化时重置序号状态。
- 序号处理按 16 位模运算：重复（差 0）与迟到（差 < 0）忽略并计数；差 > 1 记 `lost += 差 - 1` 后仍交付当前访问单元（AAC 帧独立解码，不因缺口阻断后续帧）。回绕处差为 1，不误报缺口。
- 备选：裸 AAC 帧（无 AU 头）。放弃原因是缺少标准 RTP 负载格式与显式大小字段；4 字节开销可忽略。`AudioSpecificConfig` 不在 RTP 中携带，C4.2 前需确定交付方式（可先固定 AAC-LC 48 kHz 立体声），本变更只声明该边界。

### 5. 接口草图

```cpp
// rtp.hpp 新增
std::uint32_t rtp_timestamp_from_micros(std::uint64_t micros, std::uint32_t clock_rate);
std::size_t serialize_rtp_header_into(const RtpHeader& header, std::span<std::uint8_t> out);

// h264_rtp.hpp
inline constexpr std::uint8_t kH264RtpPayloadType = 96;
inline constexpr std::uint32_t kVideoRtpClockRate = 90000;
inline constexpr std::size_t kDefaultRtpMtuBytes = 1200;
inline constexpr std::size_t kMinH264RtpMtuBytes = 15;
inline constexpr std::size_t kMaxPacketsPerAccessUnit = 1024;
inline constexpr std::size_t kMaxIncomingRtpPacketBytes = 1500;

struct H264PacketizerConfig { std::uint32_t ssrc = 0; std::uint16_t initial_sequence_number = 0;
                              std::size_t mtu = kDefaultRtpMtuBytes; };
enum class H264PacketizeStatus { Ok, InvalidConfig, EmptyAccessUnit, InvalidNalu };

class H264Packetizer {
public:
    explicit H264Packetizer(H264PacketizerConfig config);
    H264PacketizeStatus Packetize(std::span<const std::span<const std::uint8_t>> nalus,
                                  std::uint32_t timestamp,
                                  std::vector<std::vector<std::uint8_t>>& out_packets);
    std::uint16_t next_sequence_number() const noexcept;
};

struct H264AccessUnit { std::vector<std::vector<std::uint8_t>> nalus; std::uint32_t timestamp = 0;
                        std::uint32_t ssrc = 0; bool keyframe = false; bool has_sps = false; bool has_pps = false; };
enum class H264FeedStatus { Ok, AccessUnitReady, Rejected };

class H264Depacketizer {
public:
    H264FeedStatus Feed(std::span<const std::uint8_t> packet, H264AccessUnit& out);
    const H264DepacketizerStats& Stats() const noexcept;
    void Reset() noexcept;
};

// aac_rtp.hpp
inline constexpr std::uint8_t kAacRtpPayloadType = 97;
inline constexpr std::uint32_t kAudioRtpClockRate = 48000;
inline constexpr std::uint32_t kAacSamplesPerFrame = 1024;

struct AacPacketizerConfig { std::uint32_t ssrc = 0; std::uint16_t initial_sequence_number = 0;
                             std::size_t mtu = kDefaultRtpMtuBytes; };
enum class AacPacketizeStatus { Ok, InvalidConfig, EmptyAccessUnit, AccessUnitTooLarge };

class AacPacketizer {
public:
    explicit AacPacketizer(AacPacketizerConfig config);
    AacPacketizeStatus Packetize(std::span<const std::uint8_t> access_unit, std::uint32_t timestamp,
                                 std::vector<std::uint8_t>& out_packet);
    std::uint16_t next_sequence_number() const noexcept;
};

struct AacAccessUnit { std::vector<std::uint8_t> payload; std::uint32_t timestamp = 0; std::uint32_t ssrc = 0; };
enum class AacFeedStatus { Ok, AccessUnitReady, Rejected };

class AacDepacketizer {
public:
    AacFeedStatus Feed(std::span<const std::uint8_t> packet, AacAccessUnit& out);
    const AacDepacketizerStats& Stats() const noexcept;
    void Reset() noexcept;
};
```

- 输出容器由调用方持有并复用（`clear()` 后复用容量），打包器/解包器内部缓冲有界；热路径无同步日志、无 socket、无线程、无每包临时容器分配（稳态）。
- 名称与风格：类与枚举沿用客户端 PascalCase 与 `k` 前缀常量，自由函数沿用 `rtp.hpp` 的 snake_case。

### 6. 验证计划

- 测试文件 `client/tests/rtp_media_test.cpp`，接入 `unit_tests`；按 `AC-142`–`AC-147` 逐项先写失败测试、确认失败原因、再最小实现并回归。
- 独立字节样本：手工写出期望的完整 RTP 包字节（固定头 + 单 NALU / FU-A 首末片 / AAC AU 头），不通过被测实现生成期望值；再覆盖往返与边界。
- 边界与异常：MTU 恰等/差一、8191 字节 AAC 上限、16 位序列号回绕、时间戳 32 位回绕、乱序（含 Marker 先到）、重复、迟到、缺分片/缺包/缺 Marker、全部畸形/不支持负载、SSRC 变化、1024 包上限、超长包。
- 回归：`cmake --build client/build` 零警告、`ctest --test-dir client/build --output-on-failure` 全量通过（基线 116 项）；Go 侧无改动，`go build ./...` 与 `go test ./...` 作全量确认。
- 外部依赖：本变更不联调 StreamRelay；真实 UDP 双端互通与联调留到 C4.2，按双方版本单独留证。
