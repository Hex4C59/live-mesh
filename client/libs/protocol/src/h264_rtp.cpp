#include "livemesh/protocol/h264_rtp.hpp"

#include "livemesh/protocol/rtp.hpp"

#include <algorithm>

namespace livemesh::protocol {
namespace {

bool IsValidNalu(std::span<const std::uint8_t> nalu) {
    if (nalu.empty()) {
        return false;
    }
    const std::uint8_t first = nalu[0];
    if ((first & 0x80) != 0) {
        return false;
    }
    const std::uint8_t type = first & 0x1F;
    return type >= 1 && type <= 23;
}

std::uint16_t SequenceFromOffset(std::uint16_t base, std::int32_t offset) {
    return static_cast<std::uint16_t>(static_cast<std::int32_t>(base) + offset);
}

}  // namespace

H264Packetizer::H264Packetizer(H264PacketizerConfig config)
    : config_(config), next_seq_(config.initial_sequence_number) {}

H264PacketizeStatus H264Packetizer::Packetize(
    std::span<const std::span<const std::uint8_t>> nalus,
    std::uint32_t timestamp,
    std::vector<std::vector<std::uint8_t>>& out_packets) {
    std::size_t used = 0;
    const auto status = Packetize(nalus, timestamp, out_packets, used);
    out_packets.resize(used);
    return status;
}

H264PacketizeStatus H264Packetizer::Packetize(
    std::span<const std::span<const std::uint8_t>> nalus, std::uint32_t timestamp,
    std::vector<std::vector<std::uint8_t>>& out_packets, std::size_t& used) {
    used = 0;
    if (config_.mtu < kMinH264RtpMtuBytes) return H264PacketizeStatus::InvalidConfig;
    if (nalus.empty()) return H264PacketizeStatus::EmptyAccessUnit;
    for (const auto nalu : nalus) {
        if (!IsValidNalu(nalu)) return H264PacketizeStatus::InvalidNalu;
    }

    const std::size_t max_single_payload = config_.mtu - kRtpFixedHeaderSize;
    const std::size_t max_fu_payload = config_.mtu - kRtpFixedHeaderSize - kRtpFuAOverhead;
    std::uint16_t seq = next_seq_;
    auto next_buffer = [&out_packets, &used]() -> std::vector<std::uint8_t>& {
        if (used >= out_packets.size()) {
            out_packets.emplace_back();
        }
        auto& buffer = out_packets[used];
        ++used;
        buffer.clear();
        return buffer;
    };
    auto write_header = [this, timestamp](std::vector<std::uint8_t>& buffer, std::uint16_t sequence,
                                          bool marker, std::size_t payload_size) {
        buffer.resize(kRtpFixedHeaderSize + payload_size);
        RtpHeader header;
        header.marker = marker;
        header.payload_type = kH264RtpPayloadType;
        header.sequence_number = sequence;
        header.timestamp = timestamp;
        header.ssrc = config_.ssrc;
        (void)serialize_rtp_header_into(header, buffer);
    };

    for (std::size_t i = 0; i < nalus.size(); ++i) {
        const auto nalu = nalus[i];
        const bool last_nalu = (i + 1 == nalus.size());
        if (nalu.size() <= max_single_payload) {
            auto& buffer = next_buffer();
            write_header(buffer, seq, last_nalu, nalu.size());
            std::copy(nalu.begin(), nalu.end(),
                      buffer.begin() + static_cast<std::ptrdiff_t>(kRtpFixedHeaderSize));
            ++seq;
            continue;
        }

        const std::uint8_t indicator =
            static_cast<std::uint8_t>((nalu[0] & 0xE0) | kNaluTypeFuA);
        const std::uint8_t nalu_type = static_cast<std::uint8_t>(nalu[0] & 0x1F);
        // FU-A 的 FU payload 不包含原 NALU 头字节，头信息由 FU indicator 与 FU header 携带。
        const auto body = nalu.subspan(1);
        std::size_t offset = 0;
        while (offset < body.size()) {
            const std::size_t chunk = std::min(max_fu_payload, body.size() - offset);
            const bool first = (offset == 0);
            const bool last = (offset + chunk == body.size());
            auto& buffer = next_buffer();
            write_header(buffer, seq, last_nalu && last, kRtpFuAOverhead + chunk);
            buffer[kRtpFixedHeaderSize] = indicator;
            std::uint8_t fu_header = nalu_type;
            if (first) {
                fu_header |= 0x80;
            }
            if (last) {
                fu_header |= 0x40;
            }
            buffer[kRtpFixedHeaderSize + 1] = fu_header;
            std::copy(body.begin() + static_cast<std::ptrdiff_t>(offset),
                      body.begin() + static_cast<std::ptrdiff_t>(offset + chunk),
                      buffer.begin() + static_cast<std::ptrdiff_t>(kRtpFixedHeaderSize + kRtpFuAOverhead));
            ++seq;
            offset += chunk;
        }
    }

    next_seq_ = seq;
    return H264PacketizeStatus::Ok;
}

H264FeedStatus H264Depacketizer::Feed(std::span<const std::uint8_t> packet,
                                      H264AccessUnit& out) {
    std::size_t used = 0;
    const auto status = Feed(packet, compact_, used);
    if (status == H264FeedStatus::AccessUnitReady) {
        compact_.nalus.resize(used);
        std::swap(out, compact_);
    }
    return status;
}

H264FeedStatus H264Depacketizer::Feed(std::span<const std::uint8_t> packet,
                                     H264AccessUnit& out, std::size_t& used) {
    used = 0;
    if (packet.size() > kMaxIncomingRtpPacketBytes) {
        stats_.packets_rejected++;
        return H264FeedStatus::Rejected;
    }
    const auto parsed = parse_rtp_header(packet);
    if (!parsed.ok()) {
        stats_.packets_rejected++;
        return H264FeedStatus::Rejected;
    }
    const RtpHeader& header = parsed.header;
    if (header.payload_type != kH264RtpPayloadType || header.padding || header.has_extension ||
        !header.csrcs.empty()) {
        stats_.packets_rejected++;
        return H264FeedStatus::Rejected;
    }
    const std::span<const std::uint8_t> payload = packet.subspan(kRtpFixedHeaderSize);

    if (!has_ssrc_) {
        has_ssrc_ = true;
        ssrc_ = header.ssrc;
    } else if (header.ssrc != ssrc_) {
        stats_.ssrc_changes++;
        ssrc_ = header.ssrc;
        ResetAccessUnitState();
        need_keyframe_ = true;
        has_last_seq_ = false;
        last_seq_ = 0;
    }

    if (au_state_ != AuState::kNone) {
        const std::int32_t ts_diff = static_cast<std::int32_t>(header.timestamp - au_timestamp_);
        if (ts_diff == 0) {
            if (au_state_ == AuState::kFinalized) {
                stats_.packets_duplicate++;
                return H264FeedStatus::Ok;
            }
            if (au_state_ == AuState::kInvalid) {
                return H264FeedStatus::Ok;
            }
        } else if (ts_diff < 0) {
            stats_.packets_late++;
            return H264FeedStatus::Ok;
        } else {
            if (au_state_ == AuState::kBuffering) {
                DropBufferedAccessUnit();
            }
            ResetAccessUnitState();
            StartAccessUnit(header.timestamp);
        }
    } else {
        StartAccessUnit(header.timestamp);
    }

    if (!has_base_seq_) {
        au_base_seq_ = header.sequence_number;
        has_base_seq_ = true;
    }
    const std::int32_t offset = static_cast<std::int16_t>(
        static_cast<std::uint16_t>(header.sequence_number - au_base_seq_));
    if (offset < -static_cast<std::int32_t>(kMaxPacketsPerAccessUnit) ||
        offset > static_cast<std::int32_t>(kMaxPacketsPerAccessUnit)) {
        stats_.packets_rejected++;
        return H264FeedStatus::Rejected;
    }

    for (std::size_t i = 0; i < packet_count_; ++i) {
        if (packets_[i].sequence_number == header.sequence_number) {
            stats_.packets_duplicate++;
            return H264FeedStatus::Ok;
        }
    }
    if (packet_count_ >= kMaxPacketsPerAccessUnit) {
        InvalidateAccessUnit();
        return H264FeedStatus::Rejected;
    }

    if (payload.empty()) {
        stats_.packets_malformed++;
        InvalidateAccessUnit();
        return H264FeedStatus::Rejected;
    }
    const std::uint8_t first = payload[0];
    if ((first & 0x80) != 0) {
        stats_.packets_malformed++;
        InvalidateAccessUnit();
        return H264FeedStatus::Rejected;
    }
    const std::uint8_t type = first & 0x1F;
    if (type == 0) {
        stats_.packets_malformed++;
        InvalidateAccessUnit();
        return H264FeedStatus::Rejected;
    }
    if (type == 24 || type == 25 || type == 26 || type == 27 || type >= 29) {
        stats_.packets_unsupported++;
        InvalidateAccessUnit();
        return H264FeedStatus::Rejected;
    }
    if (type == kNaluTypeFuA) {
        if (payload.size() < 1 + kRtpFuAOverhead) {
            stats_.packets_malformed++;
            InvalidateAccessUnit();
            return H264FeedStatus::Rejected;
        }
        const std::uint8_t fu_header = payload[1];
        const bool start = (fu_header & 0x80) != 0;
        const bool end = (fu_header & 0x40) != 0;
        const std::uint8_t fu_type = fu_header & 0x1F;
        if (fu_type == 0 || fu_type > 23 || (start && end)) {
            stats_.packets_malformed++;
            InvalidateAccessUnit();
            return H264FeedStatus::Rejected;
        }
    }

    if (packet_count_ == packets_.size()) {
        packets_.emplace_back();
    }
    std::size_t pos = 0;
    while (pos < packet_count_ && packets_[pos].offset < offset) {
        ++pos;
    }
    // Move the spare slot to the insertion point without destroying its buffer.
    std::rotate(packets_.begin() + pos, packets_.begin() + packet_count_,
                packets_.begin() + packet_count_ + 1);
    PacketEntry& entry = packets_[pos];
    entry.offset = offset;
    entry.sequence_number = header.sequence_number;
    entry.marker = header.marker;
    entry.payload.assign(payload.begin(), payload.end());
    ++packet_count_;
    stats_.packets_accepted++;

    return TryEmitAccessUnit(out, used) ? H264FeedStatus::AccessUnitReady : H264FeedStatus::Ok;
}

void H264Depacketizer::Reset() noexcept {
    stats_ = {};
    has_ssrc_ = false;
    ssrc_ = 0;
    ResetAccessUnitState();
    packets_.clear();
    compact_ = {};
    need_keyframe_ = true;
    has_last_seq_ = false;
    last_seq_ = 0;
}

void H264Depacketizer::ResetAccessUnitState() noexcept {
    au_state_ = AuState::kNone;
    au_timestamp_ = 0;
    has_base_seq_ = false;
    au_base_seq_ = 0;
    packet_count_ = 0;
}

void H264Depacketizer::InvalidateAccessUnit() noexcept {
    if (au_state_ == AuState::kBuffering) {
        stats_.access_units_dropped_incomplete++;
    }
    packet_count_ = 0;
    au_state_ = AuState::kInvalid;
    need_keyframe_ = true;
    has_last_seq_ = false;
    last_seq_ = 0;
}

void H264Depacketizer::DropBufferedAccessUnit() noexcept {
    if (au_state_ != AuState::kBuffering) {
        return;
    }
    if (packet_count_ > 0) {
        const std::int32_t min_offset = packets_[0].offset;
        const std::int32_t max_offset = packets_[packet_count_ - 1].offset;
        const std::uint64_t span = static_cast<std::uint64_t>(max_offset - min_offset) + 1;
        if (span > packet_count_) {
            stats_.packets_lost += span - packet_count_;
        }
        AccountPrefixGap();
        bool marker_seen = false;
        for (std::size_t i = 0; i < packet_count_; ++i) {
            marker_seen = marker_seen || packets_[i].marker;
        }
        if (marker_seen && span == packet_count_) {
            // 包已齐且带 Marker 却仍未输出，只可能是结构无效（如仅有续片、缺起始分片）。
            stats_.packets_malformed++;
        }
        last_seq_ = SequenceFromOffset(au_base_seq_, max_offset);
        has_last_seq_ = true;
    }
    stats_.access_units_dropped_incomplete++;
    need_keyframe_ = true;
    packet_count_ = 0;
    au_state_ = AuState::kNone;
}

void H264Depacketizer::StartAccessUnit(std::uint32_t timestamp) noexcept {
    au_state_ = AuState::kBuffering;
    au_timestamp_ = timestamp;
    has_base_seq_ = false;
    au_base_seq_ = 0;
    packet_count_ = 0;
}

std::int16_t H264Depacketizer::PrefixGap() const noexcept {
    return has_last_seq_ ? static_cast<std::int16_t>(
        static_cast<std::uint16_t>(packets_[0].sequence_number - static_cast<std::uint16_t>(last_seq_ + 1))) : 0;
}

void H264Depacketizer::AccountPrefixGap() noexcept {
    if (const auto gap = PrefixGap(); gap > 0) {
        stats_.packets_lost += static_cast<std::uint64_t>(gap);
        need_keyframe_ = true;
    }
}

bool H264Depacketizer::TryEmitAccessUnit(H264AccessUnit& out, std::size_t& used) {
    if (au_state_ != AuState::kBuffering || packet_count_ == 0) {
        return false;
    }
    const std::int32_t min_offset = packets_[0].offset;
    const std::int32_t max_offset = packets_[packet_count_ - 1].offset;

    std::size_t marker_count = 0;
    std::size_t marker_index = 0;
    for (std::size_t i = 0; i < packet_count_; ++i) {
        if (packets_[i].marker) {
            ++marker_count;
            marker_index = i;
        }
    }
    if (marker_count == 0) {
        return false;
    }
    if (marker_count > 1 || marker_index + 1 != packet_count_) {
        InvalidateAccessUnit();
        return false;
    }
    const std::uint64_t span = static_cast<std::uint64_t>(max_offset - min_offset) + 1;
    if (span != packet_count_) {
        return false;
    }
    // 最小序列号包若是 FU-A 续片，可能只是乱序导致起始分片尚未到达，继续等待；
    // 到下一时间戳仍未补齐时在 DropBufferedAccessUnit 中作废并计入畸形。
    {
        const auto& first_payload = packets_[0].payload;
        if ((first_payload[0] & 0x1F) == kNaluTypeFuA &&
            (first_payload[1] & 0x80) == 0) {
            return false;
        }
    }

    std::size_t nalu_count = 0;
    bool in_fu = false;
    std::uint8_t fu_type = 0;
    auto& assembled = out.nalus;
    auto next_nalu = [&assembled, &nalu_count]() -> std::vector<std::uint8_t>& {
        if (nalu_count >= assembled.size()) {
            assembled.emplace_back();
        }
        auto& nalu = assembled[nalu_count];
        nalu.clear();
        return nalu;
    };
    bool ok = true;
    for (std::size_t i = 0; i < packet_count_ && ok; ++i) {
        const auto& payload = packets_[i].payload;
        const std::uint8_t first = payload[0];
        const std::uint8_t type = first & 0x1F;
        if (type != kNaluTypeFuA) {
            if (in_fu) {
                ok = false;
                break;
            }
            auto& nalu = next_nalu();
            nalu.insert(nalu.end(), payload.begin(), payload.end());
            ++nalu_count;
            continue;
        }
        const std::uint8_t fu_header = payload[1];
        const bool start = (fu_header & 0x80) != 0;
        const bool end = (fu_header & 0x40) != 0;
        const std::uint8_t inner_type = fu_header & 0x1F;
        if (start) {
            if (in_fu) {
                ok = false;
                break;
            }
            in_fu = true;
            fu_type = inner_type;
            auto& nalu = next_nalu();
            nalu.push_back(static_cast<std::uint8_t>((first & 0xE0) | fu_type));
            nalu.insert(nalu.end(), payload.begin() + 2, payload.end());
            if (end) {
                ++nalu_count;
                in_fu = false;
            }
        } else {
            if (!in_fu || inner_type != fu_type) {
                ok = false;
                break;
            }
            auto& nalu = assembled[nalu_count];
            nalu.insert(nalu.end(), payload.begin() + 2, payload.end());
            if (end) {
                ++nalu_count;
                in_fu = false;
            }
        }
    }
    if (ok && in_fu) {
        ok = false;
    }
    if (!ok) {
        stats_.packets_malformed++;
        InvalidateAccessUnit();
        return false;
    }

    bool keyframe = false;
    bool has_sps = false;
    bool has_pps = false;
    for (std::size_t i = 0; i < nalu_count; ++i) {
        const auto& nalu = assembled[i];
        if (nalu.empty()) {
            continue;
        }
        switch (nalu[0] & 0x1F) {
            case kNaluTypeIdr:
                keyframe = true;
                break;
            case kNaluTypeSps:
                has_sps = true;
                break;
            case kNaluTypePps:
                has_pps = true;
                break;
            default:
                break;
        }
    }

    const auto gap = PrefixGap();
    // A sequence gap can hide the first slice even if the received suffix is
    // contiguous and marked. A fresh in-band SPS/PPS/IDR is the one safe restart
    // after a whole-AU gap; otherwise wait for the missing prefix or next AU.
    const bool restart = keyframe && has_sps && has_pps &&
                         (assembled.front().front() & 0x1f) == kNaluTypeSps;
    if (gap < 0 || (gap > 0 && !restart && !need_keyframe_)) return false;
    AccountPrefixGap();
    last_seq_ = SequenceFromOffset(au_base_seq_, max_offset);
    has_last_seq_ = true;
    if (need_keyframe_ && !keyframe) {
        stats_.access_units_dropped_non_keyframe++;
        au_state_ = AuState::kFinalized;
        return false;
    }

    used = nalu_count;
    out.timestamp = au_timestamp_;
    out.ssrc = ssrc_;
    out.keyframe = keyframe;
    out.has_sps = has_sps;
    out.has_pps = has_pps;
    stats_.access_units_emitted++;
    need_keyframe_ = false;
    au_state_ = AuState::kFinalized;
    return true;
}

}  // namespace livemesh::protocol
