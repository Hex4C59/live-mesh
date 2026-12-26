#pragma once

#include "livemesh/protocol/rtcp.hpp"
#include "livemesh/rtc/media_framing.hpp"
#include "livemesh/rtc/transport.hpp"

#include <cstdint>
#include <functional>
#include <memory>
#include <optional>

namespace livemesh::rtc {

enum class FeedbackState { Missing, Fresh, Stale };

struct PublishReportSample {
    std::uint8_t fraction_lost = 0;  // 1/256 units.
    std::int32_t cumulative_lost = 0;
    std::uint32_t jitter = 0;  // RTP clock ticks for the reported track.
    std::optional<std::uint64_t> rtt_us;
};

struct PublishFeedbackStats {
    // Confirmed SR sends, admitted RR windows, and well-formed NACK/PLI for active tracks.
    std::uint64_t sr = 0, rr = 0, nack = 0, pli = 0;
    // RTX bytes include RTP headers; failed callback attempts are not charged to the byte budget.
    std::uint64_t rtx = 0, rtx_bytes = 0, rtx_failed = 0;
    std::uint64_t miss = 0, limited = 0, pli_limited = 0;
    // Original video RTP payload only; IDR requests count TakeIdr, not encoded IDRs.
    std::uint64_t video_payload_bytes = 0, idr_requests = 0;
};

// State for one publication on its single worker. No socket or clock ownership.
class PublishFeedback {
public:
    PublishFeedback(std::uint32_t video_ssrc, std::uint32_t audio_ssrc,
                    std::uint32_t configured_video_kbps);
    ~PublishFeedback();

    // Supply only successful original sends, in packetization order.
    void OnSent(Bytes packet, Clock::time_point now);
    // capture_us is current time in the common clock used for both input PTS.
    // Supply the NTP timestamp sampled at the same instant for both tracks.
    [[nodiscard]] std::optional<protocol::RtcpSenderReport> PollSr(
        bool video, Clock::time_point now, std::int64_t capture_us, std::uint64_t ntp) const;
    // Commit the report returned by PollSr only after its UDP send succeeds.
    void OnSrSent(const protocol::RtcpSenderReport& sr, Clock::time_point now);
    // resend sends the exact original datagram. Do not route it through OnSent.
    void OnFeedback(const protocol::RtcpPacket& packet, Clock::time_point now,
                    const std::function<bool(Bytes)>& resend);
    [[nodiscard]] bool TakeIdr();
    // Gate raw video only after a feedback-driven reduction. Pending PLI wins.
    [[nodiscard]] bool CanEncodeVideo(Clock::time_point now) const;

    [[nodiscard]] std::uint32_t target_kbps() const;
    [[nodiscard]] const PublishFeedbackStats& stats() const;
    [[nodiscard]] FeedbackState feedback_state(bool video, Clock::time_point now) const;
    [[nodiscard]] std::optional<PublishReportSample> report(bool video, Clock::time_point now) const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

}  // namespace livemesh::rtc
