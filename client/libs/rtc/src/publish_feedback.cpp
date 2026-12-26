#include "livemesh/rtc/publish_feedback.hpp"

#include "livemesh/protocol/aac_rtp.hpp"

#include <algorithm>
#include <array>
#include <bit>
#include <ratio>
#include <vector>

namespace livemesh::rtc {
namespace {
using namespace std::chrono_literals;
using namespace protocol;

struct CachedPacket {
    std::array<std::uint8_t, kRtpSendLimit> data;
    Clock::time_point sent_at{};
    std::int64_t sequence = 0;
    std::uint16_t size = 0;
    std::uint8_t attempts = 0;
};

constexpr auto kReportPeriod = 1s;
constexpr auto kReportExpiry = 3 * kReportPeriod;
// The first missing 1s feedback window interrupts a streak. Allow delivery skew
// up to half a report period; it need not expire the last telemetry sample.
constexpr auto kConsecutiveReportGap = kReportPeriod + 500ms;

struct SrAnchor {
    std::uint32_t lsr = 0;
    Clock::time_point sent_at{};
};

struct ReceivedReport {
    PublishReportSample sample;
    Clock::time_point received_at;
    std::uint32_t receiver, highest, dlsr;
    std::optional<Clock::time_point> sr_at;
};

struct Track {
    std::uint32_t ssrc;
    std::vector<CachedPacket> history;
    std::int64_t sequence = 0;
    std::uint64_t packets = 0, payload_bytes = 0;
    std::optional<Clock::time_point> last_sr;
    std::array<SrAnchor, 4> anchors{};  // At most four SRs fall within [now - 3s, now].
    std::size_t next_anchor = 0;
    std::optional<ReceivedReport> report;

    FeedbackState StateAt(Clock::time_point now) const {
        if (!report || now < report->received_at) return FeedbackState::Missing;
        return now - report->received_at <= kReportExpiry ? FeedbackState::Fresh : FeedbackState::Stale;
    }

    bool ReadReport(const RtcpReceiverReport& rr, Clock::time_point now) {
        if (report && now <= report->received_at) return false;
        const bool same_receiver = report && rr.sender_ssrc == report->receiver;
        if (report && !same_receiver && StateAt(now) == FeedbackState::Fresh) return false;
        // A receiver's highest RTP sequence advances with its report interval.
        // Compare it in serial order even across uint32_t rollover.
        if (same_receiver && std::bit_cast<std::int32_t>(rr.extended_highest_sequence - report->highest) <= 0)
            return false;
        ReceivedReport next{{rr.fraction_lost, rr.cumulative_lost, rr.jitter, std::nullopt},
                            now, rr.sender_ssrc, rr.extended_highest_sequence, rr.dlsr, std::nullopt};
        if (rr.lsr != 0) {
            const auto anchor = std::ranges::find(anchors, rr.lsr, &SrAnchor::lsr);
            if (anchor == anchors.end() || now < anchor->sent_at || now - anchor->sent_at > kReportExpiry)
                return false;
            if (same_receiver && report->sr_at && (anchor->sent_at < *report->sr_at ||
                (anchor->sent_at == *report->sr_at && rr.dlsr < report->dlsr))) return false;
            next.sr_at = anchor->sent_at;
            using ClockUnits = std::chrono::duration<std::int64_t, std::ratio<1, 65'536>>;
            const auto delay = ClockUnits{rr.dlsr};
            const auto elapsed = now - anchor->sent_at;
            if (elapsed >= delay)
                next.sample.rtt_us = std::chrono::duration_cast<std::chrono::microseconds>(elapsed - delay).count();
        } else if (rr.dlsr != 0 || (same_receiver && report->sr_at)) {
            return false;  // Invalid pair, or an RR older than the first SR the receiver saw.
        }
        report = next;
        return true;
    }

    Track(std::uint32_t source, std::size_t capacity) : ssrc(source), history(capacity) {}

    std::int64_t Extend(std::uint16_t seq) const {
        if (!packets) return seq;
        const auto delta = static_cast<std::uint16_t>(seq - static_cast<std::uint16_t>(sequence));
        return sequence + std::bit_cast<std::int16_t>(delta);
    }

    CachedPacket& Slot(std::int64_t extended) {
        return history[static_cast<std::uint64_t>(extended) % history.size()];
    }
};

// The newest send time in each millisecond ages the whole bucket, so the
// rolling window can retain bytes for <1ms extra but never releases early.
struct ResendBudget {
    struct Bucket {
        Clock::time_point latest{};
        std::uint64_t bytes = 0;
    };
    std::array<Bucket, 1001> buckets{};
    std::size_t head = 0, count = 0;
    std::uint64_t bytes = 0;

    bool Allows(std::uint64_t size, std::uint32_t video_kbps, Clock::time_point now) {
        while (count && now - buckets[head].latest >= 1s) {
            bytes -= buckets[head].bytes;
            head = (head + 1) % buckets.size();
            --count;
        }
        constexpr std::uint64_t audio_kbps = 96;
        constexpr std::uint64_t bytes_per_kbps_at_twenty_percent = 25;
        return bytes + size <= (video_kbps + audio_kbps) * bytes_per_kbps_at_twenty_percent;
    }

    void Spend(std::uint64_t size, Clock::time_point now) {
        if (count) {
            auto& last = buckets[(head + count - 1) % buckets.size()];
            if (std::chrono::floor<std::chrono::milliseconds>(last.latest) ==
                std::chrono::floor<std::chrono::milliseconds>(now)) {
                last.latest = now;
                last.bytes += size;
                bytes += size;
                return;
            }
        }
        buckets[(head + count) % buckets.size()] = {now, size};
        ++count;
        bytes += size;
    }
};

struct BitrateControl {
    const std::uint32_t maximum;
    std::uint32_t target;
    std::optional<Clock::time_point> last_change;
    std::uint8_t high_loss = 0;
    std::size_t low_count = 0;
    std::array<PublishReportSample, 5> low{};

    explicit BitrateControl(std::uint32_t configured) : maximum(configured), target(configured) {}

    void Observe(const PublishReportSample& sample, Clock::time_point now, bool consecutive) {
        if (!consecutive) ResetStreaks();
        const auto fraction = 100u * sample.fraction_lost;
        if (fraction >= 5 * 256) {
            low_count = 0;
            if (high_loss < 2) ++high_loss;
        } else {
            high_loss = 0;
            if (fraction >= 256 || !sample.rtt_us) {
                low_count = 0;
            } else if (low_count < low.size()) {
                low[low_count++] = sample;
            } else {
                std::move(low.begin() + 1, low.end(), low.begin());
                low.back() = sample;
            }
        }
        if (last_change && now - *last_change < 2s) return;
        auto proposed = target;
        if (high_loss == 2) {
            const auto reduced = static_cast<std::uint32_t>(std::uint64_t{target} * 4 / 5);
            proposed = std::max(std::min(300u, maximum), reduced);
        } else if (low_count == low.size() && !Rising(&PublishReportSample::jitter) &&
                   !Rising(&PublishReportSample::rtt_us)) {
            proposed += std::min(50u, maximum - target);
        }
        if (proposed != target) {
            target = proposed;
            last_change = now;
            ResetStreaks();
        }
    }

private:
    void ResetStreaks() { high_loss = 0; low_count = 0; }

    template <typename Value>
    bool Rising(Value PublishReportSample::* field) const {
        // Two increasing steps and a higher ending level distinguish a continued
        // increase from a single jump between otherwise steady reports.
        std::size_t increases = 0;
        for (std::size_t i = 1; i < low.size(); ++i)
            if (low[i].*field > low[i - 1].*field) ++increases;
        return increases >= 2 && (low.back().*field > low.front().*field);
    }
};
}  // namespace

struct PublishFeedback::Impl {
    Track video, audio;
    BitrateControl bitrate;
    PublishFeedbackStats stats;
    ResendBudget budget;
    std::optional<Clock::time_point> last_pli, video_paid_until;
    bool idr_pending = false;

    // A successful MFT rate readback doesn't bound the actual output, especially
    // under repeated IDR requests. Charge complete original payloads in units of
    // time at their target rate. Allow short bursts, but cap catch-up after IDR.
    void ChargeVideo(std::size_t bytes, Clock::time_point now) {
        stats.video_payload_bytes += bytes;
        if (!bitrate.target || bitrate.target == bitrate.maximum) return;
        const auto duration = std::chrono::microseconds((bytes * 8000 + bitrate.target - 1) / bitrate.target);
        const auto start = std::max(now, video_paid_until.value_or(now));
        video_paid_until = std::min(now + 250ms, start + duration);
    }

    Impl(std::uint32_t video_ssrc, std::uint32_t audio_ssrc, std::uint32_t configured)
        : video(video_ssrc, 1024), audio(audio_ssrc, 128), bitrate(configured) {}

    Track* FindTrack(std::uint32_t ssrc) {
        if (ssrc == video.ssrc) return &video;
        if (ssrc == audio.ssrc) return &audio;
        return nullptr;
    }
};

PublishFeedback::PublishFeedback(std::uint32_t video_ssrc, std::uint32_t audio_ssrc,
                                 std::uint32_t configured_video_kbps)
    : impl_(std::make_unique<Impl>(video_ssrc, audio_ssrc, configured_video_kbps)) {}
PublishFeedback::~PublishFeedback() = default;

void PublishFeedback::OnSent(Bytes packet, Clock::time_point now) {
    // Association only accepts the fixed RTP header. Reject extension/CSRC/padding
    // before parsing so this hot path never allocates inside parse_rtp_header.
    if (packet.size() <= kRtpFixedHeaderSize || packet.size() > kRtpSendLimit ||
        packet.front() != (kRtpVersion << 6)) return;
    const auto parsed = parse_rtp_header(packet);
    if (!parsed.ok()) return;
    auto* track = impl_->FindTrack(parsed.header.ssrc);
    if (!track) return;
    const bool video = track == &impl_->video;
    if (parsed.header.payload_type != (video ? kH264RtpPayloadType : kAacRtpPayloadType)) return;
    const auto bytes = packet.size() - kRtpFixedHeaderSize;
    const auto extended = track->Extend(parsed.header.sequence_number);
    if (!track->packets || extended > track->sequence) {
        track->sequence = extended;
        auto& slot = track->Slot(extended);
        std::ranges::copy(packet, slot.data.begin());
        slot.sent_at = now;
        slot.sequence = extended;
        slot.size = static_cast<std::uint16_t>(packet.size());
        slot.attempts = 0;
    }
    ++track->packets;
    track->payload_bytes += bytes;
    if (video) impl_->ChargeVideo(bytes, now);
}

bool PublishFeedback::CanEncodeVideo(Clock::time_point now) const {
    return impl_->idr_pending || impl_->bitrate.target == impl_->bitrate.maximum ||
           !impl_->video_paid_until || *impl_->video_paid_until <= now + 50ms;
}

std::optional<RtcpSenderReport> PublishFeedback::PollSr(bool video, Clock::time_point now,
                                                        std::int64_t capture_us, std::uint64_t ntp) const {
    const auto& track = video ? impl_->video : impl_->audio;
    if (!track.packets || (track.last_sr && now - *track.last_sr < kReportPeriod)) return std::nullopt;
    const auto ticks = rtp_timestamp_from_micros(std::max<std::int64_t>(capture_us, 0),
                                                video ? kVideoRtpClockRate : kAudioRtpClockRate);
    return RtcpSenderReport{track.ssrc, ntp, ticks, static_cast<std::uint32_t>(track.packets),
                            static_cast<std::uint32_t>(track.payload_bytes)};
}

void PublishFeedback::OnSrSent(const RtcpSenderReport& sr, Clock::time_point now) {
    auto* track = impl_->FindTrack(sr.sender_ssrc);
    if (!track || !track->packets || (track->last_sr && now - *track->last_sr < kReportPeriod)) return;
    track->last_sr = now;
    track->anchors[track->next_anchor] = {static_cast<std::uint32_t>(sr.ntp_timestamp >> 16), now};
    track->next_anchor = (track->next_anchor + 1) % track->anchors.size();
    ++impl_->stats.sr;
}
void PublishFeedback::OnFeedback(const RtcpPacket& packet, Clock::time_point now,
                                 const std::function<bool(Bytes)>& resend) {
    if (const auto* rr = std::get_if<RtcpReceiverReport>(&packet)) {
        auto* track = impl_->FindTrack(rr->media_ssrc);
        if (!track || !track->packets) return;
        const bool consecutive = track->report && now >= track->report->received_at &&
                                 now - track->report->received_at <= kConsecutiveReportGap &&
                                 rr->sender_ssrc == track->report->receiver;
        if (!track->ReadReport(*rr, now)) return;
        ++impl_->stats.rr;
        if (track == &impl_->video) impl_->bitrate.Observe(track->report->sample, now, consecutive);
        return;
    }
    if (const auto* pli = std::get_if<RtcpPli>(&packet)) {
        if (!impl_->video.packets || pli->media_ssrc != impl_->video.ssrc) return;
        ++impl_->stats.pli;
        if (impl_->idr_pending || (impl_->last_pli && now - *impl_->last_pli < 500ms)) {
            ++impl_->stats.pli_limited;
            return;
        }
        impl_->last_pli = now;
        impl_->idr_pending = true;
        return;
    }
    const auto* nack = std::get_if<RtcpNack>(&packet);
    if (!nack) return;
    auto* track = impl_->FindTrack(nack->media_ssrc);
    if (!track || !track->packets) return;
    const auto sequences = expand_rtcp_nack(*nack);
    if (!sequences) return;
    auto& count = impl_->stats;
    ++count.nack;
    for (const auto seq : std::span(sequences->sequences).first(sequences->count)) {
        const auto extended = track->Extend(seq);
        auto& slot = track->Slot(extended);
        if (extended > track->sequence || track->sequence - extended >=
                static_cast<std::int64_t>(track->history.size()) || slot.size == 0 ||
            slot.sequence != extended || now < slot.sent_at || now - slot.sent_at >= 500ms) {
            ++count.miss;
            continue;
        }
        if (slot.attempts >= 2 || !impl_->budget.Allows(slot.size, impl_->bitrate.target, now)) {
            ++count.limited;
            continue;
        }
        ++slot.attempts;
        if (!resend || !resend(Bytes(slot.data.data(), slot.size))) {
            ++count.rtx_failed;
            continue;
        }
        impl_->budget.Spend(slot.size, now);
        ++count.rtx;
        count.rtx_bytes += slot.size;
        ++track->packets;
        track->payload_bytes += slot.size - kRtpFixedHeaderSize;
    }
}
bool PublishFeedback::TakeIdr() {
    if (!impl_->idr_pending) return false;
    impl_->idr_pending = false;
    ++impl_->stats.idr_requests;
    return true;
}
std::uint32_t PublishFeedback::target_kbps() const { return impl_->bitrate.target; }
const PublishFeedbackStats& PublishFeedback::stats() const { return impl_->stats; }
FeedbackState PublishFeedback::feedback_state(bool video, Clock::time_point now) const {
    return (video ? impl_->video : impl_->audio).StateAt(now);
}
std::optional<PublishReportSample> PublishFeedback::report(bool video, Clock::time_point now) const {
    const auto& track = video ? impl_->video : impl_->audio;
    if (track.StateAt(now) != FeedbackState::Fresh) return std::nullopt;
    return track.report->sample;
}
}  // namespace livemesh::rtc
