#include "livemesh/rtc/media_framing.hpp"
#include "livemesh/protocol/aac_rtp.hpp"
#include "livemesh/rtc/transport.hpp"

#include <algorithm>
#include <array>
#include <bit>

namespace livemesh::rtc {
namespace {
using namespace protocol;

bool FirstParameterSets(Bytes config, Bytes& sps, Bytes& pps) {
    if (config.size() < 7 || config[0] != 1 || (config[4] & 3) != 3) return false;
    auto data = config.subspan(5);
    const auto read = [&data](std::size_t count, Bytes& first, std::uint8_t type) {
        for (std::size_t i = 0; i < count; ++i) {
            if (data.size() < 2) return false;
            const std::size_t length = (static_cast<unsigned>(data[0]) << 8) | data[1];
            data = data.subspan(2);
            if (!length || length > data.size() || (data.front() & 0x1f) != type) return false;
            if (i == 0) first = data.first(length);
            data = data.subspan(length);
        }
        return !first.empty();
    };
    const auto sps_count = data.front() & 0x1f;
    data = data.subspan(1);
    if (!read(sps_count, sps, kNaluTypeSps) || data.empty()) return false;
    const auto pps_count = data.front();
    data = data.subspan(1);
    return read(pps_count, pps, kNaluTypePps);
}

std::uint32_t ReadLength(Bytes b) {
    return (static_cast<std::uint32_t>(b[0]) << 24) | (static_cast<std::uint32_t>(b[1]) << 16) |
           (static_cast<std::uint32_t>(b[2]) << 8) | b[3];
}
}  // namespace

VideoRtpOutput::VideoRtpOutput(std::uint32_t ssrc, std::uint16_t sequence)
    : packetizer_({ssrc, sequence, kRtpSendLimit}) {
    nalus_.reserve(kMaxPacketsPerAccessUnit + 2);
    packets_.reserve(kMaxPacketsPerAccessUnit);
}

std::span<const std::vector<std::uint8_t>> VideoRtpOutput::Packetize(
    Bytes avcc, Bytes config, std::int64_t pts_us) {
    nalus_.resize(2);  // prefix slots for SPS/PPS; the encoder's AVCC contains neither
    bool idr = false;
    std::size_t packets_needed = 0;
    const auto fits = [&packets_needed](Bytes nalu) {
        constexpr auto single = kRtpSendLimit - kRtpFixedHeaderSize;
        constexpr auto fragment = single - kRtpFuAOverhead;
        packets_needed += nalu.size() <= single ? 1 : (nalu.size() - 1 + fragment - 1) / fragment;
        return packets_needed <= kMaxPacketsPerAccessUnit;
    };
    while (!avcc.empty()) {
        if (avcc.size() < 4) return {};
        const auto length = ReadLength(avcc);
        avcc = avcc.subspan(4);
        if (length == 0 || length > avcc.size()) return {};
        const auto nalu = avcc.first(length);
        avcc = avcc.subspan(length);
        const auto type = nalu[0] & 0x1f;
        if (type == kNaluTypeSps || type == kNaluTypePps) continue;
        if (!fits(nalu)) return {};
        idr = idr || type == kNaluTypeIdr;
        nalus_.push_back(nalu);
    }
    if (nalus_.size() == 2) return {};
    if (idr && (!FirstParameterSets(config, nalus_[0], nalus_[1]) ||
                !fits(nalus_[0]) || !fits(nalus_[1]))) return {};
    const auto all = std::span<const Bytes>(nalus_);
    std::size_t used = 0;
    const auto ts = rtp_timestamp_from_micros(std::max<std::int64_t>(pts_us, 0), kVideoRtpClockRate);
    if (packetizer_.Packetize(idr ? all : all.subspan(2), ts, packets_, used) !=
        H264PacketizeStatus::Ok) return {};
    return {packets_.data(), used};
}

std::int64_t RtpTime::Update(std::uint32_t timestamp, std::uint32_t ssrc) {
    if (!started_ || ssrc != ssrc_) {
        started_ = true;
        ssrc_ = ssrc;
        last_ = timestamp;
        elapsed_ = 0;
    } else {
        const auto delta = std::bit_cast<std::int32_t>(timestamp - last_);
        if (delta > 0) {
            elapsed_ += static_cast<std::uint32_t>(delta);
            last_ = timestamp;
        }
    }
    return rate_ == 0 ? 0 : static_cast<std::int64_t>(elapsed_ / rate_ * 1'000'000 +
                                  (elapsed_ % rate_) * 1'000'000 / rate_);
}

std::uint32_t AacRtpTime::Next(std::int64_t first_pts_us) {
    if (!started_) {
        next_ = rtp_timestamp_from_micros(std::max<std::int64_t>(first_pts_us, 0), kAudioRtpClockRate);
        started_ = true;
    }
    const auto current = next_;
    next_ += kAacSamplesPerFrame;
    return current;
}
}  // namespace livemesh::rtc
