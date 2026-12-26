#pragma once

#include <array>
#include <cstddef>
#include <cstdint>
#include <optional>
#include <span>
#include <variant>

namespace livemesh::protocol {

inline constexpr std::size_t kRtcpDatagramLimit = 1200;
inline constexpr std::size_t kRtcpMaxPacketSize = 32;
inline constexpr std::size_t kRtcpMaxNackEntries = 4;
inline constexpr std::size_t kRtcpMaxNackSequences = 32;

struct RtcpSenderReport {
    std::uint32_t sender_ssrc = 0;
    std::uint64_t ntp_timestamp = 0;
    std::uint32_t rtp_timestamp = 0;
    std::uint32_t packet_count = 0;
    std::uint32_t octet_count = 0;
};

struct RtcpReceiverReport {
    std::uint32_t sender_ssrc = 0;
    std::uint32_t media_ssrc = 0;  // SSRC of the sole report block.
    std::uint8_t fraction_lost = 0;
    std::int32_t cumulative_lost = 0;  // Signed 24-bit on the wire.
    std::uint32_t extended_highest_sequence = 0;
    std::uint32_t jitter = 0;
    std::uint32_t lsr = 0;
    std::uint32_t dlsr = 0;
};

struct RtcpNackEntry {
    std::uint16_t pid = 0;
    std::uint16_t blp = 0;
};

struct RtcpNack {
    std::uint32_t sender_ssrc = 0;
    std::uint32_t media_ssrc = 0;
    std::array<RtcpNackEntry, kRtcpMaxNackEntries> entries{};
    std::size_t entry_count = 0;
};

struct RtcpPli {
    std::uint32_t sender_ssrc = 0;
    std::uint32_t media_ssrc = 0;
};

using RtcpPacket = std::variant<RtcpSenderReport, RtcpReceiverReport, RtcpNack, RtcpPli>;

struct RtcpNackSequences {
    std::array<std::uint16_t, kRtcpMaxNackSequences> sequences{};
    std::size_t count = 0;
};

// Strict V2 single-packet subset: RFC 3550 SR/RR and RFC 4585 Generic NACK/PLI.
[[nodiscard]] std::optional<RtcpPacket> parse_rtcp(std::span<const std::uint8_t> data) noexcept;

// Writes into caller storage. If invalid or too short, returns 0 without writing.
[[nodiscard]] std::size_t serialize_rtcp_into(const RtcpPacket& packet,
                                             std::span<std::uint8_t> out) noexcept;

// Count every PID and set bit against the bound before deduplication. Results are
// unique in wire order (PID, then ascending bits in its BLP), with 16-bit wrap.
[[nodiscard]] std::optional<RtcpNackSequences> expand_rtcp_nack(const RtcpNack& nack) noexcept;

}  // namespace livemesh::protocol
