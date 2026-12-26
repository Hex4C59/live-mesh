#pragma once

#include "livemesh/protocol/rtp.hpp"

#include <cstddef>
#include <cstdint>
#include <span>
#include <vector>

namespace livemesh::protocol {

// H.264 RTP 负载约定：PT 96、90 kHz 时钟、固定 12 字节头（无 CSRC/扩展/padding）。
inline constexpr std::uint8_t kH264RtpPayloadType = 96;
inline constexpr std::uint32_t kVideoRtpClockRate = 90000;
// 最小 MTU：12 字节 RTP 头 + 2 字节 FU-A 开销 + 至少 1 字节载荷。
inline constexpr std::size_t kMinH264RtpMtuBytes = 15;
inline constexpr std::size_t kRtpFuAOverhead = 2;
// 单访问单元缓存包数上限，防止畸形流造成无界增长。
inline constexpr std::size_t kMaxPacketsPerAccessUnit = 1024;

inline constexpr std::uint8_t kNaluTypeIdr = 5;
inline constexpr std::uint8_t kNaluTypeSps = 7;
inline constexpr std::uint8_t kNaluTypePps = 8;
inline constexpr std::uint8_t kNaluTypeFuA = 28;

struct H264PacketizerConfig {
    std::uint32_t ssrc = 0;
    std::uint16_t initial_sequence_number = 0;
    // 整包上限（含 12 字节 RTP 头）。
    std::size_t mtu = kDefaultRtpMtuBytes;
};

enum class H264PacketizeStatus {
    Ok,
    InvalidConfig,
    EmptyAccessUnit,
    InvalidNalu,
};

// 把同一访问单元的 NALU（按解码顺序）打包为 RTP 包。实例非线程安全。
class H264Packetizer {
public:
    explicit H264Packetizer(H264PacketizerConfig config);

    // 成功时 out_packets 为完整 RTP 包（调用方缓冲可复用）；
    // 失败时清空 out_packets 且不推进序列号。
    [[nodiscard]] H264PacketizeStatus Packetize(
        std::span<const std::span<const std::uint8_t>> nalus,
        std::uint32_t timestamp,
        std::vector<std::vector<std::uint8_t>>& out_packets);

    // Only [0, used) contain this AU. Inactive buffers retain their capacity.
    [[nodiscard]] H264PacketizeStatus Packetize(
        std::span<const std::span<const std::uint8_t>> nalus, std::uint32_t timestamp,
        std::vector<std::vector<std::uint8_t>>& buffers, std::size_t& used);

    [[nodiscard]] std::uint16_t next_sequence_number() const noexcept { return next_seq_; }
    [[nodiscard]] const H264PacketizerConfig& config() const noexcept { return config_; }

private:
    H264PacketizerConfig config_;
    std::uint16_t next_seq_ = 0;
};

struct H264AccessUnit {
    std::vector<std::vector<std::uint8_t>> nalus;
    std::uint32_t timestamp = 0;
    std::uint32_t ssrc = 0;
    bool keyframe = false;
    bool has_sps = false;
    bool has_pps = false;
};

struct H264DepacketizerStats {
    std::uint64_t packets_accepted = 0;
    // 头解析失败、PT 不符、带 CSRC/扩展/padding 或超过单包上限。
    std::uint64_t packets_rejected = 0;
    // 属于当前访问单元的畸形负载（空负载、F 位为 1、非法 FU-A）。
    std::uint64_t packets_malformed = 0;
    // STAP-A(24)、FU-B(25) 与保留类型。
    std::uint64_t packets_unsupported = 0;
    std::uint64_t packets_duplicate = 0;
    std::uint64_t packets_late = 0;
    std::uint64_t packets_lost = 0;
    std::uint64_t access_units_emitted = 0;
    std::uint64_t access_units_dropped_incomplete = 0;
    std::uint64_t access_units_dropped_non_keyframe = 0;
    std::uint64_t ssrc_changes = 0;
};

enum class H264FeedStatus {
    Ok,               // 包被接受或按重复/迟到忽略，尚未产生完整访问单元
    AccessUnitReady,  // out 为完整访问单元
    Rejected,         // 包被拒绝（头、PT、超长、畸形或不支持负载）
};

// 把 RTP 包重组为完整访问单元；仅在访问单元完整且处于关键帧同步状态时输出。实例非线程安全。
class H264Depacketizer {
public:
    H264Depacketizer() = default;

    H264FeedStatus Feed(std::span<const std::uint8_t> packet, H264AccessUnit& out);
    // Assembly slots outside [0, used) are retained for the next AU.
    H264FeedStatus Feed(std::span<const std::uint8_t> packet, H264AccessUnit& out, std::size_t& used);
    [[nodiscard]] const H264DepacketizerStats& Stats() const noexcept { return stats_; }
    void Reset() noexcept;

private:
    enum class AuState {
        kNone,
        kBuffering,
        kFinalized,
        kInvalid,
    };

    struct PacketEntry {
        std::int32_t offset = 0;  // 相对首个收到包序列号的有符号差
        std::uint16_t sequence_number = 0;
        bool marker = false;
        std::vector<std::uint8_t> payload;
    };

    void ResetAccessUnitState() noexcept;
    void InvalidateAccessUnit() noexcept;
    void DropBufferedAccessUnit() noexcept;
    void StartAccessUnit(std::uint32_t timestamp) noexcept;
    std::int16_t PrefixGap() const noexcept;
    void AccountPrefixGap() noexcept;
    bool TryEmitAccessUnit(H264AccessUnit& out, std::size_t& used);

    H264DepacketizerStats stats_;
    bool has_ssrc_ = false;
    std::uint32_t ssrc_ = 0;
    AuState au_state_ = AuState::kNone;
    std::uint32_t au_timestamp_ = 0;
    bool has_base_seq_ = false;
    std::uint16_t au_base_seq_ = 0;
    // packets_ 的前 packet_count_ 项为当前访问单元有效条目，按 offset 升序；
    // 访问单元结束后只重置计数，复用各条目的载荷缓冲。
    std::vector<PacketEntry> packets_;
    std::size_t packet_count_ = 0;
    H264AccessUnit compact_;

    bool need_keyframe_ = true;
    bool has_last_seq_ = false;
    std::uint16_t last_seq_ = 0;
};

}  // namespace livemesh::protocol
