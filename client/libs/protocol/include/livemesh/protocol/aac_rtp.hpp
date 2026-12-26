#pragma once

#include "livemesh/protocol/rtp.hpp"

#include <cstddef>
#include <cstdint>
#include <span>
#include <vector>

namespace livemesh::protocol {

// AAC RTP 负载约定：PT 97、48 kHz 时钟、RFC 3640 AAC-hbr，每包一个访问单元。
inline constexpr std::uint8_t kAacRtpPayloadType = 97;
inline constexpr std::uint32_t kAudioRtpClockRate = 48000;
inline constexpr std::uint32_t kAacSamplesPerFrame = 1024;
inline constexpr std::size_t kMaxAacAccessUnitBytes = 8191;  // 13 位大小字段上限
inline constexpr std::size_t kAacAuHeaderBytes = 4;          // 2 字节长度 + 2 字节 AU-header
// 最小 MTU：12 字节 RTP 头 + 4 字节 AU 头 + 至少 1 字节访问单元。
inline constexpr std::size_t kMinAacRtpMtuBytes =
    kRtpFixedHeaderSize + kAacAuHeaderBytes + 1;

struct AacPacketizerConfig {
    std::uint32_t ssrc = 0;
    std::uint16_t initial_sequence_number = 0;
    // 整包上限（含 12 字节 RTP 头）。
    std::size_t mtu = kDefaultRtpMtuBytes;
};

enum class AacPacketizeStatus {
    Ok,
    InvalidConfig,
    EmptyAccessUnit,
    AccessUnitTooLarge,
};

// 把一个 AAC 访问单元打包为单个 RTP 包。实例非线程安全。
class AacPacketizer {
public:
    explicit AacPacketizer(AacPacketizerConfig config);

    // 成功时 out_packet 为完整 RTP 包（调用方缓冲可复用）；
    // 失败时清空 out_packet 且不推进序列号。
    [[nodiscard]] AacPacketizeStatus Packetize(std::span<const std::uint8_t> access_unit,
                                               std::uint32_t timestamp,
                                               std::vector<std::uint8_t>& out_packet);

    [[nodiscard]] std::uint16_t next_sequence_number() const noexcept { return next_seq_; }
    [[nodiscard]] const AacPacketizerConfig& config() const noexcept { return config_; }

private:
    AacPacketizerConfig config_;
    std::uint16_t next_seq_ = 0;
};

struct AacAccessUnit {
    std::vector<std::uint8_t> payload;
    std::uint32_t timestamp = 0;
    std::uint32_t ssrc = 0;
};

struct AacDepacketizerStats {
    std::uint64_t packets_accepted = 0;
    // 头解析失败、PT 不符、带 CSRC/扩展/padding、超长或负载头畸形。
    std::uint64_t packets_rejected = 0;
    std::uint64_t packets_duplicate = 0;
    std::uint64_t packets_late = 0;
    std::uint64_t packets_lost = 0;
    std::uint64_t access_units_emitted = 0;
    std::uint64_t ssrc_changes = 0;
};

enum class AacFeedStatus {
    Ok,               // 重复或迟到包被忽略
    AccessUnitReady,  // out 为完整 AAC 访问单元
    Rejected,         // 包被拒绝（头、PT、超长或负载头畸形）
};

// 从 RTP 包还原 AAC 访问单元。实例非线程安全。
class AacDepacketizer {
public:
    AacDepacketizer() = default;

    AacFeedStatus Feed(std::span<const std::uint8_t> packet, AacAccessUnit& out);
    [[nodiscard]] const AacDepacketizerStats& Stats() const noexcept { return stats_; }
    void Reset() noexcept;

private:
    AacDepacketizerStats stats_;
    bool has_ssrc_ = false;
    std::uint32_t ssrc_ = 0;
    bool has_last_seq_ = false;
    std::uint16_t last_seq_ = 0;
};

}  // namespace livemesh::protocol
