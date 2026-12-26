#include "livemesh/rtc/media_framing.hpp"
#include "livemesh/protocol/aac_rtp.hpp"
#include "livemesh/rtc/transport.hpp"

#include <algorithm>
#include <bit>
#include <cstdlib>
#include <numeric>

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

std::int64_t NtpDeltaUs(std::uint64_t stamp, std::uint64_t origin) {
    const auto diff = stamp - origin;
    const auto whole = std::bit_cast<std::int32_t>(static_cast<std::uint32_t>(diff >> 32));
    return static_cast<std::int64_t>(whole) * 1'000'000 +
           static_cast<std::int64_t>(((diff & 0xffffffffu) * 1'000'000) >> 32);
}

std::int64_t RtpDeltaUs(std::uint32_t stamp, std::uint32_t origin, std::uint32_t rate) {
    return static_cast<std::int64_t>(std::bit_cast<std::int32_t>(stamp - origin)) * 1'000'000 / rate;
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

bool RtpTime::Fresh(Clock::time_point now) const {
    return has_report() && now >= received_ && now - received_ <= std::chrono::seconds(3);
}

bool RtpTime::Observe(const protocol::RtcpSenderReport& report, SenderEpoch& epoch, Clock::time_point now) {
    if (!rate_ || !report.ntp_timestamp || ((started_ || has_report()) && report.sender_ssrc != ssrc_))
        return false;
    if (has_report()) {
        const auto elapsed = NtpDeltaUs(report.ntp_timestamp, last_ntp_);
        const auto ticks = RtpDeltaUs(report.rtp_timestamp, report_timestamp_, rate_);
        if (elapsed <= 0 || now < received_ || std::abs(ticks - elapsed) > 100'000) return false;
    }
    const auto mapped = started_ ? first_us_ + static_cast<std::int64_t>(elapsed_ * 1'000'000 / rate_) +
                                       RtpDeltaUs(report.rtp_timestamp, last_, rate_) + correction_us_
                                 : static_cast<std::int64_t>(report.rtp_timestamp) * 1'000'000 / rate_;
    if (!epoch.ntp) epoch = {report.ntp_timestamp, mapped};
    const auto expected = epoch.pts_us + NtpDeltaUs(report.ntp_timestamp, epoch.ntp);
    auto error = expected - mapped;
    if (!started_ && !has_report()) {
        // Late joining may see different rollover counts on the 90 and 48 kHz
        // tracks. Their possible phase differences are multiples of this period.
        constexpr auto rate_lcm = std::lcm(kVideoRtpClockRate, kAudioRtpClockRate);
        constexpr auto period_us = (1LL << 32) * 1'000'000 / rate_lcm;
        const auto cycles = (error + (error < 0 ? -period_us / 2 : period_us / 2)) / period_us;
        error -= cycles * period_us;
    }
    if (std::abs(error) > 250'000) return false;
    last_ntp_ = report.ntp_timestamp;
    received_ = now;
    report_timestamp_ = report.rtp_timestamp;
    ssrc_ = report.sender_ssrc;
    return true;
}

std::int64_t RtpTime::Presentation(std::uint32_t timestamp, std::uint32_t ssrc,
                                   const SenderEpoch& epoch, Clock::time_point now) {
    if (!rate_) return 0;
    if (!started_ || ssrc_ != ssrc) {
        if (ssrc_ != ssrc) *this = RtpTime(rate_);
        first_us_ = Fresh(now) && epoch.ntp
            ? epoch.pts_us + NtpDeltaUs(last_ntp_, epoch.ntp) + RtpDeltaUs(timestamp, report_timestamp_, rate_)
            : static_cast<std::int64_t>(timestamp) * 1'000'000 / rate_;
    }
    const auto estimated = first_us_ + Update(timestamp, ssrc) + correction_us_;
    if (Fresh(now) && epoch.ntp) {
        const auto target = epoch.pts_us + NtpDeltaUs(last_ntp_, epoch.ntp) +
                            RtpDeltaUs(timestamp, report_timestamp_, rate_);
        // Slew by at most one millisecond per access unit; never jump to an arrival clock.
        const auto adjustment = std::clamp<std::int64_t>(target - estimated, -1000, 1000);
        correction_us_ += adjustment;
        last_pts_us_ = std::max(last_pts_us_, estimated + adjustment);
    } else {
        last_pts_us_ = std::max(last_pts_us_, estimated);
    }
    return last_pts_us_;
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
