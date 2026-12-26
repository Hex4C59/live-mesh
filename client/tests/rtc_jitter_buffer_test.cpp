#include "livemesh/rtc/jitter_buffer.hpp"

#include "livemesh/protocol/rtp.hpp"

#include <gtest/gtest.h>

#include <array>
#include <chrono>
#include <cstdint>
#include <vector>

namespace livemesh::rtc {
namespace {
using namespace std::chrono_literals;

struct Probe {
    JitterBuffer buffer;
    std::vector<int> played;  // Expired gaps are encoded as -sequence-1.
    std::vector<protocol::RtcpPacket> feedback;

    explicit Probe(bool video = true) : buffer(video, 42), video(video) {}

    bool Push(std::uint16_t sequence, std::uint32_t timestamp,
              std::chrono::milliseconds at, std::uint32_t ssrc = 7) {
        protocol::RtpHeader header;
        header.marker = true;
        header.payload_type = video ? 96 : 97;
        header.sequence_number = sequence;
        header.timestamp = timestamp;
        header.ssrc = ssrc;
        std::array<std::uint8_t, 13> packet{};
        EXPECT_EQ(protocol::serialize_rtp_header_into(header, packet), 12u);
        packet.back() = 0x65;
        return buffer.Push(packet, Clock::time_point{} + at);
    }

    void Tick(std::chrono::milliseconds at,
              std::optional<std::chrono::milliseconds> common = std::nullopt) {
        buffer.Tick(Clock::time_point{} + at, common,
                    [&](JitterBuffer::Bytes bytes) {
                        const auto parsed = protocol::parse_rtp_header(bytes);
                        EXPECT_TRUE(parsed.ok());
                        EXPECT_EQ(bytes.back(), 0x65);
                        played.push_back(parsed.header.sequence_number);
                    },
                    [&](const protocol::RtcpPacket& packet) { feedback.push_back(packet); },
                    [&](std::uint16_t seq) { played.push_back(-static_cast<int>(seq) - 1); });
    }

    bool video;
};

TEST(RtcJitterBuffer, StartupReordersAcrossFramesAndRtpWrapOnOneDeadlineMap) {
    Probe p;
    EXPECT_TRUE(p.Push(0, 0, 0ms));
    EXPECT_TRUE(p.Push(65535, 0xfffffc7c, 1ms));  // 10 ms before the initial frame.
    EXPECT_TRUE(p.Push(1, 900, 10ms));
    EXPECT_FALSE(p.Push(0, 0, 11ms));
    p.Tick(49ms);
    EXPECT_TRUE(p.played.empty());
    p.Tick(50ms);
    EXPECT_EQ(p.played, (std::vector<int>{65535}));
    p.Tick(60ms);
    EXPECT_EQ(p.played, (std::vector<int>{65535, 0}));
    p.Tick(70ms);
    EXPECT_EQ(p.played, (std::vector<int>{65535, 0, 1}));
    EXPECT_TRUE(p.feedback.empty());
    EXPECT_EQ(p.buffer.stats().reordered, 1u);
    EXPECT_EQ(p.buffer.stats().duplicates, 1u);
}

TEST(RtcJitterBuffer, AacGapExpiresAtItsOwnDeadlineEvenWithoutMorePackets) {
    Probe p(false);
    ASSERT_TRUE(p.Push(20, 0, 0ms));
    ASSERT_TRUE(p.Push(22, 2048, 43ms));
    p.Tick(60ms);
    EXPECT_EQ(p.played, (std::vector<int>{20}));
    p.Tick(81ms);
    EXPECT_EQ(p.played, (std::vector<int>{20}));
    // Input can reach Push before Tick when its deadline has already passed.
    EXPECT_FALSE(p.Push(21, 1024, 82ms));
    p.Tick(82ms);
    EXPECT_EQ(p.played, (std::vector<int>{20, -22}));
    p.Tick(103ms);
    EXPECT_EQ(p.played, (std::vector<int>{20, -22, 22}));
    EXPECT_EQ(p.buffer.stats().gaps, 1u);
    EXPECT_EQ(p.buffer.stats().lost, 1u);
    EXPECT_EQ(p.buffer.stats().late, 1u);
    EXPECT_EQ(p.buffer.stats().repaired, 0u);
}

TEST(RtcJitterBuffer, NackMergesAcrossWrapAndRetriesOnlyUnrepairedPacketsTwice) {
    Probe p;
    ASSERT_TRUE(p.Push(65534, 0, 0ms));
    ASSERT_TRUE(p.Push(1, 0, 1ms));
    p.Tick(10ms);
    EXPECT_TRUE(p.feedback.empty());
    p.Tick(11ms);
    ASSERT_EQ(p.feedback.size(), 1u);
    const auto* nack = std::get_if<protocol::RtcpNack>(&p.feedback.front());
    ASSERT_NE(nack, nullptr);
    EXPECT_EQ(nack->sender_ssrc, 42u);
    EXPECT_EQ(nack->media_ssrc, 7u);
    ASSERT_EQ(nack->entry_count, 1u);
    EXPECT_EQ(nack->entries[0].pid, 65535u);
    EXPECT_EQ(nack->entries[0].blp, 1u);
    EXPECT_TRUE(p.Push(65535, 0, 12ms));
    p.Tick(31ms);
    ASSERT_EQ(p.feedback.size(), 2u);
    nack = std::get_if<protocol::RtcpNack>(&p.feedback.back());
    ASSERT_NE(nack, nullptr);
    ASSERT_EQ(nack->entry_count, 1u);
    EXPECT_EQ(nack->entries[0].pid, 0u);
    EXPECT_EQ(nack->entries[0].blp, 0u);
    p.Tick(51ms);
    p.Tick(60ms);
    EXPECT_EQ(p.feedback.size(), 2u);
    EXPECT_EQ(p.played, (std::vector<int>{65534, 65535, -1, 1}));
    EXPECT_EQ(p.buffer.stats().gaps, 2u);
    EXPECT_EQ(p.buffer.stats().repaired, 1u);
    EXPECT_EQ(p.buffer.stats().lost, 1u);
    EXPECT_EQ(p.buffer.stats().nacks, 2u);
}

TEST(RtcJitterBuffer, DiscontinuitiesResetBeforeDeliveryAndRetirePreviousSource) {
    Probe p(false);
    ASSERT_FALSE(p.buffer.ssrc().has_value());
    ASSERT_TRUE(p.Push(20, 0, 0ms));
    const auto first_epoch = p.buffer.epoch();
    // Audio's 128 slots cannot hold this jump. Do not request the whole hole.
    ASSERT_TRUE(p.Push(148, 0, 10ms));
    EXPECT_GT(p.buffer.epoch(), first_epoch);
    EXPECT_EQ(p.buffer.stats().queued, 1u);
    EXPECT_EQ(p.buffer.stats().gaps, 0u);
    p.Tick(60ms);
    EXPECT_TRUE(p.played.empty());
    const auto jump_epoch = p.buffer.epoch();
    ASSERT_TRUE(p.Push(1, 0, 61ms, 8));
    EXPECT_GT(p.buffer.epoch(), jump_epoch);
    EXPECT_EQ(p.buffer.ssrc(), 8u);
    EXPECT_FALSE(p.Push(149, 1024, 62ms, 7));
    EXPECT_EQ(p.buffer.ssrc(), 8u);
    // A worker tick after a long pause must flush old data, not burst-play it.
    const auto source_epoch = p.buffer.epoch();
    p.Tick(561ms);
    EXPECT_GT(p.buffer.epoch(), source_epoch);
    EXPECT_FALSE(p.buffer.ssrc().has_value());
    EXPECT_EQ(p.buffer.stats().queued, 0u);
    EXPECT_TRUE(p.played.empty());
    EXPECT_TRUE(p.feedback.empty());
    ASSERT_TRUE(p.Push(150, 1024, 600ms, 8));
    p.Tick(660ms);
    EXPECT_EQ(p.played, (std::vector<int>{150}));
}

TEST(RtcJitterBuffer, ReceiverReportUsesUniquePacketsExtendedSequenceAndSenderTiming) {
    Probe p;
    const auto now = [](auto offset) { return Clock::time_point{} + offset; };
    EXPECT_FALSE(p.buffer.OnSenderReport({7, 1}, now(0ms)));
    ASSERT_TRUE(p.Push(65534, 0, 0ms));
    ASSERT_TRUE(p.Push(0, 3600, 50ms));
    ASSERT_TRUE(p.Push(1, 5400, 60ms));
    EXPECT_FALSE(p.Push(1, 5400, 61ms));
    p.Tick(200ms);
    ASSERT_TRUE(p.Push(2, 36000, 400ms));
    p.Tick(500ms);
    ASSERT_TRUE(p.Push(3, 72900, 810ms));
    EXPECT_FALSE(p.buffer.OnSenderReport({8, 1}, now(900ms)));
    EXPECT_TRUE(p.buffer.OnSenderReport({7, 0x1122334455667788ULL}, now(900ms)));
    p.Tick(999ms);
    EXPECT_TRUE(p.feedback.empty());
    p.Tick(1000ms);
    ASSERT_EQ(p.feedback.size(), 1u);
    const auto* rr = std::get_if<protocol::RtcpReceiverReport>(&p.feedback.back());
    ASSERT_NE(rr, nullptr);
    EXPECT_EQ(rr->sender_ssrc, 42u);
    EXPECT_EQ(rr->media_ssrc, 7u);
    EXPECT_EQ(rr->fraction_lost, 42u);  // 1 missing in 6 expected, multiplied by 256.
    EXPECT_EQ(rr->cumulative_lost, 1);
    EXPECT_EQ(rr->extended_highest_sequence, 65539u);
    EXPECT_EQ(rr->jitter, 95u);
    EXPECT_EQ(rr->lsr, 0x33445566u);
    EXPECT_EQ(rr->dlsr, 6553u);
    EXPECT_EQ(p.buffer.stats().receiver_reports, 1u);
    EXPECT_EQ(p.buffer.stats().lost, 1u);

    ASSERT_TRUE(p.Push(4, 108000, 1200ms));
    p.Tick(1300ms);
    ASSERT_TRUE(p.Push(5, 144000, 1600ms));
    p.Tick(1700ms);
    ASSERT_TRUE(p.Push(6, 179100, 1990ms));
    p.Tick(2000ms);
    ASSERT_EQ(p.feedback.size(), 2u);
    rr = std::get_if<protocol::RtcpReceiverReport>(&p.feedback.back());
    ASSERT_NE(rr, nullptr);
    EXPECT_EQ(rr->fraction_lost, 0u);
    EXPECT_EQ(rr->cumulative_lost, 1);
}

TEST(RtcJitterBuffer, CommonTargetClampsWithoutAddingPerPacketDelayAndMeasuresAge) {
    Probe p(false);
    ASSERT_TRUE(p.Push(1, 0, 0ms));
    ASSERT_TRUE(p.Push(2, 1024, 21ms));
    p.Tick(199ms, 250ms);
    EXPECT_TRUE(p.played.empty());
    EXPECT_EQ(p.buffer.QueueAge(Clock::time_point{} + 199ms), 199ms);
    p.Tick(200ms, 250ms);
    EXPECT_EQ(p.played, (std::vector<int>{1}));
    EXPECT_EQ(p.buffer.QueueAge(Clock::time_point{} + 200ms), 179ms);
    p.Tick(222ms, 250ms);
    EXPECT_EQ(p.played, (std::vector<int>{1, 2}));
    EXPECT_EQ(p.buffer.QueueAge(Clock::time_point{} + 222ms), 0ms);
    EXPECT_EQ(p.buffer.target(), 60ms);  // Only the effective target is shared.
}

TEST(RtcJitterBuffer, IdleReanchorPreservesSameSourceExtendedSequence) {
    Probe p;
    ASSERT_TRUE(p.Push(65534, 0, 0ms));
    ASSERT_TRUE(p.Push(0, 900, 10ms));
    p.Tick(100ms);
    p.Tick(510ms);
    ASSERT_FALSE(p.buffer.ssrc().has_value());
    ASSERT_TRUE(p.Push(3, 90000, 515ms));
    p.Tick(600ms);
    ASSERT_TRUE(p.Push(4, 126000, 915ms));
    ASSERT_TRUE(p.Push(5, 162000, 1315ms));
    p.Tick(1515ms);
    ASSERT_EQ(p.feedback.size(), 1u);
    const auto* rr = std::get_if<protocol::RtcpReceiverReport>(&p.feedback.front());
    ASSERT_NE(rr, nullptr);
    EXPECT_EQ(rr->extended_highest_sequence, 65541u);
    EXPECT_EQ(rr->cumulative_lost, 3);  // All wire losses count in RR, even across a playout reset.
    EXPECT_EQ(rr->lsr, 0u);
    EXPECT_EQ(rr->dlsr, 0u);
}

TEST(RtcJitterBuffer, TargetGrowsWithJitterThenRecoversSlowly) {
    Probe p;
    ASSERT_TRUE(p.Push(1, 0, 0ms));
    ASSERT_TRUE(p.Push(2, 9000, 180ms));
    EXPECT_GT(p.buffer.target(), 60ms);
    for (std::uint16_t i = 3; i <= 20; ++i) {
        const auto send = 100ms * (i - 1);
        ASSERT_TRUE(p.Push(i, 9000u * (i - 1), send + (i % 2 == 0 ? 80ms : 0ms)));
        p.Tick(send + (i % 2 == 0 ? 80ms : 0ms));
    }
    const auto disturbed = p.buffer.target();
    EXPECT_EQ(disturbed, 200ms);
    p.Tick(1981ms);
    const auto after_tick = p.buffer.target();
    EXPECT_GE(after_tick, disturbed - 5ms);
    for (std::uint16_t i = 21; i < 100; ++i) {
        const auto arrival = 100ms * (i - 1) + 50ms;
        ASSERT_TRUE(p.Push(i, 9000u * (i - 1), arrival));
        p.Tick(arrival);
    }
    EXPECT_LT(p.buffer.target(), after_tick);
    EXPECT_GE(p.buffer.target(), 60ms);
}

TEST(RtcJitterBuffer, SameSourceReanchorKeepsPriorReportLossAndSenderTiming) {
    Probe p;
    const auto now = [](auto offset) { return Clock::time_point{} + offset; };
    ASSERT_TRUE(p.Push(100, 0, 0ms));
    ASSERT_TRUE(p.Push(102, 9000, 100ms));
    p.Tick(200ms);
    ASSERT_TRUE(p.Push(103, 36000, 400ms));
    ASSERT_TRUE(p.Push(104, 72000, 800ms));
    ASSERT_TRUE(p.buffer.OnSenderReport({7, 0x1122334455667788ULL}, now(900ms)));
    p.Tick(1000ms);
    ASSERT_EQ(p.feedback.size(), 1u);
    const auto* prior = std::get_if<protocol::RtcpReceiverReport>(&p.feedback.front());
    ASSERT_NE(prior, nullptr);
    EXPECT_EQ(prior->cumulative_lost, 1);
    p.Tick(1300ms);
    ASSERT_TRUE(p.Push(115, 126000, 1400ms));
    ASSERT_TRUE(p.Push(116, 162000, 1800ms));
    ASSERT_TRUE(p.Push(117, 198000, 2200ms));
    p.Tick(2400ms);
    ASSERT_EQ(p.feedback.size(), 2u);
    const auto* rr = std::get_if<protocol::RtcpReceiverReport>(&p.feedback.back());
    ASSERT_NE(rr, nullptr);
    EXPECT_EQ(rr->extended_highest_sequence, 117u);
    EXPECT_EQ(rr->cumulative_lost, 11);
    EXPECT_EQ(rr->fraction_lost, 196u);  // 10 missing out of 13 since the prior RR.
    EXPECT_EQ(rr->lsr, 0x33445566u);
    EXPECT_EQ(rr->dlsr, 98304u);
}

TEST(RtcJitterBuffer, StartupReverseWrapIsRepresentedInReceiverReport) {
    Probe p;
    ASSERT_TRUE(p.Push(0, 0, 0ms));
    ASSERT_TRUE(p.Push(65535, 0xfffffc7c, 1ms));
    ASSERT_TRUE(p.Push(1, 36000, 400ms));
    p.Tick(500ms);
    ASSERT_TRUE(p.Push(2, 72000, 800ms));
    p.Tick(1000ms);
    ASSERT_EQ(p.feedback.size(), 1u);
    const auto* rr = std::get_if<protocol::RtcpReceiverReport>(&p.feedback.front());
    ASSERT_NE(rr, nullptr);
    EXPECT_EQ(rr->extended_highest_sequence, 65538u);
    EXPECT_EQ(rr->cumulative_lost, 0);
}

TEST(RtcJitterBuffer, ForwardArrivalBeyondMaximumDeadlineIsNotPlayed) {
    Probe p;
    ASSERT_TRUE(p.Push(1, 0, 0ms));
    p.Tick(60ms);
    ASSERT_FALSE(p.Push(2, 9000, 301ms));  // >200 ms late against the 100 ms media time.
    p.Tick(301ms);
    EXPECT_EQ(p.played, (std::vector<int>{1, -3}));
    EXPECT_EQ(p.buffer.stats().gaps, 0u);
    EXPECT_EQ(p.buffer.stats().late, 1u);
    EXPECT_EQ(p.buffer.stats().lost, 1u);
    ASSERT_TRUE(p.Push(3, 18000, 302ms));
    p.Tick(410ms);
    EXPECT_EQ(p.played, (std::vector<int>{1, -3, 3}));
}

TEST(RtcJitterBuffer, NackRetryLeavesRoomForObservedRepairTime) {
    Probe p;
    ASSERT_TRUE(p.Push(1, 0, 0ms));
    ASSERT_TRUE(p.Push(4, 0, 1ms));
    p.Tick(11ms);  // First NACK for 2 and 3 with the default timing.
    ASSERT_EQ(p.feedback.size(), 1u);
    ASSERT_TRUE(p.Push(2, 0, 46ms));  // A 35 ms observed first-request repair.
    p.Tick(47ms);  // Less than the observed repair time remains for 3.
    EXPECT_EQ(p.feedback.size(), 1u);
    p.Tick(65ms);
    EXPECT_EQ(p.played, (std::vector<int>{1, 2, -4, 4}));

    p.Tick(546ms);  // Reanchor clears the observation.
    ASSERT_TRUE(p.Push(5, 54000, 600ms));
    ASSERT_TRUE(p.Push(7, 54000, 601ms));
    p.Tick(611ms);
    p.Tick(631ms);
    ASSERT_EQ(p.feedback.size(), 3u);
    const auto* retry = std::get_if<protocol::RtcpNack>(&p.feedback.back());
    ASSERT_NE(retry, nullptr);
    EXPECT_EQ(retry->entries[0].pid, 6u);
}

}  // namespace
}  // namespace livemesh::rtc
