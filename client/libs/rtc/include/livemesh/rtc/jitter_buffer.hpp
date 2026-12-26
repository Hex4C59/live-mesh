#pragma once

#include "livemesh/protocol/rtcp.hpp"
#include "livemesh/protocol/rtp.hpp"
#include "livemesh/rtc/transport.hpp"

#include <array>
#include <chrono>
#include <cstddef>
#include <cstdint>
#include <functional>
#include <optional>
#include <span>
#include <vector>

namespace livemesh::rtc {

struct JitterBufferStats {
    // Lifetime playout counters; RR wire accounting is separate and per SSRC.
    std::uint64_t reordered = 0;
    std::uint64_t duplicates = 0;
    std::uint64_t gaps = 0;      // Missing sequences first observed within the window.
    std::uint64_t repaired = 0;  // Gaps filled before the deadline (reordered or retransmitted).
    std::uint64_t lost = 0;      // Sequences skipped by the playout consumer.
    std::uint64_t late = 0;      // Packets first observed too late for playout.
    std::uint64_t nacks = 0;
    std::uint64_t receiver_reports = 0;
    std::size_t queued = 0;
    std::size_t peak_queued = 0;
};

// Single-worker receive clock and reorder state for one RTP payload type.
class JitterBuffer {
public:
    using Bytes = std::span<const std::uint8_t>;
    using Deliver = std::function<void(Bytes)>;
    using Feedback = std::function<void(const protocol::RtcpPacket&)>;
    using Gap = std::function<void(std::uint16_t)>;

    JitterBuffer(bool video, std::uint32_t receiver_ssrc);
    // Copies at most one RTP packet into ring storage; false means no packet queued.
    bool Push(Bytes packet, Clock::time_point now);
    // Views/references are valid only during callbacks; callbacks must not reenter
    // the buffer. Expired sequences are signaled before delivery can resume.
    void Tick(Clock::time_point now, std::optional<std::chrono::milliseconds> common_target,
              const Deliver& deliver, const Feedback& feedback, const Gap& on_gap = {});
    bool OnSenderReport(const protocol::RtcpSenderReport& report, Clock::time_point now);

    [[nodiscard]] std::optional<std::uint32_t> ssrc() const { return ssrc_; }
    // Changes on source acquisition/switch, in-source discontinuity and idle flush.
    [[nodiscard]] std::uint64_t epoch() const { return epoch_; }
    // Local recommendation. Pass max(audio.target(), video.target()) into each Tick.
    [[nodiscard]] std::chrono::milliseconds target() const { return target_; }
    [[nodiscard]] const JitterBufferStats& stats() const { return stats_; }
    [[nodiscard]] std::chrono::milliseconds QueueAge(Clock::time_point now) const;

private:
    using Sequence = std::int64_t;
    using Timestamp = std::int64_t;
    enum class SlotState { Empty, Missing, Buffered, Delivered, Expired, Late };
    struct Slot {
        Sequence sequence = 0;
        Timestamp timestamp = 0;
        SlotState state = SlotState::Empty;
        bool marker = false;
        std::uint8_t requests = 0;
        Clock::time_point request_at;
        Clock::time_point first_request;
        Clock::time_point arrival;
        std::size_t size = 0;
        std::array<std::uint8_t, protocol::kMaxIncomingRtpPacketBytes> bytes;
    };

    [[nodiscard]] Slot& At(Sequence sequence);
    [[nodiscard]] Clock::time_point Deadline(Timestamp timestamp) const;
    void RecordGaps(Sequence first, Sequence after, Timestamp successor, Clock::time_point now);
    void SendNack(Clock::time_point now, const Feedback& feedback);
    void SendReceiverReport(Clock::time_point now, const Feedback& feedback);
    void CountArrival(Timestamp timestamp, Clock::time_point now);
    void UpdateTarget(Timestamp timestamp, Clock::time_point now);
    void Start(std::uint32_t ssrc, Sequence sequence, Timestamp timestamp, Clock::time_point now,
               bool allow_earlier);
    void ClearIfIdle(Clock::time_point now);
    void ClearSlots();
    [[nodiscard]] bool Retired(std::uint32_t ssrc) const;

    std::vector<Slot> slots_;
    std::uint8_t payload_type_;
    std::uint32_t clock_rate_;
    std::uint32_t receiver_ssrc_;
    std::optional<std::uint32_t> ssrc_;
    std::uint64_t epoch_ = 0;
    std::chrono::milliseconds target_{60};
    std::chrono::milliseconds effective_target_{60};
    std::optional<std::chrono::milliseconds> repair_interval_;
    JitterBufferStats stats_;
    Sequence next_ = 0;
    Sequence highest_ = 0;
    Timestamp highest_timestamp_ = 0;
    Timestamp anchor_timestamp_ = 0;
    Clock::time_point anchor_arrival_;
    Clock::time_point last_arrival_;
    Clock::time_point next_decrease_;
    std::optional<std::uint32_t> last_source_;
    std::array<std::optional<std::uint32_t>, 16> retired_{};
    std::size_t next_retired_ = 0;
    bool playing_ = false;

    Sequence first_ = 0;
    std::int64_t received_ = 0;
    std::int64_t prior_expected_ = 0;
    std::int64_t prior_received_ = 0;
    double jitter_ticks_ = 0;
    Timestamp previous_timestamp_ = 0;
    Clock::time_point previous_arrival_;
    Clock::time_point next_rr_;
    struct SenderTiming {
        std::uint64_t ntp;
        Clock::time_point arrival;
    };
    std::optional<SenderTiming> sender_timing_;
};

}  // namespace livemesh::rtc
