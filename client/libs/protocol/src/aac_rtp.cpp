#include "livemesh/protocol/aac_rtp.hpp"

#include "livemesh/protocol/rtp.hpp"

#include <algorithm>

namespace livemesh::protocol {

AacPacketizer::AacPacketizer(AacPacketizerConfig config)
    : config_(config), next_seq_(config.initial_sequence_number) {}

AacPacketizeStatus AacPacketizer::Packetize(std::span<const std::uint8_t> access_unit,
                                            std::uint32_t timestamp,
                                            std::vector<std::uint8_t>& out_packet) {
    if (config_.mtu < kMinAacRtpMtuBytes) {
        out_packet.clear();
        return AacPacketizeStatus::InvalidConfig;
    }
    if (access_unit.empty()) {
        out_packet.clear();
        return AacPacketizeStatus::EmptyAccessUnit;
    }
    if (access_unit.size() > kMaxAacAccessUnitBytes ||
        kRtpFixedHeaderSize + kAacAuHeaderBytes + access_unit.size() > config_.mtu) {
        out_packet.clear();
        return AacPacketizeStatus::AccessUnitTooLarge;
    }

    out_packet.resize(kRtpFixedHeaderSize + kAacAuHeaderBytes + access_unit.size());
    RtpHeader header;
    header.marker = false;
    header.payload_type = kAacRtpPayloadType;
    header.sequence_number = next_seq_;
    header.timestamp = timestamp;
    header.ssrc = config_.ssrc;
    (void)serialize_rtp_header_into(header, out_packet);

    // RFC 3640 AAC-hbr：AU-headers-length=16，单个 AU-header（13 位大小 + 3 位索引 0）。
    out_packet[kRtpFixedHeaderSize] = 0x00;
    out_packet[kRtpFixedHeaderSize + 1] = 0x10;
    const std::uint16_t au_header =
        static_cast<std::uint16_t>((access_unit.size() & 0x1FFF) << 3);
    out_packet[kRtpFixedHeaderSize + 2] = static_cast<std::uint8_t>(au_header >> 8);
    out_packet[kRtpFixedHeaderSize + 3] = static_cast<std::uint8_t>(au_header & 0xFF);
    std::copy(access_unit.begin(), access_unit.end(),
              out_packet.begin() +
                  static_cast<std::ptrdiff_t>(kRtpFixedHeaderSize + kAacAuHeaderBytes));

    ++next_seq_;
    return AacPacketizeStatus::Ok;
}

AacFeedStatus AacDepacketizer::Feed(std::span<const std::uint8_t> packet, AacAccessUnit& out) {
    if (packet.size() > kMaxIncomingRtpPacketBytes) {
        stats_.packets_rejected++;
        return AacFeedStatus::Rejected;
    }
    const auto parsed = parse_rtp_header(packet);
    if (!parsed.ok()) {
        stats_.packets_rejected++;
        return AacFeedStatus::Rejected;
    }
    const RtpHeader& header = parsed.header;
    if (header.payload_type != kAacRtpPayloadType || header.padding || header.has_extension ||
        !header.csrcs.empty()) {
        stats_.packets_rejected++;
        return AacFeedStatus::Rejected;
    }
    const std::span<const std::uint8_t> payload = packet.subspan(kRtpFixedHeaderSize);
    if (payload.size() < kAacAuHeaderBytes) {
        stats_.packets_rejected++;
        return AacFeedStatus::Rejected;
    }
    const std::uint16_t au_headers_length =
        static_cast<std::uint16_t>((static_cast<std::uint16_t>(payload[0]) << 8) | payload[1]);
    const std::uint16_t au_header =
        static_cast<std::uint16_t>((static_cast<std::uint16_t>(payload[2]) << 8) | payload[3]);
    const std::size_t au_size = static_cast<std::size_t>(au_header >> 3);
    const std::uint8_t au_index = static_cast<std::uint8_t>(au_header & 0x07);
    if (au_headers_length != 16 || au_index != 0 || au_size == 0 ||
        payload.size() != kAacAuHeaderBytes + au_size) {
        stats_.packets_rejected++;
        return AacFeedStatus::Rejected;
    }

    if (!has_ssrc_) {
        has_ssrc_ = true;
        ssrc_ = header.ssrc;
    } else if (header.ssrc != ssrc_) {
        stats_.ssrc_changes++;
        ssrc_ = header.ssrc;
        has_last_seq_ = false;
        last_seq_ = 0;
    }

    if (has_last_seq_) {
        const std::int16_t diff = static_cast<std::int16_t>(
            static_cast<std::uint16_t>(header.sequence_number - last_seq_));
        if (diff == 0) {
            stats_.packets_duplicate++;
            return AacFeedStatus::Ok;
        }
        if (diff < 0) {
            stats_.packets_late++;
            return AacFeedStatus::Ok;
        }
        if (diff > 1) {
            stats_.packets_lost += static_cast<std::uint64_t>(diff - 1);
        }
    }

    last_seq_ = header.sequence_number;
    has_last_seq_ = true;
    stats_.packets_accepted++;
    out.payload.assign(payload.begin() + static_cast<std::ptrdiff_t>(kAacAuHeaderBytes),
                       payload.end());
    out.timestamp = header.timestamp;
    out.ssrc = header.ssrc;
    stats_.access_units_emitted++;
    return AacFeedStatus::AccessUnitReady;
}

void AacDepacketizer::Reset() noexcept {
    stats_ = {};
    has_ssrc_ = false;
    ssrc_ = 0;
    has_last_seq_ = false;
    last_seq_ = 0;
}

}  // namespace livemesh::protocol
