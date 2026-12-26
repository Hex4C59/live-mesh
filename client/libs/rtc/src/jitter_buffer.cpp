#include "livemesh/rtc/jitter_buffer.hpp"

#include "livemesh/protocol/aac_rtp.hpp"
#include "livemesh/protocol/h264_rtp.hpp"

#include <algorithm>
#include <bit>
#include <cmath>
#include <limits>

namespace livemesh::rtc {
namespace {
using namespace std::chrono_literals;
constexpr auto kMinTarget = 60ms;
constexpr auto kMaxTarget = 200ms;
constexpr auto kIdleTimeout = 500ms;
constexpr auto kMaxTimestampJump = 500ms;
constexpr auto kReorderGrace = 10ms;
constexpr auto kRetryInterval = 20ms;
constexpr auto kMinRepairTime = 10ms;
}

JitterBuffer::JitterBuffer(bool video, std::uint32_t receiver_ssrc)
    : slots_(video ? 1024 : 128),
      payload_type_(video ? protocol::kH264RtpPayloadType : protocol::kAacRtpPayloadType),
      clock_rate_(video ? protocol::kVideoRtpClockRate : protocol::kAudioRtpClockRate),
      receiver_ssrc_(receiver_ssrc) {}

JitterBuffer::Slot& JitterBuffer::At(Sequence sequence) {
    return slots_[static_cast<std::size_t>(sequence) & (slots_.size() - 1)];
}

Clock::time_point JitterBuffer::Deadline(Timestamp timestamp) const {
    const auto offset = std::chrono::microseconds((timestamp - anchor_timestamp_) * 1'000'000 /
                                                  clock_rate_);
    return anchor_arrival_ + offset + effective_target_;
}

void JitterBuffer::RecordGaps(Sequence first, Sequence after, Timestamp successor,
                              Clock::time_point now) {
    auto estimate = successor;
    auto step = Timestamp{0};
    if (payload_type_ == protocol::kAacRtpPayloadType) {
        step = protocol::kAacSamplesPerFrame;
        estimate -= (after - first) * step;
    } else if (first > highest_ && !At(highest_).marker) {
        // The predecessor did not close its access unit. Missing fragments may belong to it.
        estimate = highest_timestamp_;
    }
    for (auto sequence = first; sequence < after; ++sequence, estimate += step) {
        auto& slot = At(sequence);
        slot.sequence = sequence;
        slot.state = SlotState::Missing;
        slot.timestamp = estimate;
        slot.requests = 0;
        slot.request_at = now + kReorderGrace;
        ++stats_.gaps;
    }
}

void JitterBuffer::ClearSlots() {
    for (auto& slot : slots_) slot.state = SlotState::Empty;
    stats_.queued = 0;
}

bool JitterBuffer::Retired(std::uint32_t ssrc) const {
    return std::find(retired_.begin(), retired_.end(), std::optional{ssrc}) != retired_.end();
}

void JitterBuffer::ClearIfIdle(Clock::time_point now) {
    if (!ssrc_ || now - last_arrival_ < kIdleTimeout) return;
    ClearSlots();
    ssrc_.reset();
    ++epoch_;
}

void JitterBuffer::Start(std::uint32_t ssrc, Sequence sequence, Timestamp timestamp,
                         Clock::time_point now, bool allow_earlier) {
    ClearSlots();
    if (last_source_ != ssrc) {
        if (last_source_) {
            retired_[next_retired_] = last_source_;
            next_retired_ = (next_retired_ + 1) % retired_.size();
        }
        first_ = sequence;
        received_ = prior_expected_ = prior_received_ = 0;
        sender_timing_.reset();
        next_rr_ = now + 1s;
    } else {
        // A playout epoch isn't an RTP source change. Preserve cumulative
        // wire count and the existing SR reference, but don't use the pause
        // itself as an arrival jitter sample.
        previous_timestamp_ = timestamp;
        previous_arrival_ = now;
    }
    last_source_ = ssrc;
    ssrc_ = ssrc;
    ++epoch_;
    next_ = highest_ = sequence;
    anchor_timestamp_ = highest_timestamp_ = timestamp;
    anchor_arrival_ = now;
    target_ = effective_target_ = kMinTarget;
    repair_interval_.reset();
    next_decrease_ = now + 1s;
    playing_ = !allow_earlier;
    jitter_ticks_ = 0;
}

void JitterBuffer::CountArrival(Timestamp timestamp, Clock::time_point now) {
    if (received_ != 0) {
        const auto elapsed_ticks = std::chrono::duration<double>(now - previous_arrival_).count() *
                                   clock_rate_;
        const auto delta = std::abs(elapsed_ticks - static_cast<double>(timestamp - previous_timestamp_));
        jitter_ticks_ += (delta - jitter_ticks_) / 16;
    }
    ++received_;
    previous_timestamp_ = timestamp;
    previous_arrival_ = now;
}

void JitterBuffer::UpdateTarget(Timestamp timestamp, Clock::time_point now) {
    // A jitter allowance plus room for a repair, with a 60 ms floor absorbing
    // normal small fluctuations. A sudden near-deadline arrival can raise the
    // target faster than the RFC 3550 EWMA responds.
    const auto jitter_budget = 40ms + std::chrono::milliseconds(
        static_cast<std::int64_t>(std::ceil(5 * jitter_ticks_ * 1000 / clock_rate_)));
    const auto media_time = Deadline(timestamp) - effective_target_;
    const auto transit_budget = std::chrono::ceil<std::chrono::milliseconds>(now - media_time) + 15ms;
    const auto desired = std::clamp(std::max(jitter_budget, transit_budget), kMinTarget, kMaxTarget);
    if (desired > target_) {
        target_ = desired;
        next_decrease_ = now + 1s;
    } else if (now >= next_decrease_) {
        target_ = std::max(desired, target_ - 5ms);
        next_decrease_ = now + 250ms;
    }
    // The currently negotiated common budget never shrinks in Push. Tick applies
    // subsequent coordination, and accepted arrivals can raise their local budget now.
    effective_target_ = std::max(effective_target_, target_);
}

bool JitterBuffer::Push(Bytes packet, Clock::time_point now) {
    // The RTC transport accepts only the fixed RTP header (no CSRC, extension or padding).
    if (packet.size() <= protocol::kRtpFixedHeaderSize ||
        packet.size() > protocol::kMaxIncomingRtpPacketBytes || packet[0] != 0x80 ||
        (packet[1] & 0x7f) != payload_type_) return false;
    const auto header = protocol::parse_rtp_header(packet).header;
    if (Retired(header.ssrc)) return false;
    ClearIfIdle(now);
    Sequence sequence = header.sequence_number;
    Timestamp timestamp = header.timestamp;
    if (last_source_ != header.ssrc) {
        Start(header.ssrc, sequence, timestamp, now, true);
    } else {
        const auto delta = static_cast<std::uint16_t>(header.sequence_number - highest_);
        sequence = highest_ + std::bit_cast<std::int16_t>(delta);
        timestamp = highest_timestamp_ + std::bit_cast<std::int32_t>(
            header.timestamp - static_cast<std::uint32_t>(highest_timestamp_));
        const auto window = static_cast<Sequence>(slots_.size());
        const auto max_ticks = kMaxTimestampJump.count() * clock_rate_ / 1000;
        const auto time_jump = timestamp - highest_timestamp_;
        if (!ssrc_) {
            // RTP sequence is continuous within an SSRC, including across a transport pause.
            // A packet from the discarded epoch must not reanchor the clock backward.
            if (sequence <= highest_ || time_jump < 0) {
                ++stats_.late;
                return false;
            }
            Start(header.ssrc, sequence, timestamp, now, false);
        } else if (sequence >= next_ + window || (sequence > highest_ && time_jump > max_ticks)) {
            Start(header.ssrc, sequence, timestamp, now, false);
        } else if (time_jump < -max_ticks ||
                   (sequence < next_ && (playing_ || highest_ - sequence >= window))) {
            auto& old = At(sequence);
            if (old.sequence == sequence &&
                (old.state == SlotState::Delivered || old.state == SlotState::Late)) {
                ++stats_.duplicates;
            } else {
                ++stats_.late;
                if (old.sequence == sequence && old.state == SlotState::Expired) {
                    old.state = SlotState::Late;
                    CountArrival(timestamp, now);
                    UpdateTarget(timestamp, now);
                }
            }
            return false;
        } else if (sequence < next_) {
            if (now >= Deadline(timestamp)) {
                ++stats_.late;
                return false;
            }
            RecordGaps(sequence + 1, next_, At(next_).timestamp, now);
            next_ = first_ = sequence;
        }
    }
    auto& slot = At(sequence);
    const auto current = slot.sequence == sequence ? slot.state : SlotState::Empty;
    if (current == SlotState::Buffered) {
        ++stats_.duplicates;
        return false;
    }
    if (current == SlotState::Missing && now >= Deadline(std::min(timestamp, slot.timestamp))) {
        ++stats_.late;
        slot.state = SlotState::Expired;
        CountArrival(timestamp, now);
        if (now - Deadline(timestamp) > 10ms) UpdateTarget(timestamp, now);
        return false;
    }
    if (current == SlotState::Expired) {
        ++stats_.duplicates;
        return false;
    }
    if (sequence < highest_) ++stats_.reordered;
    if (sequence > highest_) {
        RecordGaps(highest_ + 1, sequence, timestamp, now);
        highest_ = sequence;
        highest_timestamp_ = timestamp;
    }
    slot.sequence = sequence;
    slot.timestamp = timestamp;
    slot.marker = header.marker;
    CountArrival(timestamp, now);
    UpdateTarget(timestamp, now);
    if (now >= Deadline(timestamp)) {
        // A forward packet may raise the budget, but must still fit within it.
        // Keep a terminal slot so the consumer sees the loss in sequence order.
        ++stats_.late;
        slot.state = SlotState::Expired;
        return false;
    }
    if (current == SlotState::Missing) {
        ++stats_.repaired;
        if (slot.requests == 1 && now > slot.first_request) {
            // A matching arrival might be natural reordering, not the retransmission.
            // Use the observation only to tighten the default retry timing; it is not RTT.
            const auto sample = std::chrono::ceil<std::chrono::milliseconds>(now - slot.first_request);
            repair_interval_ = std::max(sample, repair_interval_.value_or(kRetryInterval));
        }
    }
    slot.state = SlotState::Buffered;
    slot.arrival = now;
    slot.size = packet.size();
    std::copy(packet.begin(), packet.end(), slot.bytes.begin());
    ++stats_.queued;
    stats_.peak_queued = std::max(stats_.peak_queued, stats_.queued);
    last_arrival_ = now;
    return true;
}

void JitterBuffer::SendNack(Clock::time_point now, const Feedback& feedback) {
    if (!feedback) return;
    protocol::RtcpNack nack;
    nack.sender_ssrc = receiver_ssrc_;
    nack.media_ssrc = *ssrc_;
    Sequence last_pid = 0;
    std::size_t count = 0;
    // One bounded datagram per track per tick; expired gaps never consume feedback budget.
    for (auto seq = next_; seq <= highest_ && count < protocol::kRtcpMaxNackSequences; ++seq) {
        auto& slot = At(seq);
        if (slot.state != SlotState::Missing || slot.requests == 2 || now < slot.request_at)
            continue;
        auto remaining = kMinRepairTime;
        if (slot.requests == 1 && repair_interval_) {
            if (now - slot.first_request < *repair_interval_) continue;
            remaining = *repair_interval_;
        }
        if (Deadline(slot.timestamp) - now < remaining) continue;
        if (nack.entry_count != 0 && seq - last_pid <= 16) {
            nack.entries[nack.entry_count - 1].blp |= static_cast<std::uint16_t>(
                1u << (seq - last_pid - 1));
        } else {
            if (nack.entry_count == nack.entries.size()) break;
            nack.entries[nack.entry_count++].pid = static_cast<std::uint16_t>(seq);
            last_pid = seq;
        }
        ++count;
        if (slot.requests == 0) slot.first_request = now;
        ++slot.requests;
        slot.request_at = now + kRetryInterval;
    }
    if (count != 0) {
        ++stats_.nacks;
        feedback(nack);
    }
}

void JitterBuffer::Tick(Clock::time_point now, std::optional<std::chrono::milliseconds> common_target,
                        const Deliver& deliver, const Feedback& feedback, const Gap& on_gap) {
    ClearIfIdle(now);
    if (!ssrc_) return;
    effective_target_ = std::clamp(std::max(target_, common_target.value_or(target_)),
                                   kMinTarget, kMaxTarget);
    while (next_ <= highest_) {
        auto& slot = At(next_);
        if (now < Deadline(slot.timestamp)) break;
        playing_ = true;
        if (slot.state == SlotState::Buffered) {
            if (deliver) deliver(Bytes(slot.bytes).first(slot.size));
            slot.state = SlotState::Delivered;
            --stats_.queued;
        } else {
            if (on_gap) on_gap(static_cast<std::uint16_t>(next_));
            slot.state = slot.state == SlotState::Expired ? SlotState::Late : SlotState::Expired;
            ++stats_.lost;
        }
        ++next_;
    }
    SendNack(now, feedback);
    SendReceiverReport(now, feedback);
}

void JitterBuffer::SendReceiverReport(Clock::time_point now, const Feedback& feedback) {
    if (!feedback || now < next_rr_) return;
    const auto expected = highest_ - first_ + 1;
    const auto interval_expected = expected - prior_expected_;
    const auto interval_lost = interval_expected - (received_ - prior_received_);
    protocol::RtcpReceiverReport report;
    report.sender_ssrc = receiver_ssrc_;
    report.media_ssrc = *ssrc_;
    if (interval_expected > 0 && interval_lost > 0) {
        report.fraction_lost = static_cast<std::uint8_t>(
            std::min<std::int64_t>(255, interval_lost * 256 / interval_expected));
    }
    report.cumulative_lost = static_cast<std::int32_t>(
        std::clamp<std::int64_t>(expected - received_, -(1 << 23), (1 << 23) - 1));
    report.extended_highest_sequence = static_cast<std::uint32_t>(
        highest_ + (first_ < 0 ? 65'536 : 0));  // Startup may observe 0 before 65535.
    report.jitter = static_cast<std::uint32_t>(jitter_ticks_);
    if (sender_timing_) {
        report.lsr = static_cast<std::uint32_t>(sender_timing_->ntp >> 16);
        const auto elapsed = std::chrono::duration<double>(now - sender_timing_->arrival).count();
        report.dlsr = static_cast<std::uint32_t>(std::clamp(
            elapsed * 65536, 0.0, static_cast<double>(std::numeric_limits<std::uint32_t>::max())));
    }
    prior_expected_ = expected;
    prior_received_ = received_;
    next_rr_ = now + 1s;
    ++stats_.receiver_reports;
    feedback(report);
}

bool JitterBuffer::OnSenderReport(const protocol::RtcpSenderReport& report, Clock::time_point now) {
    ClearIfIdle(now);
    if (ssrc_ != report.sender_ssrc ||
        (sender_timing_ && report.ntp_timestamp <= sender_timing_->ntp)) return false;
    sender_timing_ = SenderTiming{report.ntp_timestamp, now};
    return true;
}
std::chrono::milliseconds JitterBuffer::QueueAge(Clock::time_point now) const {
    auto oldest = now;
    for (auto seq = next_; stats_.queued != 0 && seq <= highest_; ++seq) {
        const auto& slot = slots_[static_cast<std::size_t>(seq) & (slots_.size() - 1)];
        if (slot.state == SlotState::Buffered) oldest = std::min(oldest, slot.arrival);
    }
    return std::chrono::duration_cast<std::chrono::milliseconds>(now - oldest);
}

}  // namespace livemesh::rtc
